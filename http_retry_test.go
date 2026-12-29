package fly

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/superfly/fly-go/internal/errno"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

type retrySpan struct {
	trace.Span
	events []attribute.Set
}

func (*retrySpan) IsRecording() bool { return true }

func (s *retrySpan) AddEvent(name string, opts ...trace.EventOption) {
	if name == "http.retry_decision" {
		cfg := trace.NewEventConfig(opts...)
		s.events = append(s.events, attribute.NewSet(cfg.Attributes()...))
	}
}

// Ensure transport events track real attempts, including recovery and a non-retryable socket error.
func TestHTTPRetryDecisions(t *testing.T) {
	dial := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1)}, Err: os.ErrDeadlineExceeded}
	read := &net.OpError{Op: "read", Err: errors.New("private diagnostic")}
	for _, tt := range []struct {
		name       string
		steps      []step
		disable    bool
		wantErr    error
		wantEvents int
	}{
		{"success", []step{{}}, false, nil, 0},
		{"recovered", []step{{err: dial}, {}}, false, nil, 2},
		{"permanent", []step{{err: read}}, false, read, 1},
		{"disabled", []step{{err: dial}}, true, dial, 1},
		{"exhausted", []step{{err: dial}, {err: dial}, {err: dial}, {err: dial}}, false, dial, 4},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inner := &scriptedTripper{steps: tt.steps}
			client, err := NewHTTPClient(nil, inner)
			if err != nil {
				t.Fatal(err)
			}
			span := &retrySpan{}
			ctx := trace.ContextWithSpan(t.Context(), span)
			if tt.disable {
				ctx = WithoutHTTPRetries(ctx)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://private.example", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if resp != nil {
				resp.Body.Close()
			}
			if !errors.Is(err, tt.wantErr) || inner.callCount() != len(tt.steps) || len(span.events) != tt.wantEvents {
				t.Fatalf("err=%v calls=%d events=%v", err, inner.callCount(), span.events)
			}
			for i, attrs := range span.events {
				check := func(want attribute.KeyValue) {
					t.Helper()
					if got, ok := attrs.Value(want.Key); !ok || got != want.Value {
						t.Errorf("event %d: want %v, got %v", i, want, attrs.ToSlice())
					}
				}
				retried := i+1 < len(tt.steps)
				check(attribute.Int("http.attempt", i+1))
				check(attribute.Bool("http.retry", retried))
				check(attribute.Bool("http.retries_disabled", tt.disable))
				check(attribute.Bool("http.retry_limit_reached", i == 3))
				if d, ok := attrs.Value("http.retry_delay_ms"); ok != retried || d.AsFloat64() < 0 || d.AsFloat64() > 1000 {
					t.Errorf("invalid retry delay for event %d: %v", i, d)
				}
				switch tt.steps[i].err {
				case dial:
					check(attribute.String("http.error.op", "dial"))
					check(attribute.String("http.error.kind", "timeout"))
					if tt.disable || i == 3 {
						if attrs.HasValue("http.error.temporary") {
							t.Error("temporary predicate was skipped")
						}
					} else {
						check(attribute.Bool("http.error.temporary", true))
					}
				case read:
					check(attribute.String("http.error.op", "read"))
					check(attribute.Bool("http.error.temporary", false))
				case nil:
					check(attribute.Int("http.response.status_code", http.StatusOK))
				}
				for _, kv := range attrs.ToSlice() {
					if v := kv.Value.String(); strings.Contains(v, "private") || strings.Contains(v, "192.0.2.1") {
						t.Errorf("sensitive attribute %v", kv)
					}
				}
			}
		})
	}
}

// Ensure a dialer's own deadline is distinct from an expired request deadline.
func TestHTTPDialDeadline(t *testing.T) {
	ctx := t.Context()
	dialer := net.Dialer{Deadline: time.Unix(1, 0)}
	conn, err := dialer.DialContext(ctx, "tcp", "127.0.0.1:1")
	if err == nil {
		conn.Close()
		t.Fatal("dial succeeded with an expired deadline")
	}
	if !errors.Is(err, context.DeadlineExceeded) || httpErrorKind(ctx, err) != "timeout" {
		t.Fatalf("dial timeout %v classified as %q", err, httpErrorKind(ctx, err))
	}

	expired, cancel := context.WithDeadline(ctx, time.Unix(1, 0))
	defer cancel()
	if got := httpErrorKind(expired, fmt.Errorf("request: %w", expired.Err())); got != "deadline_exceeded" {
		t.Fatalf("request deadline classified as %q", got)
	}
}

// Ensure a socket timeout stays identifiable even when a wrapper prevents a temporary-error retry.
func TestHTTPWrappedSocketTimeout(t *testing.T) {
	err := &net.OpError{Op: "read", Err: os.NewSyscallError("recv", errno.ErrTimedOut)}
	inner := &scriptedTripper{steps: []step{{err: fmt.Errorf("wrapped: %w", err)}}}
	client, e := NewHTTPClient(nil, inner)
	if e != nil {
		t.Fatal(e)
	}
	span := &retrySpan{}
	req, e := http.NewRequestWithContext(trace.ContextWithSpan(t.Context(), span), http.MethodPost, "https://example.test", nil)
	if e != nil {
		t.Fatal(e)
	}
	resp, e := client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(e, err) || inner.callCount() != 1 || len(span.events) != 1 {
		t.Fatalf("err=%v calls=%d events=%d", e, inner.callCount(), len(span.events))
	}
	attrs := span.events[0]
	kind, _ := attrs.Value("http.error.kind")
	code, _ := attrs.Value("http.error.errno")
	temporary, ok := attrs.Value("http.error.temporary")
	if kind.AsString() != "timeout" || code.AsInt64() != int64(errno.ErrTimedOut) || !ok || temporary.AsBool() {
		t.Fatalf("unexpected socket error: %v", attrs.ToSlice())
	}
}
