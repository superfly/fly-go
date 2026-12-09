package fly

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestIssueSSHCertificateRetriesServerError(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			http.Error(w, "temporary failure", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"data":{"issueCertificate":{"certificate":"certificate","key":null}}}`)
	}))
	t.Cleanup(srv.Close)

	client := NewClientFromOptions(ClientOptions{BaseURL: srv.URL})
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	cert, err := client.IssueSSHCertificate(context.Background(), "org", []string{"root"}, []string{"app"}, nil, pub)
	if err != nil {
		t.Fatal(err)
	}
	if cert.Certificate != "certificate" {
		t.Fatalf("certificate = %q, want certificate", cert.Certificate)
	}
	if attempts.Load() != 2 {
		t.Fatalf("attempts = %d, want 2", attempts.Load())
	}
}

func TestIssueSSHCertificateStopsAfterFourServerErrors(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		http.Error(w, "temporary failure", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	client := NewClientFromOptions(ClientOptions{BaseURL: srv.URL})
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := client.IssueSSHCertificate(context.Background(), "org", []string{"root"}, []string{"app"}, nil, pub); err == nil {
		t.Fatal("expected error")
	}
	if attempts.Load() != 4 {
		t.Fatalf("attempts = %d, want 4", attempts.Load())
	}
}

func TestIssueSSHCertificateStopsRetryingWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		cancel()
		http.Error(w, "temporary failure", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	client := NewClientFromOptions(ClientOptions{BaseURL: srv.URL})
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	if _, err := client.IssueSSHCertificate(ctx, "org", []string{"root"}, []string{"app"}, nil, pub); err == nil {
		t.Fatal("expected error")
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1", attempts.Load())
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("canceled request took %s", elapsed)
	}
}

func TestIssueSSHCertificateDoesNotRetryClientError(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		http.Error(w, "bad request", http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)

	client := NewClientFromOptions(ClientOptions{BaseURL: srv.URL})
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := client.IssueSSHCertificate(context.Background(), "org", []string{"root"}, []string{"app"}, nil, pub); err == nil {
		t.Fatal("expected error")
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1", attempts.Load())
	}
}

func TestOtherMutationDoesNotRetryServerError(t *testing.T) {
	var attempts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		http.Error(w, "temporary failure", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	client := NewClientFromOptions(ClientOptions{BaseURL: srv.URL})
	req := client.NewRequest(`mutation { otherMutation }`)
	if _, err := client.RunWithContext(context.Background(), req); err == nil {
		t.Fatal("expected error")
	}
	if attempts.Load() != 1 {
		t.Fatalf("attempts = %d, want 1", attempts.Load())
	}
}
