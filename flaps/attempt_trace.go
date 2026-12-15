package flaps

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net/http/httptrace"
	"sync"
	"time"

	"github.com/superfly/fly-go/internal/errno"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// retryReason applies to send errors only. A decoder EOF is permanent.
func retryReason(err error) string {
	switch {
	case errors.Is(err, errno.ErrConnectionRefused):
		return "connection_refused"
	case errors.Is(err, errno.ErrConnectionReset):
		return "connection_reset"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	case isPeerInternalReset(err):
		return "http2_peer_reset"
	default:
		return ""
	}
}

// One attempt covers one Flaps call to http.Client.Do, including any retries
// inside its transport. Track the furthest phase reached by this attempt.
type attemptTrace struct {
	start time.Time
	mu    sync.Mutex
	order int
	phase string
}

func (a *attemptTrace) withTrace(ctx context.Context) context.Context {
	// A late dial or request write must not overwrite a later phase.
	advance := func(order int, phase string, err error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if err == nil && order > a.order {
			a.order, a.phase = order, phase
		}
	}

	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		DNSDone:              func(info httptrace.DNSDoneInfo) { advance(1, "dns", info.Err) },
		ConnectDone:          func(_, _ string, err error) { advance(2, "tcp", err) },
		TLSHandshakeDone:     func(_ tls.ConnectionState, err error) { advance(3, "tls", err) },
		GotConn:              func(httptrace.GotConnInfo) { advance(4, "got_connection", nil) },
		WroteRequest:         func(info httptrace.WroteRequestInfo) { advance(5, "wrote_request", info.Err) },
		GotFirstResponseByte: func() { advance(6, "first_response_byte", nil) },
	})
}

func (a *attemptTrace) record(span trace.Span, attempt int, reason string, err error, gotResponse bool) {
	a.mu.Lock()
	phase := a.phase
	a.mu.Unlock()
	if gotResponse {
		phase = "response_headers"
	} else if phase == "" {
		phase = "none"
	}
	result := reason
	switch {
	case err == nil:
		result = "success"
	case reason == "":
		result = "permanent_error"
	default:
		// Keep the failed phase queryable even when a later attempt succeeds.
		span.SetAttributes(attribute.String("request.retry_reason", reason), attribute.String("request.retry_phase", phase))
	}
	span.SetAttributes(attribute.String("request.last_phase", phase))
	span.AddEvent("request.attempt", trace.WithAttributes(
		attribute.Int("attempt.number", attempt),
		attribute.Float64("attempt.elapsed_ms", time.Since(a.start).Seconds()*1000),
		attribute.String("attempt.phase", phase),
		attribute.String("attempt.result", result),
	))
}

func recordRetryOutcome(ctx context.Context, span trace.Span, attempts int, reason string, err error) {
	span.SetAttributes(attribute.Int("request.attempt_count", attempts))
	if attempts == 1 && reason == "" {
		return
	}
	outcome := "stopped"
	switch {
	case err == nil:
		outcome = "recovered"
	// A dial timeout can match DeadlineExceeded while the caller is still live.
	case errors.Is(err, context.Canceled), ctx.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded):
		outcome = "canceled"
	case reason != "" && attempts == maxRequestRetries+1:
		outcome = "exhausted"
	}
	span.SetAttributes(attribute.String("request.retry_outcome", outcome))
}
