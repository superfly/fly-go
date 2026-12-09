package flaps

import (
	"context"
	"net/http"
	"testing"
	"time"

	fly "github.com/superfly/fly-go"
)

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
