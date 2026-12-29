package flaps

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	fly "github.com/superfly/fly-go"
)

// SDK users can compare inputs and use them as map keys.
var _ map[fly.LaunchMachineInput]struct{}

func TestMachineDeploymentImagePin(t *testing.T) {
	const tag = "registry.fly.io/app:latest"
	for _, pins := range []*map[string]string{nil, {tag: ""}, {tag: "sha256:" + strings.Repeat("a", 64)}} {
		in := fly.LaunchMachineInput{Config: &fly.MachineConfig{Image: tag}, ImagePins: pins}
		transport := &captureTripper{}
		client := newTestClient(t, transport)
		for _, id := range []string{"", "m123"} {
			var err error
			if id == "" {
				_, err = client.Launch(t.Context(), "app", in)
			} else {
				in.ID = id
				_, err = client.Update(t.Context(), "app", in, "")
			}
			if err != nil {
				t.Fatal(err)
			}
			var req struct {
				Config struct {
					Image string `json:"image"`
				} `json:"config"`
				Pins *map[string]string `json:"image_pins"`
			}
			if err := json.NewDecoder(transport.req.Body).Decode(&req); err != nil {
				t.Fatal(err)
			}
			if req.Config.Image != tag || !reflect.DeepEqual(req.Pins, pins) {
				t.Fatalf("id %q, want tag %q and pins %v, got %+v", id, tag, pins, req)
			}
		}
	}
}

func TestMachineRequestsEscapeParameters(t *testing.T) {
	ctx := context.Background()
	const app = "app/name"
	const id = "id?#%2F"
	tests := []struct {
		name   string
		method string
		uri    string
		run    func(*Client) error
	}{
		{
			name: "start machine", method: http.MethodPost,
			uri: "/v1/apps/app%2Fname/machines/id%3F%23%252F/start",
			run: func(c *Client) error {
				_, err := c.Start(ctx, app, id, "")
				return err
			},
		},
		{
			name: "destroy machine", method: http.MethodDelete,
			uri: "/v1/apps/app%2Fname/machines/id%3F%23%252F?kill=false",
			run: func(c *Client) error {
				return c.Destroy(ctx, app, fly.RemoveMachineInput{ID: id}, "")
			},
		},
		{
			name: "restart machine", method: http.MethodPost,
			uri: "/v1/apps/app%2Fname/machines/id%3F%23%252F/restart?force_stop=false&signal=SIGTERM+%26%23%2B&timeout=5s",
			run: func(c *Client) error {
				return c.Restart(ctx, app, fly.RestartMachineInput{ID: id, Signal: "SIGTERM &#+", Timeout: 5 * time.Second}, "")
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: "{}"}
			if err := test.run(newTestFlapsClient(t, transport)); err != nil {
				t.Fatalf("request error = %v", err)
			}
			if got := transport.req.Method; got != test.method {
				t.Errorf("method = %q, want %q", got, test.method)
			}
			if got := transport.req.URL.RequestURI(); got != test.uri {
				t.Errorf("request URI = %q, want %q", got, test.uri)
			}
		})
	}
}

func TestListMachineFilters(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: "[]"}
	client := newTestFlapsClient(t, transport)
	ctx := context.Background()

	if _, err := client.List(ctx, "my-app", "metadata.group=qa%26prod&state=started&state=stopped"); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/apps/my-app/machines?metadata.group=qa%26prod&state=started&state=stopped"; got != want {
		t.Errorf("request URI = %q, want %q", got, want)
	}

	if _, err := client.List(ctx, "my-app", "metadata.group=qa#prod"); err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if got, want := transport.req.URL.Query().Get("metadata.group"), "qa#prod"; got != want {
		t.Errorf("metadata.group = %q, want %q", got, want)
	}

	transport.req = nil
	if _, err := client.List(ctx, "my-app", "metadata.group=%zz"); err == nil {
		t.Fatal("expected an error for an invalid query escape")
	}
	if transport.req != nil {
		t.Error("unexpected request with malformed filters")
	}
}

const leaseCreated = `{"status":"success","data":{"nonce":"fed368b018e9","expires_at":1666295946,"owner":"hello@fly.io"}}`

func TestAcquireLeaseRetries(t *testing.T) {
	held := `{"status":"error","message":"machine ID m123 lease currently held by hello@fly.io","code":"invalid"}`

	tests := []struct {
		name  string
		first step
	}{
		{"lease held", step{statusCode: http.StatusConflict, body: held}},
		{"machine not found", step{statusCode: http.StatusNotFound, body: `{"error":"machine not found"}`}},
		{"request timeout", step{statusCode: http.StatusRequestTimeout, body: `{"error":"timeout"}`}},
		{"rate limited", step{statusCode: http.StatusTooManyRequests, body: `{"error":"rate limit exceeded"}`}},
		{"server error", step{statusCode: http.StatusInternalServerError, body: `{"error":"internal"}`}},
		{"connection reset", step{err: connReset()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tripper := &scriptedTripper{steps: []step{
				tt.first,
				{statusCode: http.StatusCreated, body: leaseCreated},
			}}
			client := newTestClient(t, tripper)

			lease, err := client.AcquireLease(t.Context(), "my-app", "m123", nil)
			if err != nil {
				t.Fatalf("AcquireLease() error = %v", err)
			}
			if lease.Data == nil || lease.Data.Nonce != "fed368b018e9" {
				t.Fatalf("AcquireLease() = %#v, want nonce fed368b018e9", lease)
			}
			if got := tripper.callCount(); got != 2 {
				t.Fatalf("call count = %d, want 2", got)
			}
		})
	}
}

func TestAcquireLeaseStopsOnClientError(t *testing.T) {
	statuses := []int{
		http.StatusBadRequest,
		http.StatusUnauthorized,
		http.StatusForbidden,
		http.StatusUnprocessableEntity,
	}
	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			tripper := &scriptedTripper{steps: []step{
				{statusCode: status, body: `{"error":"nope"}`},
				{statusCode: http.StatusCreated, body: leaseCreated},
			}}
			client := newTestClient(t, tripper)

			_, err := client.AcquireLease(t.Context(), "my-app", "m123", nil)

			var ferr *FlapsError
			if !errors.As(err, &ferr) || ferr.ResponseStatusCode != status {
				t.Fatalf("AcquireLease() error = %v, want a FlapsError with status %d", err, status)
			}
			if !strings.Contains(err.Error(), "failed to get lease on VM m123: nope") {
				t.Fatalf("AcquireLease() error = %q, want the lease prefix and the API message", err)
			}
			if got := tripper.callCount(); got != 1 {
				t.Fatalf("call count = %d, want 1", got)
			}
		})
	}
}

// A 301 with no Location header is handed back by net/http instead of being
// followed, so it reaches AcquireLease the same way a 300 does.
func TestAcquireLeaseStopsOnUnexpectedRedirect(t *testing.T) {
	statuses := []int{
		http.StatusMultipleChoices,
		http.StatusMovedPermanently,
	}
	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			tripper := &scriptedTripper{steps: []step{
				{statusCode: status, body: `{"error":"moved"}`},
				{statusCode: http.StatusCreated, body: leaseCreated},
			}}
			client := newTestClient(t, tripper)

			_, err := client.AcquireLease(t.Context(), "my-app", "m123", nil)

			var ferr *FlapsError
			if !errors.As(err, &ferr) || ferr.ResponseStatusCode != status {
				t.Fatalf("AcquireLease() error = %v, want a FlapsError with status %d", err, status)
			}
			if got := tripper.callCount(); got != 1 {
				t.Fatalf("call count = %d, want 1", got)
			}
		})
	}
}
