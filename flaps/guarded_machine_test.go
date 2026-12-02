package flaps

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	fly "github.com/superfly/fly-go"
)

func TestGuardedStopAndDestroyWire(t *testing.T) {
	const id = "0123456789abcd"
	guard := &fly.MachineEventPrecondition{Version: "01JC0000000000000000000000", EventID: "01JC0000000000000000000001"}
	var posts, deletes atomic.Int32
	path := "/v1/apps/probe/machines/" + id + "/versions/" + guard.Version + "/events/" + guard.EventID
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 || r.Header.Get(NonceHeader) != "fixture-lease" {
			t.Error("missing HTTP/2 or lease")
		}
		switch {
		case r.Method == "POST" && r.URL.Path == path+"/stop":
			if posts.Add(1) == 1 {
				panic(http.ErrAbortHandler)
			}
		case r.Method == "DELETE" && r.URL.Path == path && r.URL.Query().Get("kill") == "false":
			deletes.Add(1)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	t.Setenv("FLY_FLAPS_BASE_URL", srv.URL)
	client, err := NewWithOptions(t.Context(), NewClientOpts{Transport: srv.Client().Transport})
	if err != nil {
		t.Fatal(err)
	}
	in := fly.StopMachineInput{ID: id, Signal: "SIGTERM", AtEvent: guard}
	err = client.Stop(t.Context(), "probe", in, "fixture-lease")
	if !IsPeerInternalReset(err) || posts.Load() != 1 {
		t.Fatalf("reset: %v, %d calls", err, posts.Load())
	}
	if err := client.Stop(t.Context(), "probe", in, "fixture-lease"); err != nil {
		t.Fatal(err)
	}
	if err := client.Destroy(t.Context(), "probe", fly.RemoveMachineInput{ID: id, AtEvent: guard}, "fixture-lease"); err != nil {
		t.Fatal(err)
	}
	if posts.Load() != 2 || deletes.Load() != 1 {
		t.Fatalf("posts=%d deletes=%d", posts.Load(), deletes.Load())
	}
}
