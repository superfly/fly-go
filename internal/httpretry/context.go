// Package httpretry shares retry state between Flaps and the HTTP transport.
package httpretry

import "context"

type (
	flapsRetryKey      struct{}
	noStatusRetriesKey struct{}
)

// WithFlapsRetry marks a new HTTP request for an already attempted Flaps operation.
func WithFlapsRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, flapsRetryKey{}, true)
}

func IsFlapsRetry(ctx context.Context) bool {
	return ctx.Value(flapsRetryKey{}) == true
}

// WithoutStatusRetries stops the HTTP transport from sending a request again
// after a 502 or 503, for a caller with its own retry of those. Errors that
// come with no response are still retried.
func WithoutStatusRetries(ctx context.Context) context.Context {
	return context.WithValue(ctx, noStatusRetriesKey{}, true)
}

func StatusRetriesDisabled(ctx context.Context) bool {
	return ctx.Value(noStatusRetriesKey{}) == true
}
