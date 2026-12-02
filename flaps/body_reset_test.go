package flaps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"golang.org/x/net/http2"
)

func TestListRetriesResponseBodyReset(t *testing.T) {
	var calls atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			fmt.Fprint(w, `[{"id":"partial"},`)
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		fmt.Fprint(w, `[{"id":"complete","config":{"metadata":{"fly_platform_version":"v2"}}}]`)
	}))
	s.EnableHTTP2 = true
	s.StartTLS()
	defer s.Close()
	t.Setenv("FLY_FLAPS_BASE_URL", s.URL)
	c, err := NewWithOptions(t.Context(), NewClientOpts{Transport: s.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	ms, _, err := c.ListFlyAppsMachines(t.Context(), "app")
	if err != nil || calls.Load() != 2 || len(ms) != 1 || ms[0].ID != "complete" {
		t.Fatalf("calls=%d machines=%v err=%v", calls.Load(), ms, err)
	}
}

func TestPersistentResponseBodyReset(t *testing.T) {
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		t.Run(method, func(t *testing.T) {
			var calls atomic.Int32
			s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				fmt.Fprint(w, "[")
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}))
			s.EnableHTTP2 = true
			s.StartTLS()
			defer s.Close()
			t.Setenv("FLY_FLAPS_BASE_URL", s.URL)
			c, err := NewWithOptions(t.Context(), NewClientOpts{Transport: s.Client().Transport})
			if err != nil {
				t.Fatal(err)
			}
			var out []string
			err = c._sendRequest(t.Context(), method, "/apps", nil, &out, nil)
			want := int32(1)
			if method == "GET" {
				want = 3
			}
			if !isPeerInternalReset(err) || calls.Load() != want {
				t.Fatalf("calls=%d want=%d err=%v", calls.Load(), want, err)
			}
		})
	}
}

type resetUnmarshaler struct{}

func (*resetUnmarshaler) UnmarshalJSON([]byte) error {
	return http2.StreamError{Code: http2.ErrCodeInternal, Cause: errors.New("received from peer")}
}

func TestDecoderResetIsTerminal(t *testing.T) {
	tr := &scriptedTripper{steps: []step{{body: "{}"}, {body: "{}"}}}
	err := newTestFlapsClient(t, tr)._sendRequest(t.Context(), http.MethodGet, "/apps", nil, &resetUnmarshaler{}, nil)
	if !isPeerInternalReset(err) || tr.callCount() != 1 {
		t.Fatalf("calls=%d err=%v", tr.callCount(), err)
	}
}

func TestBodyResetRetryBudget(t *testing.T) {
	for _, cancelOnRead := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		tr := readTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				return nil, io.EOF
			}
			if cancelOnRead {
				cancel()
			}

			reset := http2.StreamError{Code: http2.ErrCodeInternal, Cause: errors.New("received from peer")}

			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(iotest.ErrReader(reset))}, nil
		})
		var out []string
		err := newTestFlapsClient(t, tr)._sendRequest(ctx, http.MethodGet, "/apps", nil, &out, nil)
		cancel()
		if cancelOnRead {
			if calls != 2 || !errors.Is(err, context.Canceled) {
				t.Fatalf("canceled: calls=%d err=%v", calls, err)
			}
		} else if calls != 3 || !isPeerInternalReset(err) {
			t.Fatalf("exhausted: calls=%d err=%v", calls, err)
		}
	}
}

func TestOtherBodyReadErrorsAreTerminal(t *testing.T) {
	for _, readErr := range []error{
		io.ErrUnexpectedEOF,
		http2.StreamError{Code: http2.ErrCodeCancel, Cause: errors.New("received from peer")},
	} {
		calls := 0
		tr := readTransport(func(r *http.Request) (*http.Response, error) {
			calls++

			return &http.Response{StatusCode: 200, Header: make(http.Header), Request: r, Body: io.NopCloser(iotest.ErrReader(readErr))}, nil
		})
		var out []string
		err := newTestFlapsClient(t, tr)._sendRequest(t.Context(), http.MethodGet, "/apps", nil, &out, nil)
		if calls != 1 || !errors.Is(err, readErr) {
			t.Fatalf("%v: calls=%d err=%v", readErr, calls, err)
		}
	}
}
