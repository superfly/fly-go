package fly

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	genq "github.com/Khan/genqlient/graphql"
	"github.com/superfly/client-signals/go"
	"github.com/superfly/fly-go/internal/errno"
	"github.com/superfly/fly-go/tokens"
	"github.com/superfly/graphql"
)

// step describes one scripted RoundTrip outcome. If err is non-nil, the
// RoundTrip returns (nil, err); otherwise it returns a 200 response whose body
// is body.
type step struct {
	err  error
	body string
}

type scriptedTripper struct {
	mu    sync.Mutex
	calls int
	steps []step
}

func (s *scriptedTripper) RoundTrip(*http.Request) (*http.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls >= len(s.steps) {
		return nil, fmt.Errorf("scriptedTripper: unexpected call %d", s.calls+1)
	}
	st := s.steps[s.calls]
	s.calls++

	if st.err != nil {
		return nil, st.err
	}

	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(st.body)),
		Header:     make(http.Header),
	}, nil
}

func (s *scriptedTripper) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

// connReset returns an error that errors.Is matches as errno.ErrConnectionReset,
// shaped like what the net stack actually produces.
func connReset() error {
	return fmt.Errorf("read tcp: %w", errno.ErrConnectionReset)
}

func newTestClient(transport http.RoundTripper) *Client {
	return NewClientFromOptions(ClientOptions{
		Name:      "test",
		Version:   "0",
		BaseURL:   "http://example.test",
		Transport: &Transport{UnderlyingTransport: transport},
	})
}

func TestTransportSetDefaults_DoesNotOverrideFlyForceRegionFromTransport(t *testing.T) {
	t.Setenv("FLY_FORCE_REGION", "ord")

	transport := &Transport{FlyForceRegion: "iad"}
	opts := ClientOptions{Transport: transport}

	transport.setDefaults(&opts)

	if transport.FlyForceRegion != "iad" {
		t.Fatalf("expected FlyForceRegion to remain %q, got %q", "iad", transport.FlyForceRegion)
	}
}

func TestTransportSetDefaults_UserAgentFallsBackToFlyGoVersion(t *testing.T) {
	transport := &Transport{}
	opts := ClientOptions{}

	transport.setDefaults(&opts)

	if !strings.HasPrefix(transport.UserAgent, "fly-go/") {
		t.Fatalf("expected UserAgent to start with %q, got %q", "fly-go/", transport.UserAgent)
	}
}

func TestTransportSetDefaults_UserAgentUsesNameAndVersionWhenProvided(t *testing.T) {
	transport := &Transport{}
	opts := ClientOptions{Name: "test", Version: "0"}

	transport.setDefaults(&opts)

	if want := "test/0"; transport.UserAgent != want {
		t.Fatalf("expected UserAgent %q, got %q", want, transport.UserAgent)
	}
}

type captureTripper struct {
	req *http.Request
}

func (c *captureTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	c.req = req.Clone(req.Context())
	c.req.Header = req.Header.Clone()
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("{}")),
		Header:     make(http.Header),
	}, nil
}

type recordedRequest struct {
	path          string
	authorization string
	userAgent     string
	forceRegion   string
	forceTrace    string
}

type recordingTripper struct {
	mu       sync.Mutex
	requests []recordedRequest
}

func (r *recordingTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.requests = append(r.requests, recordedRequest{
		path:          req.URL.Path,
		authorization: req.Header.Get("Authorization"),
		userAgent:     req.Header.Get("User-Agent"),
		forceRegion:   req.Header.Get("Fly-Force-Region"),
		forceTrace:    req.Header.Get("Fly-Force-Trace"),
	})
	r.mu.Unlock()

	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"data":{}}`)),
		Header:     make(http.Header),
	}, nil
}

func (r *recordingTripper) snapshot() []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]recordedRequest(nil), r.requests...)
}

func runTestGraphQLRequest(t *testing.T, client *Client) {
	t.Helper()
	if _, err := client.Run(client.NewRequest("query Viewer { viewer { id } }")); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
}

func runTestGenqlientRequest(t *testing.T, client *Client) {
	t.Helper()
	req := &genq.Request{Query: "query Viewer { viewer { id } }"}
	resp := &genq.Response{Data: &struct{}{}}
	if err := client.GenqClient().MakeRequest(t.Context(), req, resp); err != nil {
		t.Fatalf("MakeRequest returned error: %v", err)
	}
}

func TestNewClientFromOptions_ReusedTransportKeepsCredentialsPerClient(t *testing.T) {
	recorder := &recordingTripper{}
	shared := &Transport{
		UnderlyingTransport: recorder,
		UserAgent:           "custom/1.0",
		EnableDebugTrace:    true,
		FlyForceRegion:      "iad",
	}

	first := NewClientFromOptions(ClientOptions{
		AccessToken:      "oauth_first",
		BaseURL:          "http://example.test/first",
		Transport:        shared,
		EnableDebugTrace: BoolPointer(true),
	})
	second := NewClientFromOptions(ClientOptions{
		Tokens:           tokens.Parse("oauth_second"),
		BaseURL:          "http://example.test/second",
		Transport:        shared,
		EnableDebugTrace: BoolPointer(true),
	})

	runTestGraphQLRequest(t, first)
	runTestGraphQLRequest(t, second)
	runTestGenqlientRequest(t, second)

	requests := recorder.snapshot()
	if len(requests) != 3 {
		t.Fatalf("recorded %d requests, want 3", len(requests))
	}
	for i, want := range []recordedRequest{
		{path: "/first/graphql", authorization: "Bearer oauth_first"},
		{path: "/second/graphql", authorization: "Bearer oauth_second"},
		{path: "/second/graphql", authorization: "Bearer oauth_second"},
	} {
		got := requests[i]
		if got.path != want.path || got.authorization != want.authorization {
			t.Errorf("request %d = path %q authorization %q, want path %q authorization %q", i, got.path, got.authorization, want.path, want.authorization)
		}
		if got.userAgent != "custom/1.0" || got.forceRegion != "iad" || got.forceTrace != "true" {
			t.Errorf("request %d lost custom transport settings: %+v", i, got)
		}
	}
	if shared.Tokens != nil {
		t.Fatal("NewClientFromOptions stored client credentials on the caller's transport")
	}
}

func TestNewClientFromOptions_ReusedTransportKeepsCredentialsPerClientConcurrently(t *testing.T) {
	recorder := &recordingTripper{}
	shared := &Transport{UnderlyingTransport: recorder}
	clients := []*Client{
		NewClientFromOptions(ClientOptions{AccessToken: "oauth_first", BaseURL: "http://example.test/first", Transport: shared}),
		NewClientFromOptions(ClientOptions{AccessToken: "oauth_second", BaseURL: "http://example.test/second", Transport: shared}),
	}

	const requestsPerClient = 25
	var wg sync.WaitGroup
	for _, client := range clients {
		client := client
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range requestsPerClient {
				runTestGraphQLRequest(t, client)
			}
		}()
	}
	wg.Wait()

	requests := recorder.snapshot()
	if len(requests) != len(clients)*requestsPerClient {
		t.Fatalf("recorded %d requests, want %d", len(requests), len(clients)*requestsPerClient)
	}
	for i, req := range requests {
		want := map[string]string{
			"/first/graphql":  "Bearer oauth_first",
			"/second/graphql": "Bearer oauth_second",
		}[req.path]
		if want == "" {
			t.Errorf("request %d used unexpected path %q", i, req.path)
		} else if req.authorization != want {
			t.Errorf("request %d to %q used authorization %q, want %q", i, req.path, req.authorization, want)
		}
	}
}

func TestNewClientFromOptions_PreservesTransportCredentialPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name      string
		transport *Transport
	}{
		{name: "Tokens", transport: &Transport{Tokens: tokens.Parse("oauth_transport")}},
		{name: "deprecated Token", transport: &Transport{Token: "oauth_transport"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &recordingTripper{}
			tc.transport.UnderlyingTransport = recorder
			client := NewClientFromOptions(ClientOptions{
				AccessToken: "oauth_options",
				BaseURL:     "http://example.test",
				Transport:   tc.transport,
			})

			runTestGraphQLRequest(t, client)

			requests := recorder.snapshot()
			if got, want := requests[0].authorization, "Bearer oauth_transport"; got != want {
				t.Fatalf("Authorization = %q, want %q", got, want)
			}
		})
	}
}

func TestNewClientFromOptions_EmptyCredentialsStayEmpty(t *testing.T) {
	recorder := &recordingTripper{}
	client := NewClientFromOptions(ClientOptions{
		BaseURL:   "http://example.test",
		Transport: &Transport{UnderlyingTransport: recorder},
	})

	runTestGraphQLRequest(t, client)

	requests := recorder.snapshot()
	if got, want := requests[0].authorization, "Bearer "; got != want {
		t.Fatalf("Authorization = %q, want %q", got, want)
	}
}

func TestNewClient_SendsItsCredentials(t *testing.T) {
	recorder := &recordingTripper{}
	previousBaseURL, previousTransport := baseURL, defaultTransport
	t.Cleanup(func() {
		baseURL = previousBaseURL
		defaultTransport = previousTransport
	})
	SetBaseURL("http://example.test")
	SetTransport(recorder)

	client := NewClient("oauth_client", "test", "1.0", nil)
	runTestGraphQLRequest(t, client)

	requests := recorder.snapshot()
	if got, want := requests[0].authorization, "Bearer oauth_client"; got != want {
		t.Fatalf("Authorization = %q, want %q", got, want)
	}
}

func TestTransportRoundTrip_DoesNotSetFlyForceInstanceIDHeader(t *testing.T) {
	capture := &captureTripper{}
	transport := &Transport{
		UnderlyingTransport: capture,
		UserAgent:           "test/0",
		Token:               "token",
	}

	req, err := http.NewRequest(http.MethodGet, "http://example.test", nil)
	if err != nil {
		t.Fatalf("NewRequest returned error: %v", err)
	}

	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip returned error: %v", err)
	}
	defer resp.Body.Close()

	if got := capture.req.Header.Get("Fly-Force-Instance-Id"); got != "" {
		t.Fatalf("Fly-Force-Instance-Id header = %q, want empty", got)
	}
}

func TestTransportRoundTrip_ClientSignalsAttachesHeaders(t *testing.T) {
	capture := &captureTripper{}
	sig := &clientsignals.Signals{Interactive: true, Parent: "shell"}
	transport := &Transport{UnderlyingTransport: capture, UserAgent: "test/0", ClientSignals: sig}
	transport.setDefaults(&ClientOptions{})

	req, err := http.NewRequest(http.MethodGet, "http://example.test", nil)
	if err != nil {
		t.Fatalf("NewRequest returned error: %v", err)
	}

	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip returned error: %v", err)
	}
	defer resp.Body.Close()

	if got := capture.req.Header.Get("Fly-Client-Interactive"); got != "true" {
		t.Fatalf("Fly-Client-Interactive header = %q, want %q", got, "true")
	}
	if got := capture.req.Header.Get("Fly-Client-Parent"); got != "shell" {
		t.Fatalf("Fly-Client-Parent header = %q, want %q", got, "shell")
	}

	if ua := capture.req.Header.Get("User-Agent"); !strings.Contains(ua, "interactive=") {
		t.Fatalf("User-Agent = %q, want it to contain the client signals suffix", ua)
	}
}

func TestTransportRoundTrip_ClientSignalsDisabledByDefault(t *testing.T) {
	capture := &captureTripper{}
	transport := &Transport{UnderlyingTransport: capture, UserAgent: "test/0"}
	transport.setDefaults(&ClientOptions{})

	req, err := http.NewRequest(http.MethodGet, "http://example.test", nil)
	if err != nil {
		t.Fatalf("NewRequest returned error: %v", err)
	}

	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("RoundTrip returned error: %v", err)
	}
	defer resp.Body.Close()

	for _, h := range []string{"Fly-Client-Interactive", "Fly-Client-Parent", "Fly-Client-Agent", "Fly-Client-Agent-Source", "Fly-Client-CI"} {
		if got := capture.req.Header.Get(h); got != "" {
			t.Fatalf("%s header = %q, want empty when ClientSignals is not set", h, got)
		}
	}

	if ua := capture.req.Header.Get("User-Agent"); ua != "test/0" {
		t.Fatalf("User-Agent = %q, want unchanged base UA when disabled", ua)
	}
}

type fakeLogger struct {
	lines []string
}

func (f *fakeLogger) Debug(v ...any) { f.lines = append(f.lines, fmt.Sprint(v...)) }
func (f *fakeLogger) Debugf(format string, v ...any) {
	f.lines = append(f.lines, fmt.Sprintf(format, v...))
}

func TestTransportSetDefaults_LogsClientSignalsEnabled(t *testing.T) {
	logger := &fakeLogger{}
	transport := &Transport{ClientSignals: &clientsignals.Signals{}}
	transport.setDefaults(&ClientOptions{Logger: logger})

	if len(logger.lines) != 1 {
		t.Fatalf("expected exactly one debug line logged, got %d: %v", len(logger.lines), logger.lines)
	}
	if !strings.HasPrefix(logger.lines[0], "web: client signals: enabled") {
		t.Fatalf("expected debug line to start with the web: prefix and mention client signals are enabled, got %q", logger.lines[0])
	}
}

func TestTransportSetDefaults_LogsClientSignalsDisabled(t *testing.T) {
	logger := &fakeLogger{}
	transport := &Transport{}
	transport.setDefaults(&ClientOptions{Logger: logger})

	if len(logger.lines) != 1 {
		t.Fatalf("expected exactly one debug line logged, got %d: %v", len(logger.lines), logger.lines)
	}
	if logger.lines[0] != "web: client signals: disabled" {
		t.Fatalf("expected debug line = %q, got %q", "web: client signals: disabled", logger.lines[0])
	}
}

func TestGraphQLOperationKind(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"query keyword", "query Foo { id }", "query"},
		{"mutation keyword", "mutation Foo { id }", "mutation"},
		{"subscription keyword", "subscription Foo { id }", "subscription"},
		{"anonymous selection set", "{ viewer { id } }", "query"},
		{"leading whitespace", "\n\t  query Foo { id }", "query"},
		{"leading comment", "# header\nquery Foo { id }", "query"},
		{"comment without trailing newline", "# only a comment", "unknown"},
		{"query body containing the word mutation", "query Foo { recentMutations { id } }", "query"},
		{"empty", "", "unknown"},
		{"unrecognized", "fragment Foo on Bar { id }", "unknown"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := graphQLOperationKind(tc.body)
			if got != tc.want {
				t.Fatalf("graphQLOperationKind(%q) = %q, want %q", tc.body, got, tc.want)
			}
		})
	}
}

func TestRunWithContext_ErrorNamesTheOperationNotTheQuery(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{body: `{"errors": [{"message": "You must be authenticated to view this."}]}`},
	}}
	client := newTestClient(tripper)

	req := graphql.NewRequest("query ($appName: String!) { appcompact:app(name: $appName) { id name } }")
	_, err := client.RunWithContext(ctxWithAction(context.Background(), "get_app_compact"), req)

	want := "failed to run get_app_compact: You must be authenticated to view this."
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
	// Callers such as flyctl still unwrap the GraphQL error
	var gqlErr *graphql.GraphQLError
	if !errors.As(err, &gqlErr) {
		t.Fatalf("error chain does not contain a *graphql.GraphQLError: %v", err)
	}
}

// Callers of Run, or of RunWithContext from outside the package, can't name the operation
func TestRunWithContext_ErrorKeepsTheQueryWithoutAnOperationName(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{body: `{"errors": [{"message": "You must be authenticated to view this."}]}`},
	}}
	client := newTestClient(tripper)

	_, err := client.RunWithContext(context.Background(), graphql.NewRequest("query Foo { viewer { id } }"))

	want := "failed to run query Foo { viewer { id } }: You must be authenticated to view this."
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestRunWithContext_RetriesQueryOnConnReset(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{err: connReset()},
		{err: connReset()},
		{body: `{"data": {}}`},
	}}
	client := newTestClient(tripper)

	req := graphql.NewRequest("query Foo { viewer { id } }")
	if _, err := client.RunWithContext(context.Background(), req); err != nil {
		t.Fatalf("RunWithContext returned error: %v", err)
	}
	if got := tripper.callCount(); got != 3 {
		t.Fatalf("call count = %d, want 3", got)
	}
}

func TestRunWithContext_GivesUpAfterMaxRetries(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{err: connReset()},
		{err: connReset()},
		{err: connReset()},
	}}
	client := newTestClient(tripper)

	req := graphql.NewRequest("query Foo { viewer { id } }")
	_, err := client.RunWithContext(context.Background(), req)
	if err == nil {
		t.Fatal("expected error after retries exhausted, got nil")
	}
	if !errors.Is(err, errno.ErrConnectionReset) {
		t.Fatalf("error chain does not contain ECONNRESET: %v", err)
	}
	if got := tripper.callCount(); got != 3 {
		t.Fatalf("call count = %d, want 3 (1 + 2 retries)", got)
	}
}

func TestRunWithContext_DoesNotRetryMutation(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{err: connReset()},
	}}
	client := newTestClient(tripper)

	req := graphql.NewRequest("mutation Foo { doThing { id } }")
	_, err := client.RunWithContext(context.Background(), req)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if got := tripper.callCount(); got != 1 {
		t.Fatalf("call count = %d, want 1 (no retry for mutation)", got)
	}
}

func TestRunWithContext_DoesNotRetryNonConnReset(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{err: errors.New("some other error")},
	}}
	client := newTestClient(tripper)

	req := graphql.NewRequest("query Foo { viewer { id } }")
	_, err := client.RunWithContext(context.Background(), req)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if got := tripper.callCount(); got != 1 {
		t.Fatalf("call count = %d, want 1 (no retry for non-ECONNRESET)", got)
	}
}

func TestGenqlient_RetriesQueryOnConnReset(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{err: connReset()},
		{body: `{"data": {}}`},
	}}
	client := newTestClient(tripper)

	req := &genq.Request{Query: "query Foo { viewer { id } }"}
	resp := &genq.Response{Data: &struct{}{}}
	if err := client.GenqClient().MakeRequest(context.Background(), req, resp); err != nil {
		t.Fatalf("MakeRequest returned error: %v", err)
	}
	if got := tripper.callCount(); got != 2 {
		t.Fatalf("call count = %d, want 2", got)
	}
}

func TestGenqlient_DoesNotRetryMutation(t *testing.T) {
	tripper := &scriptedTripper{steps: []step{
		{err: connReset()},
	}}
	client := newTestClient(tripper)

	req := &genq.Request{Query: "mutation Foo { doThing { id } }"}
	resp := &genq.Response{Data: &struct{}{}}
	if err := client.GenqClient().MakeRequest(context.Background(), req, resp); err == nil {
		t.Fatal("expected error, got nil")
	}
	if got := tripper.callCount(); got != 1 {
		t.Fatalf("call count = %d, want 1", got)
	}
}
