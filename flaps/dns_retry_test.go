package flaps

import (
	"errors"
	"io"
	"net"
	"testing"

	fly "github.com/superfly/fly-go"
)

// Ensure GetApp can recover from one missing DNS answer and both retry layers stop on a second.
func TestGetAppDNSRetry(t *testing.T) {
	t.Setenv("FLY_FLAPS_BASE_URL", "")
	missing := func() error {
		return &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{
			Name: "api.machines.dev", Err: "no such host", IsNotFound: true,
		}}
	}
	first, second := missing(), missing()
	timeout := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{
		Name: "api.machines.dev", IsTimeout: true, IsTemporary: true,
	}}
	for _, tc := range []struct {
		name     string
		steps    []step
		disabled bool
		wantErr  error
	}{
		{"recovered", []step{{err: first}, {body: `{"name":"example"}`}}, false, nil},
		{"persistent", []step{{err: first}, {err: second}}, false, second},
		{"disabled", []step{{err: first}}, true, first},
		{"Flaps retry", []step{{err: io.EOF}, {err: second}}, false, second},
		{"temporary after Flaps retry", []step{{err: io.EOF}, {err: timeout}, {body: `{"name":"example"}`}}, false, nil},
		{"already retried", []step{{err: timeout}, {err: second}}, false, second},
		{"temporary failures", []step{{err: timeout}, {err: timeout}, {err: timeout}, {err: timeout}}, false, timeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tripper := &scriptedTripper{steps: tc.steps}
			ctx := t.Context()
			if tc.disabled {
				ctx = fly.WithoutHTTPRetries(ctx)
			}
			client, err := NewWithOptions(ctx, NewClientOpts{Transport: tripper})
			if err != nil {
				t.Fatal(err)
			}
			app, err := client.GetApp(ctx, "example")
			if !errors.Is(err, tc.wantErr) || tripper.callCount() != len(tc.steps) {
				t.Fatalf("GetApp error = %v, calls = %d", err, tripper.callCount())
			}
			if tc.wantErr == nil && (app == nil || app.Name != "example") {
				t.Errorf("GetApp returned %#v", app)
			}
		})
	}
}
