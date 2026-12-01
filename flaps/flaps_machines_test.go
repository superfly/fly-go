package flaps

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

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
