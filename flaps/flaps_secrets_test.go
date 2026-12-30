package flaps

import "testing"

func TestAppSecretVersionQuery(t *testing.T) {
	const base = "/v1/apps/my-app/secrets"
	version := uint64(7)
	for _, tc := range []struct {
		version *uint64
		show    bool
		query   string
	}{
		{nil, false, ""},
		{nil, true, "?show_secrets=true"},
		{&version, false, "?min_version=7"},
		{&version, true, "?min_version=7&show_secrets=true"},
	} {
		transport := &captureTripper{}
		client := newTestFlapsClient(t, transport)
		if _, err := client.ListAppSecrets(t.Context(), "my-app", tc.version, tc.show); err != nil {
			t.Fatal(err)
		}
		if got, want := transport.req.URL.RequestURI(), base+tc.query; got != want {
			t.Errorf("ListAppSecrets URI = %q, want %q", got, want)
		}

		if _, err := client.GetAppSecrets(t.Context(), "my-app", "KEY", tc.version, tc.show); err != nil {
			t.Fatal(err)
		}
		if got, want := transport.req.URL.RequestURI(), base+"/KEY"+tc.query; got != want {
			t.Errorf("GetAppSecrets URI = %q, want %q", got, want)
		}
	}
}
