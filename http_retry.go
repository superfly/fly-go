package fly

import (
	"context"
	"errors"
	"io"
	"net"
	"syscall"
	"time"

	"github.com/PuerkitoBio/rehttp"
	"github.com/superfly/fly-go/internal/errno"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// rehttp calls delay only when retry returns true. Record each decision once,
// using the actual jittered delay. A scheduled retry can still be canceled.
func traceHTTPRetries(retry rehttp.RetryFn, delay rehttp.DelayFn) (rehttp.RetryFn, rehttp.DelayFn) {
	decide := func(a rehttp.Attempt) bool {
		if retry(a) {
			return true
		}
		if a.Index > 0 || a.Error != nil || (a.Response != nil && a.Response.StatusCode >= 500) {
			recordHTTPRetry(a, false, 0)
		}

		return false
	}
	backoff := func(a rehttp.Attempt) time.Duration {
		d := delay(a)
		recordHTTPRetry(a, true, d)
		return d
	}

	return decide, backoff
}

// The individual HTTP span may already have ended. Use the calling operation's
// span, keeping transport retries separate from any higher-level retry loop.
func recordHTTPRetry(a rehttp.Attempt, retry bool, delay time.Duration) {
	ctx := a.Request.Context()
	span := trace.SpanFromContext(ctx)
	if !span.IsRecording() {
		return
	}
	attrs := []attribute.KeyValue{
		attribute.Int("http.attempt", a.Index+1),
		attribute.Bool("http.retry", retry),
		attribute.Bool("http.retries_disabled", retriesDisabled(ctx)),
		attribute.Bool("http.retry_limit_reached", a.Index >= maxHTTPRetries),
	}
	if retry {
		attrs = append(attrs, attribute.Float64("http.retry_delay_ms", float64(delay)/float64(time.Millisecond)))
	}
	if a.Response != nil {
		attrs = append(attrs, attribute.Int("http.response.status_code", a.Response.StatusCode))
	}
	if err := a.Error; err != nil {
		attrs = append(attrs, attribute.String("http.error.kind", httpErrorKind(ctx, err)))
		// A negative lookup can be retried even when Temporary returned false.
		if a.Response == nil && !retriesDisabled(ctx) && a.Index < maxHTTPRetries {
			temporary := retry && !isMissingHostDial(err, a.Request.URL.Hostname())
			attrs = append(attrs, attribute.Bool("http.error.temporary", temporary))
		}
		var op *net.OpError
		if errors.As(err, &op) {
			switch op.Op {
			case "dial", "read", "write":
				attrs = append(attrs, attribute.String("http.error.op", op.Op))
			}
		}
		var code syscall.Errno
		if errors.As(err, &code) {
			attrs = append(attrs, attribute.Int("http.error.errno", int(code)))
		}
	}
	span.AddEvent("http.retry_decision", trace.WithAttributes(attrs...))
}

func httpErrorKind(ctx context.Context, err error) string {
	var dns *net.DNSError
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	// A dialer's own timeout also matches context.DeadlineExceeded.
	case ctx.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.As(err, &dns):
		return "dns"
		// A native Winsock timeout can fail the net.Error timeout check.
	case errors.Is(err, errno.ErrTimedOut), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	default:
		return "other"
	}
}
