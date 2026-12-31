package httpretry

import (
	"context"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/superfly/fly-go/internal/errno"
)

type inventoryKey struct{}

// Only the synchronous Flaps and transport loops access this state.
// Trace callbacks can outlive RoundTrip and use separate atomics below.
type inventoryRead struct {
	observed bool
	timedOut bool
}

// WithInventoryRead scopes recovery to a single SDK operation. WaitForApp
// uses the same URL as GetApp, and a Machine list can loop on a 404.
func WithInventoryRead(ctx context.Context, app string) context.Context {
	if runtime.GOOS != "windows" || app == "" || app == "." || app == ".." || strings.Contains(app, "/") {
		return ctx
	}

	return context.WithValue(ctx, inventoryKey{}, new(inventoryRead))
}

func InventoryTimedOut(ctx context.Context) bool {
	r, ok := ctx.Value(inventoryKey{}).(*inventoryRead)

	return ok && r.timedOut
}

type inventoryTransport struct {
	next     http.RoundTripper
	disabled func(context.Context) bool
}

// TrackInventoryAttempts observes individual requests below rehttp and
// before http.Client wraps errors or follows redirects.
func TrackInventoryAttempts(next http.RoundTripper, disabled func(context.Context) bool) http.RoundTripper {
	if runtime.GOOS != "windows" {
		return next
	}

	return inventoryTransport{next, disabled}
}

func (t inventoryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	r, ok := ctx.Value(inventoryKey{}).(*inventoryRead)
	if !ok {
		return t.next.RoundTrip(req)
	}
	// A custom transport may reuse the context for unrelated requests.
	ctx = context.WithValue(ctx, inventoryKey{}, nil)
	first := !r.observed
	r.observed = true
	if !first || t.disabled(ctx) || !inventoryGET(req) {
		return t.next.RoundTrip(req.WithContext(ctx))
	}

	var connections atomic.Int32
	var wrote, excluded atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		// A proxy CONNECT read can return the same error as the application GET.
		// Also exclude requests already replayed by net/http.
		GetConn: func(addr string) {
			if !strings.EqualFold(addr, "api.machines.dev:443") {
				excluded.Store(true)
			}
			connections.Add(1)
		},
		WroteRequest:         func(info httptrace.WroteRequestInfo) { wrote.Store(info.Err == nil) },
		GotFirstResponseByte: func() { excluded.Store(true) },
	})
	resp, err := t.next.RoundTrip(req.WithContext(ctx))
	r.timedOut = resp == nil && connections.Load() == 1 && !excluded.Load() && winsockTimeout(err, wrote.Load())

	return resp, err
}

func inventoryGET(req *http.Request) bool {
	u := req.URL

	return req.Method == http.MethodGet && (req.Body == nil || req.Body == http.NoBody) && req.Response == nil &&
		u.Scheme == "https" && u.RawQuery == "" && u.User == nil &&
		(strings.EqualFold(u.Host, "api.machines.dev") || strings.EqualFold(u.Host, "api.machines.dev:443"))
}

func winsockTimeout(err error, wrote bool) bool {
	op, ok := err.(*net.OpError)
	if !ok || op.Net != "tcp" {
		return false
	}
	call, ok := op.Err.(*os.SyscallError)
	if !ok || call.Err != errno.ErrTimedOut {
		return false
	}

	return op.Op == "dial" && call.Syscall == "connectex" && !wrote ||
		op.Op == "read" && call.Syscall == "wsarecv" && wrote
}
