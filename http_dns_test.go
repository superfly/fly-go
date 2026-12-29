package fly

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
)

// Ensure only a matching API dial on a bodyless GET can retry a negative lookup.
func TestRetryMissingAPIHost(t *testing.T) {
	const endpoint = "https://api.fly.io/example"
	missing := func(op, host string) error {
		return &net.OpError{Op: op, Net: "tcp", Err: &net.DNSError{
			Name: host, Err: "no such host", IsNotFound: true,
		}}
	}
	dial := missing("dial", "api.fly.io")
	for _, tc := range []struct {
		name, method, url string
		body              io.Reader
		err               error
		wantRetry         bool
	}{
		{"API", "GET", endpoint, nil, dial, true},
		{"default port", "GET", "https://API.FLY.IO:443/", nil, dial, true},
		{"custom endpoint", "GET", "https://api.fly.io.example/", nil, missing("dial", "api.fly.io.example"), false},
		{"other port", "GET", "https://api.fly.io:8443/", nil, dial, false},
		{"cleartext", "GET", "http://api.fly.io/", nil, dial, false},
		{"proxy", "GET", endpoint, nil, missing("dial", "proxy.example"), false},
		{"read", "GET", endpoint, nil, missing("read", "api.fly.io"), false},
		{"untyped", "GET", endpoint, nil, errors.New(dial.Error()), false},
		{"mutation", "POST", endpoint, nil, dial, false},
		{"body", "GET", endpoint, strings.NewReader("payload"), dial, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inner := &scriptedTripper{steps: []step{{err: tc.err}, {}}}
			client, err := NewHTTPClient(nil, inner)
			if err != nil {
				t.Fatal(err)
			}
			span := &retrySpan{}
			req, err := http.NewRequestWithContext(trace.ContextWithSpan(t.Context(), span), tc.method, tc.url, tc.body)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if resp != nil {
				resp.Body.Close()
			}
			if !tc.wantRetry {
				if !errors.Is(err, tc.err) || inner.callCount() != 1 {
					t.Fatalf("err = %v, calls = %d", err, inner.callCount())
				}

				return
			}
			if err != nil || inner.callCount() != 2 || len(span.events) != 2 {
				t.Fatalf("err = %v, calls = %d, events = %v", err, inner.callCount(), span.events)
			}
			retry, ok := span.events[0].Value("http.retry")
			temporary, found := span.events[0].Value("http.error.temporary")
			if !ok || !retry.AsBool() || !found || temporary.AsBool() {
				t.Errorf("wrong retry decision: %v", span.events[0].ToSlice())
			}
		})
	}
}

// Ensure cancellation during the failed lookup prevents a second dial.
func TestCancelMissingAPIHost(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	client, err := NewHTTPClient(nil, dnsTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		cancel()

		return nil, &net.OpError{Op: "dial", Err: &net.DNSError{Name: req.URL.Hostname(), IsNotFound: true}}
	}))
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.machines.dev/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	var dns *net.DNSError
	if !errors.As(err, &dns) || calls != 1 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

type dnsTransport func(*http.Request) (*http.Response, error)

func (f dnsTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }
