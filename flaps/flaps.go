package flaps

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/superfly/client-signals/go"
	fly "github.com/superfly/fly-go"
	"github.com/superfly/fly-go/internal/httpretry"
	"github.com/superfly/fly-go/internal/tracing"
	"github.com/superfly/fly-go/tokens"
	"github.com/superfly/macaroon"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"golang.org/x/net/http2"
)

const (
	headerFlyRequestId = "fly-request-id"
	maxRequestRetries  = 2
)

type Client struct {
	baseUrl            *url.URL
	tokens             *tokens.Tokens
	httpClient         *http.Client
	userAgent          string
	flyForceInstanceID string
	affinity           AffinityStore
	logger             fly.Logger
}

type NewClientOpts struct {
	// optional, sent with requests
	UserAgent string

	Tokens *tokens.Tokens

	// optional:
	Logger fly.Logger

	FlyForceInstanceID string

	// optional, used to construct the underlying HTTP client
	Transport http.RoundTripper

	// optional; if non-nil, attaches the Fly-Client-* headers/UA suffix
	// derived from these signals
	ClientSignals *clientsignals.Signals

	// optional; if non-nil, app affinity tokens are loaded from and saved
	// to it, so they outlive this client. The in-memory cookie jar carries
	// affinity within a client either way.
	AffinityStore AffinityStore
}

func NewWithOptions(ctx context.Context, opts NewClientOpts) (*Client, error) {
	var err error
	flapsBaseURL := os.Getenv("FLY_FLAPS_BASE_URL")
	if flapsBaseURL == "" {
		flapsBaseURL = "https://api.machines.dev"
	}

	if flapsBaseURL == "" {
		flapsBaseURL = "https://api.machines.dev"
	}
	flapsUrl, err := url.Parse(flapsBaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid FLY_FLAPS_BASE_URL '%s' with error: %w", flapsBaseURL, err)
	}

	transport := http.DefaultTransport
	if opts.Transport != nil {
		transport = opts.Transport
	}
	if opts.ClientSignals != nil {
		if opts.Logger != nil {
			sig := opts.ClientSignals
			opts.Logger.Debugf("flaps: client signals: enabled interactive=%t parent=%s agent=%q agent_source=%q ci=%t",
				sig.Interactive, sig.Parent, sig.Agent, sig.AgentSource, sig.CI)
		}
		transport = opts.ClientSignals.WrapTransport(transport)
	} else if opts.Logger != nil {
		opts.Logger.Debugf("flaps: client signals: disabled")
	}
	otelTransport := otelhttp.NewTransport(transport)
	httpClient, err := fly.NewHTTPClient(opts.Logger, otelTransport)
	if err != nil {
		return nil, fmt.Errorf("flaps: can't setup HTTP client to %s: %w", flapsUrl.String(), err)
	}

	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, fmt.Errorf("flaps: can't setup cookie jar for %s: %w", flapsUrl.String(), err)
	}
	httpClient.Jar = jar

	userAgent := fly.DefaultUserAgent()
	if opts.UserAgent != "" {
		userAgent = opts.UserAgent
	}

	flyForceInstanceID := opts.FlyForceInstanceID
	if flyForceInstanceID == "" {
		flyForceInstanceID = os.Getenv("FLY_FORCE_INSTANCE_ID")
	}

	return &Client{
		baseUrl:            flapsUrl,
		tokens:             opts.Tokens,
		httpClient:         httpClient,
		userAgent:          userAgent,
		flyForceInstanceID: flyForceInstanceID,
		affinity:           opts.AffinityStore,
		logger:             opts.Logger,
	}, nil
}

var snakeCasePattern = regexp.MustCompile("[A-Z]")

func snakeCase(s string) string {
	return snakeCasePattern.ReplaceAllStringFunc(s, func(m string) string {
		return "_" + strings.ToLower(m)
	})
}

func (f *Client) _sendRequest(ctx context.Context, method, endpoint string, in, out interface{}, headers map[string][]string) error {
	return f.sendRequestWithStatus(ctx, method, endpoint, in, out, headers, 0)
}

// A nonzero expectedStatus requires that exact response before decoding out.
func (f *Client) sendRequestWithStatus(ctx context.Context, method, endpoint string, in, out interface{}, headers map[string][]string, expectedStatus int, attrs ...attribute.KeyValue) error {
	actionName := snakeCase(actionFromContext(ctx).String())
	var caveats []string
	caveatNames, err := f.getCaveatNames()
	if err == nil {
		caveats = caveatNames
	}

	ctx, span := tracing.GetTracer().Start(ctx, fmt.Sprintf("flaps.%s", actionName), trace.WithAttributes(
		attribute.String("request.action", actionName),
		attribute.String("request.endpoint", endpoint),
		attribute.String("request.method", method),
		attribute.String("request.machine_id", machineIDFromContext(ctx)),
		attribute.StringSlice("request.caveats", caveats),
	), trace.WithAttributes(attrs...))
	defer span.End()

	var policy backoff.BackOff = &backoff.StopBackOff{}
	// The placements POST simulates placement without creating Machines.
	canRetry := method == http.MethodGet || (method == http.MethodPost && endpoint == "/platform/placements")
	if canRetry {
		b := backoff.NewExponentialBackOff()
		b.InitialInterval = 100 * time.Millisecond
		b.MaxInterval = 500 * time.Millisecond
		b.RandomizationFactor = 0.5
		policy = backoff.WithMaxRetries(b, maxRequestRetries)
	}

	var sendErr error
	var attempts int
	var reason string
	var inventoryDeadline time.Time
	attempt := func() error {
		attempts++
		attemptCtx := ctx
		var observation *attemptTrace
		if canRetry && span.IsRecording() {
			observation = &attemptTrace{start: time.Now()}
			attemptCtx = observation.withTrace(ctx)
		}
		// Each Flaps retry starts a new HTTP request with a fresh attempt index.
		if attempts > 1 {
			attemptCtx = httpretry.WithFlapsRetry(attemptCtx)
		}
		final := !inventoryDeadline.IsZero()
		client := f.httpClient
		if final {
			// One final GET, including body decoding, inside the remaining
			// budget. A redirect must not turn it into another request.
			var cancel context.CancelFunc
			attemptCtx, cancel = context.WithDeadline(fly.WithoutHTTPRetries(attemptCtx), inventoryDeadline)
			defer cancel()
			if err := ctx.Err(); err != nil {
				return backoff.Permanent(err)
			}
			if attemptCtx.Err() != nil {
				return backoff.Permanent(sendErr)
			}
			single := *client
			single.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			client = &single
		}
		resp, err := f.do(attemptCtx, client, method, endpoint, in, headers) //nolint:bodyclose // consumeResponse closes it
		if final && ctx.Err() == nil && attemptCtx.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded) {
			// Keep the original socket error when our own budget expires before headers.
			err = sendErr
		}
		sendErr = err
		if err == nil {
			var retry bool
			retry, err = consumeResponse(span, resp, out, expectedStatus)
			reason = ""
			if retry {
				reason = "http2_peer_reset"
			}
		} else if attempts == 1 && ctx.Err() == nil && httpretry.InventoryTimedOut(ctx) {
			reason = "winsock_timeout"
			inventoryDeadline = time.Now().Add(5 * time.Second)
		} else {
			reason = retryReason(err)
		}
		if final {
			reason = ""
		}
		if observation != nil && (err != nil || attempts > 1) {
			observation.record(span, attempts, reason, err, sendErr == nil)
		}
		if err != nil && reason == "" {
			return backoff.Permanent(err)
		}

		return err
	}
	err = backoff.Retry(attempt, backoff.WithContext(policy, ctx))
	if canRetry && span.IsRecording() {
		recordRetryOutcome(ctx, span, attempts, reason, err)
	}
	if sendErr != nil {
		tracing.RecordError(span, err, "failed to do request")
	}

	return err
}

// Tag only resets returned by Body.Read. A custom JSON unmarshaler can
// independently return a stream error after consuming a complete value.
type resetReader struct{ io.Reader }

type bodyResetError struct{ error }

func (e bodyResetError) Unwrap() error { return e.error }

func (r *resetReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if isPeerInternalReset(err) {
		return n, bodyResetError{err}
	}

	return n, err
}

func consumeResponse(span trace.Span, resp *http.Response, out interface{}, expectedStatus int) (bool, error) {
	defer func() {
		err := resp.Body.Close()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error closing response body:", err)
		}
	}()

	span.SetAttributes(attribute.Int("request.status_code", resp.StatusCode))
	span.SetAttributes(attribute.String("request.id", resp.Header.Get(headerFlyRequestId)))

	span.AddLink(trace.Link{SpanContext: tracing.SpanContextFromHeaders(resp)})

	if resp.StatusCode > 299 || (expectedStatus != 0 && resp.StatusCode != expectedStatus) {
		responseBody, err := io.ReadAll(resp.Body)
		if err != nil {
			responseBody = make([]byte, 0)
		}

		return false, &FlapsError{
			OriginalError:      handleAPIError(resp.StatusCode, responseBody),
			ResponseStatusCode: resp.StatusCode,
			ResponseBody:       responseBody,
			FlyRequestId:       resp.Header.Get(headerFlyRequestId),
			TraceID:            span.SpanContext().TraceID().String(),
		}
	}
	if out != nil {
		reader := &resetReader{resp.Body}
		if err := json.NewDecoder(reader).Decode(out); err != nil {
			_, reset := err.(bodyResetError)
			return reset, fmt.Errorf("failed decoding response: %w", err)
		}
	}

	return false, nil
}

// net/http supports errors.As into http2.StreamError even for its bundled
// transport. The peer-reset cause is private to each HTTP/2 implementation.
func isPeerInternalReset(err error) bool {
	stream, ok := errors.AsType[http2.StreamError](err)
	return ok && stream.Code == http2.ErrCodeInternal && stream.Cause != nil && stream.Cause.Error() == "received from peer"
}

func (f *Client) do(ctx context.Context, client *http.Client, method, endpoint string, in interface{}, headers map[string][]string) (*http.Response, error) {
	req, err := f.NewRequest(ctx, method, endpoint, in, headers)
	if err != nil {
		return nil, err
	}

	req.Header.Set("User-Agent", f.userAgent)
	f.attachAffinity(req)

	resp, err := client.Do(req)
	if err == nil {
		f.captureAffinity(resp)
	}

	return resp, err
}

func (f *Client) urlFromBaseUrl(pathAndQueryString string) (*url.URL, error) {
	endpoint, err := url.Parse(pathAndQueryString)
	if err != nil {
		return nil, fmt.Errorf("failed parsing flaps path '%s' with error: %w", pathAndQueryString, err)
	}

	return &url.URL{
		Scheme:   f.baseUrl.Scheme,
		Host:     f.baseUrl.Host,
		User:     f.baseUrl.User,
		Path:     endpoint.Path,
		RawPath:  endpoint.RawPath,
		RawQuery: endpoint.RawQuery,
	}, nil
}

// NewRequest builds a request for an already escaped API path, including any query string.
func (f *Client) NewRequest(ctx context.Context, method, path string, in interface{}, headers map[string][]string) (*http.Request, error) {
	var body io.Reader

	if headers == nil {
		headers = make(map[string][]string)
	}

	targetEndpoint, err := f.urlFromBaseUrl(fmt.Sprintf("/v1%s", path))
	if err != nil {
		return nil, err
	}

	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		headers["Content-Type"] = []string{"application/json"}
		body = bytes.NewReader(b)
	}

	req, err := http.NewRequestWithContext(ctx, method, targetEndpoint.String(), body)
	if err != nil {
		return nil, fmt.Errorf("could not create new request, %w", err)
	}
	req.Header = headers
	if f.tokens != nil {
		req.Header.Add("Authorization", f.tokens.FlapsHeader())
	}
	if f.flyForceInstanceID != "" {
		req.Header.Set("Fly-Force-Instance-Id", f.flyForceInstanceID)
	}

	return req, nil
}

func (f *Client) getCaveatNames() ([]string, error) {
	if f.tokens == nil {
		return nil, nil
	}

	tok := f.tokens.MacaroonsOnly().All()
	raws, err := macaroon.Parse(tok)
	if err != nil {
		return nil, err
	}

	m, err := macaroon.Decode(raws[0])
	if err != nil {
		return nil, err
	}

	caveats := m.UnsafeCaveats.Caveats
	caveatNames := make([]string, len(caveats))

	for i, c := range caveats {
		caveatNames[i] = c.Name()
	}

	return caveatNames, nil
}

// handleAPIError returns an error based on the status code and response body.
func handleAPIError(statusCode int, responseBody []byte) error {
	switch statusCode / 100 {
	case 1, 2, 3:
		return fmt.Errorf("API returned unexpected status, %d", statusCode)
	case 4, 5:
		apiErr := struct {
			Error   string `json:"error"`
			Message string `json:"message,omitempty"`
		}{}
		jsonErr := json.Unmarshal(responseBody, &apiErr)
		if jsonErr != nil {
			return fmt.Errorf("request returned non-2xx status: %d: %s", statusCode, string(responseBody))
		} else if apiErr.Message != "" {
			return fmt.Errorf("%s", apiErr.Message)
		}

		return errors.New(apiErr.Error)
	default:
		return errors.New("something went terribly wrong")
	}
}
