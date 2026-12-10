package fly

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	_ "github.com/Khan/genqlient/generate"
	genq "github.com/Khan/genqlient/graphql"
	"github.com/cenkalti/backoff/v4"
	"github.com/superfly/client-signals/go"
	"github.com/superfly/fly-go/internal/errno"
	"github.com/superfly/fly-go/tokens"
	"github.com/superfly/graphql"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// graphQLOperationKind returns "query", "mutation", "subscription", or
// "unknown" if body does not begin with a recognizable operation.
func graphQLOperationKind(body string) string {
	// Drop leading whitespace and comments
	i := 0
	for i < len(body) {
		switch body[i] {
		case ' ', '\t', '\n', '\r', ',':
			i++

			continue
		case '#':
			for i < len(body) && body[i] != '\n' {
				i++
			}

			continue
		}

		break
	}
	rest := body[i:]
	switch {
	case strings.HasPrefix(rest, "mutation"):
		return "mutation"
	case strings.HasPrefix(rest, "subscription"):
		return "subscription"
	case strings.HasPrefix(rest, "query"), strings.HasPrefix(rest, "{"):
		return "query"
	}

	return "unknown"
}

// retryQueryOnConnReset runs op, retrying ECONNRESET failures when the request
// is a query. Mutations and other errors return immediately.
//
// This is a separate layer from the rehttp retries in NewHTTPClient because
// rehttp operates at the HTTP transport and has no way to tell a query from a
// mutation; retrying ECONNRESET safely requires the idempotency signal that
// only exists here.
func retryQueryOnConnReset(ctx context.Context, isQuery bool, op func() error) error {
	if !isQuery {
		return op()
	}

	b := backoff.NewExponentialBackOff()
	b.InitialInterval = 100 * time.Millisecond
	b.MaxInterval = 500 * time.Millisecond
	b.RandomizationFactor = 0.5

	return backoff.Retry(func() error {
		err := op()
		switch {
		case err == nil:
			return nil
		case errors.Is(err, errno.ErrConnectionReset):
			return err
		default:
			return backoff.Permanent(err)
		}
	}, backoff.WithContext(backoff.WithMaxRetries(b, 2), ctx))
}

var (
	baseURL          string
	errorLog         bool
	instrumenter     InstrumentationService
	defaultTransport http.RoundTripper = http.DefaultTransport
)

var contextKeyAction = contextKey("gql_action")

func ctxWithAction(ctx context.Context, action string) context.Context {
	return context.WithValue(ctx, contextKeyAction, action)
}

func actionFromCtx(ctx context.Context) string {
	action := ctx.Value(contextKeyAction)
	if action != nil {
		return action.(string)
	}

	return "unknown_actiom"
}

// SetBaseURL - Sets the base URL for the API
func SetBaseURL(url string) {
	baseURL = url
}

// SetErrorLog - Sets whether errors should be loddes
func SetErrorLog(log bool) {
	errorLog = log
}

func SetInstrumenter(i InstrumentationService) {
	instrumenter = i
}

func SetTransport(t http.RoundTripper) {
	defaultTransport = t
}

type InstrumentationService interface {
	ReportCallTiming(duration time.Duration)
}

// Client - API client encapsulating the http and GraphQL clients
type Client struct {
	httpClient *http.Client
	client     *graphql.Client
	genqClient genq.Client
	tokens     *tokens.Tokens
	logger     Logger
}

func (c *Client) Authenticated() bool {
	return c.tokens.GraphQL() != ""
}

func (c *Client) GenqClient() genq.Client          { return c.genqClient }
func (c *Client) SetGenqClient(client genq.Client) { c.genqClient = client }

// NewClient - creates a new Client, takes an access token
func NewClient(accessToken, name, version string, logger Logger) *Client {
	return NewClientFromOptions(ClientOptions{
		AccessToken: accessToken,
		Name:        name,
		Version:     version,
		Logger:      logger,
		BaseURL:     baseURL,
	})
}

type ClientOptions struct {
	AccessToken        string
	Tokens             *tokens.Tokens
	Name               string
	Version            string
	BaseURL            string
	Logger             Logger
	EnableDebugTrace   *bool
	FlyForceRegion     *string
	FlyForceInstanceID *string
	Transport          *Transport
	ClientSignals      *clientsignals.Signals
}

func (opts ClientOptions) tokens() *tokens.Tokens {
	if opts.Tokens == nil {
		opts.Tokens = tokens.Parse(opts.AccessToken)
	}

	return opts.Tokens
}

func (t *Transport) setDefaults(opts *ClientOptions) {
	if t.UnderlyingTransport == nil {
		t.UnderlyingTransport = defaultTransport
	}

	if t.Tokens == nil && t.Token == "" {
		t.Tokens = opts.tokens()
	}

	if t.UserAgent == "" {
		if opts.Name == "" && opts.Version == "" {
			t.UserAgent = DefaultUserAgent()
		} else {
			t.UserAgent = fmt.Sprintf("%s/%s", opts.Name, opts.Version)
		}
	}

	if opts.EnableDebugTrace != nil {
		t.EnableDebugTrace = *opts.EnableDebugTrace
	} else {
		v := os.Getenv("FLY_FORCE_TRACE")
		t.EnableDebugTrace = v != "" && v != "0" && v != "false"
	}

	if opts.FlyForceRegion != nil {
		t.FlyForceRegion = *opts.FlyForceRegion
	} else if t.FlyForceRegion == "" {
		if v := os.Getenv("FLY_FORCE_REGION"); v != "" {
			t.FlyForceRegion = v
		}
	}

	if opts.ClientSignals != nil {
		t.ClientSignals = opts.ClientSignals
	}

	if t.ClientSignals != nil {
		if opts.Logger != nil {
			sig := t.ClientSignals
			opts.Logger.Debugf("web: client signals: enabled interactive=%t parent=%s agent=%q agent_source=%q ci=%t",
				sig.Interactive, sig.Parent, sig.Agent, sig.AgentSource, sig.CI)
		}
		t.UnderlyingTransport = t.ClientSignals.WrapTransport(t.UnderlyingTransport)
	} else if opts.Logger != nil {
		opts.Logger.Debugf("web: client signals: disabled")
	}
}

func NewClientFromOptions(opts ClientOptions) *Client {
	if opts.BaseURL == "" {
		opts.BaseURL = baseURL
	}

	transport := opts.Transport
	if transport == nil {
		transport = &Transport{}
	} else {
		transportCopy := *transport
		transport = &transportCopy
	}
	transport.setDefaults(&opts)

	httpClient, _ := NewHTTPClient(opts.Logger, transport)
	url := fmt.Sprintf("%s/graphql", opts.BaseURL)
	client := graphql.NewClient(url, graphql.WithHTTPClient(httpClient))
	genqClient := genq.NewClient(url, httpClient)
	tracingGenqClient := &tracingGenqlientClient{
		client: genqClient,
	}

	return &Client{httpClient, client, tracingGenqClient, opts.tokens(), opts.Logger}
}

// NewRequest - creates a new GraphQL request
func (*Client) NewRequest(q string) *graphql.Request {
	q = compactQueryString(q)
	return graphql.NewRequest(q)
}

// Run - Runs a GraphQL request
func (c *Client) Run(req *graphql.Request) (Query, error) {
	return c.RunWithContext(context.Background(), req)
}

func (c *Client) Logger() Logger { return c.logger }

func (c *Client) getRequestType(r *graphql.Request) string {
	return graphQLOperationKind(r.Query())
}

func (c *Client) getErrorFromErrors(errors Errors) string {
	errs := []string{}
	for _, err := range errors {
		errs = append(errs, err.Message)
	}

	return strings.Join(errs, ",")
}

// RunWithContext - Runs a GraphQL request within a Go context
func (c *Client) RunWithContext(ctx context.Context, req *graphql.Request) (Query, error) {
	tracer := otel.GetTracerProvider().Tracer("github.com/superfly/fly-go")
	ctx, span := tracer.Start(ctx, fmt.Sprintf("web.%s", actionFromCtx(ctx)), trace.WithAttributes(
		attribute.String("request.action", actionFromCtx(ctx)),
		attribute.String("request.type", c.getRequestType(req)),
	))
	defer span.End()

	if instrumenter != nil {
		start := time.Now()
		defer func() {
			instrumenter.ReportCallTiming(time.Since(start))
		}()
	}

	var resp Query
	isQuery := c.getRequestType(req) == "query"
	err := retryQueryOnConnReset(ctx, isQuery, func() error {
		resp = Query{}
		return c.client.Run(ctx, req, &resp)
	})

	if resp.Errors != nil {
		span.RecordError(errors.New(c.getErrorFromErrors(resp.Errors)))
		span.SetStatus(codes.Error, "failed to do grapqhl request")
	}

	if resp.Errors != nil && errorLog {
		fmt.Fprintf(os.Stderr, "Error: %+v\n", resp.Errors)
	}

	if err == nil {
		return resp, nil
	}

	// The operation's name says which query failed; the query itself would be most of the message.
	// Callers outside this package can't set one, so their errors keep the query.
	failed := req.Query()
	if action, ok := ctx.Value(contextKeyAction).(string); ok {
		failed = action
	}

	return resp, fmt.Errorf("failed to run %s: %w", failed, err)
}

var compactPattern = regexp.MustCompile(`\s+`)

func compactQueryString(q string) string {
	q = strings.TrimSpace(q)
	return compactPattern.ReplaceAllString(q, " ")
}

// GetAccessToken - uses email, password and possible otp to get token
func GetAccessToken(ctx context.Context, email, password, otp string) (token string, err error) {
	var postData bytes.Buffer
	if err = json.NewEncoder(&postData).Encode(map[string]any{
		"data": map[string]any{
			"attributes": map[string]string{
				"email":    email,
				"password": password,
				"otp":      otp,
			},
		},
	}); err != nil {
		return
	}

	url := fmt.Sprintf("%s/api/v1/sessions", baseURL)

	var req *http.Request
	if req, err = http.NewRequestWithContext(ctx, http.MethodPost, url, &postData); err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")

	var res *http.Response
	if res, err = http.DefaultClient.Do(req); err != nil {
		return
	}
	defer func() {
		closeErr := res.Body.Close()
		if err == nil {
			err = closeErr
		}
	}()

	switch {
	case res.StatusCode >= http.StatusInternalServerError:
		err = errors.New("an unknown server error occurred, please try again")
	case res.StatusCode >= http.StatusBadRequest:
		err = errors.New("incorrect email and password combination")
	default:
		var result map[string]map[string]map[string]string

		if err = json.NewDecoder(res.Body).Decode(&result); err == nil {
			token = result["data"]["attributes"]["access_token"]
		}
	}

	return
}

type Transport struct {
	UnderlyingTransport http.RoundTripper
	UserAgent           string
	Token               string // deprecated
	Tokens              *tokens.Tokens
	EnableDebugTrace    bool
	FlyForceRegion      string
	ClientSignals       *clientsignals.Signals
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.addAuthorization(req)

	req.Header.Set("User-Agent", t.UserAgent)

	if t.EnableDebugTrace {
		req.Header.Set("Fly-Force-Trace", "true")
	}

	if t.FlyForceRegion != "" {
		req.Header.Set("Fly-Force-Region", t.FlyForceRegion)
	}

	return t.UnderlyingTransport.RoundTrip(req)
}

func (t *Transport) tokens() *tokens.Tokens {
	if t.Tokens == nil {
		t.Tokens = tokens.Parse(t.Token)
	}

	return t.Tokens
}

func (t *Transport) addAuthorization(req *http.Request) {
	hdr, ok := req.Context().Value(contextKeyAuthorization).(string)
	if !ok {
		hdr = t.tokens().GraphQLHeader()
	}
	req.Header.Set("Authorization", hdr)
}

// tracingGenqlientClient wraps a genqlient client to add OTEL tracing with operation names
type tracingGenqlientClient struct {
	client genq.Client
}

func (c *tracingGenqlientClient) MakeRequest(ctx context.Context, req *genq.Request, resp *genq.Response) error {
	tracer := otel.GetTracerProvider().Tracer("github.com/superfly/fly-go")

	// Create span name based on operation name if available, otherwise use generic name
	spanName := "graphql.request"
	if req.OpName != "" {
		spanName = fmt.Sprintf("graphql.%s", req.OpName)
	}

	ctx, span := tracer.Start(ctx, spanName)
	defer span.End()

	if instrumenter != nil {
		start := time.Now()
		defer func() {
			instrumenter.ReportCallTiming(time.Since(start))
		}()
	}

	isQuery := graphQLOperationKind(req.Query) == "query"

	return retryQueryOnConnReset(ctx, isQuery, func() error {
		return c.client.MakeRequest(ctx, req, resp)
	})
}
