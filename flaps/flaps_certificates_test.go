package flaps

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	fly "github.com/superfly/fly-go"
)

type certificateRequest struct {
	method, path string
	body         map[string]any
}

// newCertificateServer answers every request with respBody, records it, and points a flaps
// client at it.
func newCertificateServer(t *testing.T, respBody string) (*Client, *[]certificateRequest) {
	t.Helper()
	var reqs []certificateRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		var body map[string]any
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Errorf("decode body %q: %v", raw, err)
			}
		}
		reqs = append(reqs, certificateRequest{r.Method, r.URL.EscapedPath(), body})
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, respBody)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("FLY_FLAPS_BASE_URL", srv.URL)
	client, err := NewWithOptions(context.Background(), NewClientOpts{})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}

	return client, &reqs
}

const certificateDetailJSON = `{
	"hostname": "example.com",
	"key_types": ["ecdsa-p384", "rsa-2048"],
	"certificates": [{"source": "fly", "status": "active", "issued": [
		{"type": "ecdsa", "key_type": "ecdsa-p384", "expires_at": "2027-03-01T00:00:00Z"}
	]}]
}`

func TestCreateACMECertificateKeyTypes(t *testing.T) {
	tests := []struct {
		name     string
		keyTypes []string
		wantSent bool
	}{
		{name: "nil", keyTypes: nil},
		{name: "empty", keyTypes: []string{}},
		{name: "populated", keyTypes: []string{"ecdsa-p384"}, wantSent: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reqs := newCertificateServer(t, certificateDetailJSON)

			out, err := client.CreateACMECertificate(context.Background(), "my-app", fly.CreateCertificateRequest{
				Hostname: "example.com",
				KeyTypes: tt.keyTypes,
			})
			if err != nil {
				t.Fatalf("CreateACMECertificate: %v", err)
			}
			if len(*reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(*reqs))
			}
			req := (*reqs)[0]
			if req.method != http.MethodPost || req.path != "/v1/apps/my-app/certificates/acme" {
				t.Fatalf("request = %s %s, want POST /v1/apps/my-app/certificates/acme", req.method, req.path)
			}
			got, sent := req.body["key_types"]
			if sent != tt.wantSent {
				t.Fatalf("key_types present = %v, want %v (body %v)", sent, tt.wantSent, req.body)
			}
			if sent {
				if list, ok := got.([]any); !ok || len(list) != 1 || list[0] != "ecdsa-p384" {
					t.Fatalf("key_types = %#v, want [ecdsa-p384]", got)
				}
			}
			if len(out.KeyTypes) != 2 || out.KeyTypes[0] != "ecdsa-p384" {
				t.Fatalf("response KeyTypes = %v", out.KeyTypes)
			}
			if got := out.Certificates[0].Issued[0].KeyType; got != "ecdsa-p384" {
				t.Fatalf("issued KeyType = %q, want ecdsa-p384", got)
			}
		})
	}
}

func TestUpdateCertificate(t *testing.T) {
	tests := []struct {
		name     string
		keyTypes []string
		want     any
	}{
		// Nil goes back to the defaults, so it must reach the server as null, not be left out.
		{name: "nil", keyTypes: nil, want: nil},
		{name: "populated", keyTypes: []string{"ecdsa-p384"}, want: []any{"ecdsa-p384"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, reqs := newCertificateServer(t, certificateDetailJSON)

			out, err := client.UpdateCertificate(context.Background(), "my-app", "*.example.com", fly.UpdateCertificateRequest{KeyTypes: tt.keyTypes})
			if err != nil {
				t.Fatalf("UpdateCertificate: %v", err)
			}
			if len(*reqs) != 1 {
				t.Fatalf("requests = %d, want 1", len(*reqs))
			}
			req := (*reqs)[0]
			if req.method != http.MethodPatch || req.path != "/v1/apps/my-app/certificates/%2A.example.com" {
				t.Fatalf("request = %s %s, want PATCH /v1/apps/my-app/certificates/%%2A.example.com", req.method, req.path)
			}
			got, sent := req.body["key_types"]
			if !sent {
				t.Fatalf("key_types missing from body %v", req.body)
			}
			if tt.want == nil {
				if got != nil {
					t.Fatalf("key_types = %#v, want null", got)
				}
			} else if list, ok := got.([]any); !ok || len(list) != 1 || list[0] != "ecdsa-p384" {
				t.Fatalf("key_types = %#v, want %v", got, tt.want)
			}
			if out.Hostname != "example.com" {
				t.Fatalf("response Hostname = %q", out.Hostname)
			}
		})
	}
}
