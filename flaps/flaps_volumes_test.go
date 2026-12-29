package flaps

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	fly "github.com/superfly/fly-go"
)

type volumeCreateServer struct {
	mu     sync.Mutex
	bodies []map[string]any
}

// newVolumeCreateServer serves POST /v1/apps/my-app/volumes with respBody and
// points the flaps client at it, so requests go through the SDK's real transport.
func newVolumeCreateServer(t *testing.T, respBody string) (*Client, *volumeCreateServer) {
	t.Helper()
	rec := &volumeCreateServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/apps/my-app/volumes" {
			t.Errorf("request = %s %s, want POST /v1/apps/my-app/volumes", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("decode body %q: %v", raw, err)
		}
		rec.mu.Lock()
		rec.bodies = append(rec.bodies, body)
		rec.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, respBody)
	}))
	t.Cleanup(srv.Close)

	t.Setenv("FLY_FLAPS_BASE_URL", srv.URL)
	client, err := NewWithOptions(context.Background(), NewClientOpts{})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}

	return client, rec
}

func TestCreateVolumePreferHostFeatures(t *testing.T) {
	tests := []struct {
		name     string
		prefer   []string
		wantSent bool
	}{
		{name: "nil", prefer: nil},
		{name: "empty", prefer: []string{}},
		{name: "populated", prefer: []string{"storage-tier-1"}, wantSent: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, rec := newVolumeCreateServer(t, `{"id":"vol_123"}`)

			_, err := client.CreateVolume(context.Background(), "my-app", fly.CreateVolumeRequest{
				Name:               "pg_data",
				Region:             "fra",
				PreferHostFeatures: tt.prefer,
			})
			if err != nil {
				t.Fatalf("CreateVolume: %v", err)
			}
			rec.mu.Lock()
			bodies := rec.bodies
			rec.mu.Unlock()
			if got := len(bodies); got != 1 {
				t.Fatalf("requests = %d, want 1", got)
			}
			body := bodies[0]

			got, sent := body["prefer_host_features"]
			if sent != tt.wantSent {
				t.Fatalf("prefer_host_features present = %v, want %v (body %v)", sent, tt.wantSent, body)
			}
			if tt.wantSent {
				list, ok := got.([]any)
				if !ok || len(list) != 1 || list[0] != "storage-tier-1" {
					t.Fatalf("prefer_host_features = %#v, want [storage-tier-1]", got)
				}
			}
		})
	}
}

func TestCreateVolumePreferredHostFeaturesMatched(t *testing.T) {
	tests := []struct {
		name string
		body string
		want *bool
	}{
		{name: "true", body: `{"id":"vol_123","preferred_host_features_matched":true}`, want: fly.Pointer(true)},
		{name: "false", body: `{"id":"vol_123","preferred_host_features_matched":false}`, want: fly.Pointer(false)},
		{name: "missing", body: `{"id":"vol_123"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _ := newVolumeCreateServer(t, tt.body)

			vol, err := client.CreateVolume(context.Background(), "my-app", fly.CreateVolumeRequest{
				Name:               "pg_data",
				Region:             "fra",
				PreferHostFeatures: []string{"storage-tier-1"},
			})
			if err != nil {
				t.Fatalf("CreateVolume: %v", err)
			}
			if vol.ID != "vol_123" {
				t.Fatalf("ID = %q, want vol_123", vol.ID)
			}
			switch {
			case tt.want == nil && vol.PreferredHostFeaturesMatched != nil:
				t.Fatalf("PreferredHostFeaturesMatched = %v, want nil", *vol.PreferredHostFeaturesMatched)
			case tt.want != nil && vol.PreferredHostFeaturesMatched == nil:
				t.Fatalf("PreferredHostFeaturesMatched = nil, want %v", *tt.want)
			case tt.want != nil && *vol.PreferredHostFeaturesMatched != *tt.want:
				t.Fatalf("PreferredHostFeaturesMatched = %v, want %v", *vol.PreferredHostFeaturesMatched, *tt.want)
			}
		})
	}
}

func TestCreateVolumeSnapshotEscapesPathParameters(t *testing.T) {
	recorder := &roundTripRecorder{}
	client := newTestClient(t, recorder)
	if err := client.CreateVolumeSnapshot(context.Background(), "app/name", "id?#%2F"); err != nil {
		t.Fatalf("CreateVolumeSnapshot() error = %v", err)
	}
	const wantURI = "/v1/apps/app%2Fname/volumes/id%3F%23%252F/snapshots"
	if recorder.req.Method != http.MethodPost || recorder.req.URL.RequestURI() != wantURI {
		t.Errorf("request = %s %s, want POST %s", recorder.req.Method, recorder.req.URL.RequestURI(), wantURI)
	}
}
