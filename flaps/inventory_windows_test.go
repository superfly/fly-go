package flaps

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	fly "github.com/superfly/fly-go"
)

func winsockTimeout(op, call string) error {
	return &net.OpError{Op: op, Net: "tcp", Err: os.NewSyscallError(call, syscall.Errno(10060))}
}

// A transport may use the request context for a different operation.
func TestInventoryNestedRequest(t *testing.T) {
	t.Setenv("FLY_FLAPS_BASE_URL", "")
	dial := winsockTimeout("dial", "connectex")
	calls := 0
	child, err := NewWithOptions(t.Context(), NewClientOpts{Transport: readTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if h := httptrace.ContextClientTrace(req.Context()); h != nil && h.GetConn != nil {
			h.GetConn("api.machines.dev:443")
		}

		return nil, dial
	})})
	if err != nil {
		t.Fatal(err)
	}
	parent, err := NewWithOptions(t.Context(), NewClientOpts{Transport: readTransport(func(req *http.Request) (*http.Response, error) {
		_, err := child.FindLease(req.Context(), "example", "machine")

		return nil, err
	})})
	if err != nil {
		t.Fatal(err)
	}
	_, err = parent.GetApp(t.Context(), "example")
	if !errors.Is(err, dial) || calls != 1 {
		t.Fatalf("lease calls=%d, error=%v", calls, err)
	}
}

// Exercise net/http's own wrapping and trace hooks. A read during the
// TLS handshake has not sent the application GET.
func TestInventoryDialTimeout(t *testing.T) {
	t.Setenv("FLY_FLAPS_BASE_URL", "")
	dial := winsockTimeout("dial", "connectex")
	read := winsockTimeout("read", "wsarecv")
	for _, tc := range []struct {
		name           string
		first, wantErr error
		wantCalls      int
	}{
		{"connect", dial, io.EOF, 2},
		{"handshake", read, read, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			tr := &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) {
				calls++
				if calls == 1 {
					return nil, tc.first
				}

				return nil, io.EOF
			}}
			c, err := NewWithOptions(t.Context(), NewClientOpts{Transport: tr})
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.GetApp(t.Context(), "example")
			if !errors.Is(err, tc.wantErr) || calls != tc.wantCalls {
				t.Fatalf("calls=%d, error=%v", calls, err)
			}
		})
	}
}

func TestInventoryReadTimeout(t *testing.T) {
	t.Setenv("FLY_FLAPS_BASE_URL", "")
	read := winsockTimeout("read", "wsarecv")
	missing := &net.OpError{Op: "dial", Err: &net.DNSError{Name: "api.machines.dev", IsNotFound: true}}
	for _, tc := range []struct {
		name  string
		steps []step
		want  error
	}{
		{"recovered", []step{{err: read}, {body: `{"name":"example"}`}}, nil},
		{"persistent", []step{{err: read}, {err: read}}, read},
		{"disabled", []step{{err: read}}, read},
		{"partial headers", []step{{err: read}}, read},
		{"pooled replay", []step{{err: read}}, read},
		{"after EOF", []step{{err: io.EOF}, {err: read}}, read},
		{"after DNS retry", []step{{err: missing}, {err: read}}, read},
		{"DNS on recovery", []step{{err: read}, {err: missing}}, missing},
		{"list after 404", []step{{statusCode: 404}, {err: read}}, read},
		{"404 on recovery", []step{{err: read}, {statusCode: 404}}, ErrFlapsNotFound},
		{"wait", []step{{err: read}}, read},
		{"custom host", []step{{err: read}}, read},
		{"name check", []step{{err: read}}, read},
		{"canceled", []step{{err: read}}, read},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "custom host" {
				t.Setenv("FLY_FLAPS_BASE_URL", "https://example.test")
			}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.name == "disabled" {
					ctx = fly.WithoutHTTPRetries(ctx)
				}
				if tc.name == "name check" {
					ctx = WithAppNameCheck(ctx)
				}
				tr := &scriptedTripper{steps: tc.steps}
				c, err := NewWithOptions(ctx, NewClientOpts{Transport: readTransport(func(req *http.Request) (*http.Response, error) {
					if h := httptrace.ContextClientTrace(req.Context()); h != nil {
						if h.GetConn != nil {
							h.GetConn(req.URL.Hostname() + ":443")
							if tc.name == "pooled replay" {
								h.GetConn("api.machines.dev:443")
							}
						}
						if h.WroteRequest != nil {
							h.WroteRequest(httptrace.WroteRequestInfo{})
						}
						if tc.name == "partial headers" && h.GotFirstResponseByte != nil {
							h.GotFirstResponseByte()
						}
					}
					if tc.name == "canceled" {
						cancel()
					}

					return tr.RoundTrip(req)
				})})
				if err != nil {
					t.Fatal(err)
				}
				var app *App
				switch tc.name {
				case "wait":
					err = c.WaitForApp(ctx, "example")
				case "list after 404", "404 on recovery":
					_, _, err = c.ListFlyAppsMachines(ctx, "example")
				default:
					app, err = c.GetApp(ctx, "example")
				}
				if !errors.Is(err, tc.want) || tr.callCount() != len(tc.steps) {
					t.Fatalf("calls=%d, error=%v", tr.callCount(), err)
				}
				if tc.want == nil && (app == nil || app.Name != "example") {
					t.Fatalf("GetApp returned %#v", app)
				}
			})
		})
	}
}

// The five seconds include backoff. A tighter caller deadline wins.
func TestInventoryTimeoutBudget(t *testing.T) {
	t.Setenv("FLY_FLAPS_BASE_URL", "")
	dial := winsockTimeout("dial", "connectex")
	for _, tc := range []struct {
		name          string
		budget, extra time.Duration
		want          error
	}{
		{"outage", time.Minute, 5 * time.Second, dial},
		{"caller", 21 * time.Second, time.Second, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				ctx, cancel := context.WithTimeout(t.Context(), tc.budget)
				defer cancel()
				calls := 0
				c, err := NewWithOptions(ctx, NewClientOpts{Transport: readTransport(func(req *http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						if h := httptrace.ContextClientTrace(req.Context()); h != nil && h.GetConn != nil {
							h.GetConn("api.machines.dev:443")
						}
						time.Sleep(20 * time.Second)

						return nil, dial
					}
					<-req.Context().Done()

					return nil, req.Context().Err()
				})})
				if err != nil {
					t.Fatal(err)
				}
				_, err = c.GetVolumes(ctx, "example")
				if extra := time.Since(start) - 20*time.Second; extra != tc.extra || !errors.Is(err, tc.want) || calls != 2 {
					t.Fatalf("extra=%v, calls=%d, error=%v", extra, calls, err)
				}
			})
		})
	}
}
