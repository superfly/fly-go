package flaps

import (
	"context"
	"net/http"
	"testing"
)

func TestSecretKeyVersionQuery(t *testing.T) {
	const base = "/v1/apps/my-app/secretkeys"
	ctx := context.Background()
	operations := []struct {
		name string
		path string
		run  func(*Client, *uint64) error
	}{
		{name: "list", path: base, run: func(client *Client, version *uint64) error {
			_, err := client.ListSecretKeys(ctx, "my-app", version)
			return err
		}},
		{name: "get", path: base + "/key", run: func(client *Client, version *uint64) error {
			_, err := client.GetSecretKey(ctx, "my-app", "key", version)
			return err
		}},
		{name: "encrypt", path: base + "/key/encrypt", run: func(client *Client, version *uint64) error {
			_, err := client.EncryptSecretKey(ctx, "my-app", "key", []byte("text"), nil, version)
			return err
		}},
		{name: "decrypt", path: base + "/key/decrypt", run: func(client *Client, version *uint64) error {
			_, err := client.DecryptSecretKey(ctx, "my-app", "key", []byte("text"), nil, version)
			return err
		}},
		{name: "sign", path: base + "/key/sign", run: func(client *Client, version *uint64) error {
			_, err := client.SignSecretKey(ctx, "my-app", "key", []byte("text"), version)
			return err
		}},
		{name: "verify", path: base + "/key/verify", run: func(client *Client, version *uint64) error {
			return client.VerifySecretKey(ctx, "my-app", "key", []byte("text"), []byte("sig"), version)
		}},
	}
	version := uint64(7)
	versions := []struct {
		name    string
		version *uint64
		query   string
	}{
		{name: "latest", version: nil, query: ""},
		{name: "versioned", version: &version, query: "?min_version=7"},
	}

	for _, operation := range operations {
		for _, v := range versions {
			t.Run(operation.name+"/"+v.name, func(t *testing.T) {
				transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{}`}
				if err := operation.run(newTestFlapsClient(t, transport), v.version); err != nil {
					t.Fatalf("request error = %v", err)
				}
				if got, want := transport.req.URL.RequestURI(), operation.path+v.query; got != want {
					t.Fatalf("request URI = %q, want %q", got, want)
				}
			})
		}
	}
}
