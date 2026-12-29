// Package httpretry shares retry state between Flaps and the HTTP transport.
package httpretry

import "context"

type flapsRetryKey struct{}

// WithFlapsRetry marks a new HTTP request for an already attempted Flaps operation.
func WithFlapsRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, flapsRetryKey{}, true)
}

func IsFlapsRetry(ctx context.Context) bool {
	return ctx.Value(flapsRetryKey{}) == true
}
