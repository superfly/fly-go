package flaps

import (
	"context"
	"net/http"
	"testing"
)

func TestDeleteIPAssignmentEscapesPathParameters(t *testing.T) {
	tests := []struct {
		name string
		ip   string
		uri  string
	}{
		{name: "reserved characters", ip: "id?#%2F", uri: "/v1/apps/app%2Fname/ip_assignments/id%3F%23%252F"},
		{name: "IPv6", ip: "2001:db8::1", uri: "/v1/apps/app%2Fname/ip_assignments/2001:db8::1"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := &roundTripRecorder{}
			client := newTestClient(t, recorder)
			if err := client.DeleteIPAssignment(context.Background(), "app/name", test.ip); err != nil {
				t.Fatalf("DeleteIPAssignment() error = %v", err)
			}
			if recorder.req.Method != http.MethodDelete || recorder.req.URL.RequestURI() != test.uri {
				t.Errorf("request = %s %s, want DELETE %s", recorder.req.Method, recorder.req.URL.RequestURI(), test.uri)
			}
		})
	}
}
