package flaps

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"testing"
	"time"

	fly "github.com/superfly/fly-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// Ensure GetApp distinguishes recovered and exhausted retries from permanent response errors.
func TestGetAppAttemptTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	previous := otel.GetTracerProvider()
	otel.SetTracerProvider(provider)
	defer provider.Shutdown(t.Context())
	defer otel.SetTracerProvider(previous)

	dialer := net.Dialer{Deadline: time.Unix(1, 0)}
	conn, timeout := dialer.DialContext(t.Context(), "tcp", "127.0.0.1:1")
	if timeout == nil {
		conn.Close()
		t.Fatal("dial succeeded with an expired deadline")
	}
	if !errors.Is(timeout, context.DeadlineExceeded) {
		t.Fatalf("expected dial deadline, got %v", timeout)
	}

	for _, tc := range []struct {
		name    string
		steps   []step
		outcome string
		result  string
		wantErr error
	}{
		{"recovered", []step{{err: io.EOF}, {body: "{}"}}, "recovered", "success", nil},
		{"exhausted", []step{{err: io.EOF}, {err: io.EOF}, {err: io.EOF}}, "exhausted", "eof", io.EOF},
		{"dial timeout", []step{{err: io.EOF}, {err: timeout}}, "stopped", "permanent_error", timeout},
		{"truncated JSON", []step{{err: io.EOF}, {body: "{"}}, "stopped", "permanent_error", io.ErrUnexpectedEOF},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder.Reset()
			tripper := &scriptedTripper{steps: tc.steps}
			client := newTestFlapsClient(t, readTransport(func(req *http.Request) (*http.Response, error) {
				hooks := httptrace.ContextClientTrace(req.Context())
				if tripper.callCount() == 0 {
					hooks.WroteRequest(httptrace.WroteRequestInfo{})
				}
				// A late dial must not move a write back to the TCP phase.
				hooks.ConnectDone("tcp", "example.test:443", nil)

				return tripper.RoundTrip(req)
			}))
			ctx := t.Context()
			if tc.wantErr == timeout {
				ctx = fly.WithoutHTTPRetries(ctx)
			}
			_, err := client.GetApp(ctx, "example")
			if !errors.Is(err, tc.wantErr) || tripper.callCount() != len(tc.steps) {
				t.Fatalf("GetApp returned %v after %d attempts", err, tripper.callCount())
			}
			var parent sdktrace.ReadOnlySpan
			for _, span := range recorder.Ended() {
				if span.Name() == "flaps.none" {
					parent = span
				}
			}
			if parent == nil {
				t.Fatal("missing Flaps parent span")
			}
			attrs := attribute.NewSet(parent.Attributes()...)
			retryPhase := "wrote_request"
			if tc.outcome == "exhausted" {
				retryPhase = "tcp"
			}
			for key, want := range map[attribute.Key]attribute.Value{
				"request.retry_phase":   attribute.StringValue(retryPhase),
				"request.operation":     attribute.StringValue("flaps.get_app"),
				"request.retry_reason":  attribute.StringValue("eof"),
				"request.retry_outcome": attribute.StringValue(tc.outcome),
				"request.attempt_count": attribute.IntValue(len(tc.steps)),
			} {
				if got, ok := attrs.Value(key); !ok || got != want {
					t.Fatalf("%s = %v, want %v", key, got, want)
				}
			}
			if err == nil && parent.Status().Code == codes.Error {
				t.Fatal("recovered request marked as an error")
			}
			var attempts int
			for _, event := range parent.Events() {
				if event.Name != "request.attempt" {
					continue
				}
				attempts++
				fields := attribute.NewSet(event.Attributes...)
				number, _ := fields.Value("attempt.number")
				phase, _ := fields.Value("attempt.phase")
				result, _ := fields.Value("attempt.result")
				wantPhase := "tcp"
				if attempts == 1 {
					wantPhase = "wrote_request"
				} else if tc.steps[attempts-1].err == nil {
					wantPhase = "response_headers"
				}
				if number.AsInt64() != int64(attempts) || !fields.HasValue("attempt.elapsed_ms") || phase.AsString() != wantPhase ||
					(attempts == len(tc.steps) && result.AsString() != tc.result) {
					t.Fatalf("unexpected attempt %d: %v", attempts, fields)
				}
			}
			if attempts != len(tc.steps) {
				t.Fatalf("got %d events for %d attempts", attempts, len(tc.steps))
			}
		})
	}
}
