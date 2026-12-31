package fly

import (
	"context"
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/rehttp"
	"github.com/superfly/fly-go/internal/httpretry"
)

const maxHTTPRetries = 3

func NewHTTPClient(logger Logger, transport http.RoundTripper) (*http.Client, error) {
	retry, delay := traceHTTPRetries(
		rehttp.RetryAll(
			func(attempt rehttp.Attempt) bool {
				return !retriesDisabled(attempt.Request.Context())
			},
			rehttp.RetryMaxRetries(maxHTTPRetries),
			rehttp.RetryAny(
				rehttp.RetryTemporaryErr(),
				retryMissingAPIHost,
				rehttp.RetryAll(
					func(attempt rehttp.Attempt) bool {
						return !httpretry.StatusRetriesDisabled(attempt.Request.Context())
					},
					rehttp.RetryStatuses(502, 503),
				),
				retryIssueSSHCertificateServerError,
			),
		),
		rehttp.ExpJitterDelay(100*time.Millisecond, 1*time.Second),
	)

	retryTransport := rehttp.NewTransport(transport, retry, delay)
	retryTransport.RoundTripper = httpretry.TrackInventoryAttempts(retryTransport.RoundTripper, retriesDisabled)
	if logger != nil {
		return &http.Client{
			Transport: &LoggingTransport{
				InnerTransport: retryTransport,
				Logger:         logger,
			},
		}, nil
	}

	return &http.Client{
		Transport: retryTransport,
	}, nil
}

// A known API name can briefly have no usable addresses. Give a bodyless
// read one more dial within the existing transport budget. A negative answer
// after any previous attempt is final, even if the prior failure was different.
func retryMissingAPIHost(a rehttp.Attempt) bool {
	req := a.Request
	if a.Index != 0 || a.Error == nil || a.Response != nil || req.Context().Err() != nil {
		return false
	}
	if req.Method != http.MethodGet || (req.Body != nil && req.Body != http.NoBody) {
		return false
	}
	if req.URL.Scheme != "https" || (req.URL.Port() != "" && req.URL.Port() != "443") {
		return false
	}
	host := req.URL.Hostname()
	if !strings.EqualFold(host, "api.machines.dev") && !strings.EqualFold(host, "api.fly.io") {
		return false
	}

	return isMissingHostDial(a.Error, host) && !httpretry.IsFlapsRetry(req.Context())
}

// A proxy lookup, a read error or an error string alone is insufficient.
func isMissingHostDial(err error, host string) bool {
	op, ok := err.(*net.OpError)
	if !ok || op.Op != "dial" {
		return false
	}
	dns, ok := op.Err.(*net.DNSError)

	return ok && dns.IsNotFound && !dns.IsTimeout && !dns.IsTemporary && strings.EqualFold(dns.Name, host)
}

func retryIssueSSHCertificateServerError(attempt rehttp.Attempt) bool {
	return attempt.Response != nil &&
		attempt.Response.StatusCode == http.StatusInternalServerError &&
		actionFromCtx(attempt.Request.Context()) == "issue_ssh_certificates"
}

type LoggingTransport struct {
	InnerTransport http.RoundTripper
	Logger         Logger
	mu             sync.Mutex
}

func (t *LoggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := context.WithValue(req.Context(), contextKeyRequestStart, time.Now())
	req = req.WithContext(ctx)

	t.logRequest(req)

	resp, err := t.InnerTransport.RoundTrip(req)
	if err != nil {
		return resp, err
	}

	t.logResponse(resp)

	return resp, err
}

func (t *LoggingTransport) logRequest(req *http.Request) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.Logger.Debugf("--> %s %s\n", req.Method, req.URL)
}

func (t *LoggingTransport) logResponse(resp *http.Response) {
	t.mu.Lock()
	defer t.mu.Unlock()

	ctx := resp.Request.Context()
	if start, ok := ctx.Value(contextKeyRequestStart).(time.Time); ok {
		t.Logger.Debugf("<-- %d %s (%s)\n", resp.StatusCode, resp.Request.URL, shiftedDuration(time.Since(start), 2))
	} else {
		t.Logger.Debugf("<-- %d %s\n", resp.StatusCode, resp.Request.URL)
	}
}

func shiftedDuration(d time.Duration, dicimal int) time.Duration {
	shift := int(math.Pow10(dicimal))

	units := []time.Duration{time.Second, time.Millisecond, time.Microsecond, time.Nanosecond}
	for _, u := range units {
		if d > u {
			div := u / time.Duration(shift)
			if div == 0 {
				break
			}
			d = d / div * div

			break
		}
	}

	return d
}
