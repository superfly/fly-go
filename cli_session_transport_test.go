package fly

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type sessionFixture struct {
	base            *http.Transport
	ipv6            net.Listener
	posts, fallback atomic.Int32
}

func newSessionFixture(t *testing.T) *sessionFixture {
	t.Helper()
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	f := &sessionFixture{ipv6: listener}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.posts.Add(1)
		io.Copy(io.Discard, r.Body)
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/cli_sessions" {
			w.WriteHeader(http.StatusCreated)
		}
		fmt.Fprint(w, `{"id":"test"}`)
	}))
	t.Cleanup(server.Close)
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	f.base = http.DefaultTransport.(*http.Transport).Clone()
	f.base.Proxy = nil
	f.base.TLSClientConfig = &tls.Config{RootCAs: roots}
	f.base.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		addr := listener.Addr().String()
		if network == "tcp4" {
			f.fallback.Add(1)
			addr = server.Listener.Addr().String()
		}

		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}

	return f
}

func (f *sessionFixture) client(t *testing.T, ctx context.Context) *http.Client {
	t.Helper()
	tr := newSessionTransport(ctx, f.base)
	t.Cleanup(tr.close)

	return &http.Client{Transport: tr, Timeout: 4 * time.Second}
}

func (f *sessionFixture) eofAfterClientHello(t *testing.T, onHello func()) {
	t.Helper()
	go func() {
		conn, err := f.ipv6.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var header [5]byte
		if _, err = io.ReadFull(conn, header[:]); err != nil {
			return
		}
		if _, err = io.CopyN(io.Discard, conn, int64(header[3])*256+int64(header[4])); err == nil && onHello != nil {
			onHello()
		}
	}()
}

func sessionPost(ctx context.Context, client *http.Client, host string) error {
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+host+"/api/v1/cli_sessions", strings.NewReader("{}"))
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, err = io.Copy(io.Discard, resp.Body)

	return err
}

func TestSessionFallbackReusesIPv4(t *testing.T) {
	f := newSessionFixture(t)
	ctx := t.Context()
	client := f.client(t, ctx)
	f.eofAfterClientHello(t, nil)
	for range 2 {
		if err := sessionPost(ctx, client, "example.com"); err != nil {
			t.Fatal(err)
		}
	}
	if f.posts.Load() != 2 || f.fallback.Load() != 1 {
		t.Fatalf("posts=%d IPv4 dials=%d", f.posts.Load(), f.fallback.Load())
	}
}

func TestCLISessionOptIn(t *testing.T) {
	f := newSessionFixture(t)
	previousClient, previousURL := http.DefaultClient, baseURL
	http.DefaultClient = &http.Client{Transport: f.base, Timeout: time.Second}
	baseURL = "https://example.com"
	t.Cleanup(func() { http.DefaultClient = previousClient; baseURL = previousURL })
	f.eofAfterClientHello(t, func() { f.ipv6.Close() })
	ctx, closeClient := WithCLISessionClient(t.Context())
	defer closeClient()
	created, err := StartCLISessionContext(ctx, "test", nil)
	if err != nil || created.ID != "test" {
		t.Fatalf("create: %+v, %v", created, err)
	}
	polled, err := GetCLISessionState(ctx, created.ID)
	if err != nil || polled.ID != "test" {
		t.Fatalf("poll: %+v, %v", polled, err)
	}
	redeemed, err := RedeemCLISessionToken(ctx, created.ID, "code", "verifier")
	if err != nil || redeemed.ID != "test" {
		t.Fatalf("redeem: %+v, %v", redeemed, err)
	}
	if f.fallback.Load() != 1 {
		t.Fatalf("IPv4 dials=%d, want 1", f.fallback.Load())
	}
}

func TestSessionFallbackVerifiesCertificate(t *testing.T) {
	for _, tc := range []struct {
		name, host string
		trusted    bool
	}{{"hostname", "other.invalid", true}, {"issuer", "example.com", false}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSessionFixture(t)
			if !tc.trusted {
				f.base.TLSClientConfig.RootCAs = x509.NewCertPool()
			}
			f.eofAfterClientHello(t, nil)
			err := sessionPost(t.Context(), f.client(t, t.Context()), tc.host)
			var verify *tls.CertificateVerificationError
			if !errors.As(err, &verify) || !strings.Contains(err.Error(), "IPv6 TLS handshake: EOF") || f.posts.Load() != 0 || f.fallback.Load() != 1 {
				t.Fatalf("err=%v posts=%d IPv4 dials=%d", err, f.posts.Load(), f.fallback.Load())
			}
		})
	}
}

type cancelOnCloseConn struct {
	net.Conn
	cancel context.CancelFunc
}

func (c cancelOnCloseConn) Close() error { c.cancel(); return c.Conn.Close() }

func TestSessionFallbackCanceled(t *testing.T) {
	f := newSessionFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	dial := f.base.DialContext
	f.base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}

		return cancelOnCloseConn{c, cancel}, nil
	}
	f.eofAfterClientHello(t, nil)
	tr := newSessionTransport(ctx, f.base)
	defer tr.close()
	// Cancel when the failed IPv6 connection closes, before the fallback decision.
	_, err := tr.direct.DialTLSContext(t.Context(), "tcp", "example.com:443")
	if !errors.Is(err, io.EOF) || ctx.Err() != context.Canceled || f.fallback.Load() != 0 {
		t.Fatalf("err=%v context=%v IPv4 dials=%d", err, ctx.Err(), f.fallback.Load())
	}
}

func (f *sessionFixture) serveIPv6(t *testing.T, h http.Handler, http2 bool) {
	s := httptest.NewUnstartedServer(h)
	s.Listener.Close()
	s.Listener = f.ipv6
	s.EnableHTTP2 = http2
	s.StartTLS()
	t.Cleanup(s.Close)
}

func TestSessionFallbackHealthyIPv6(t *testing.T) {
	f := newSessionFixture(t)
	var posts atomic.Int32
	f.serveIPv6(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts.Add(1)
		if r.ProtoMajor != 2 {
			t.Errorf("negotiated %s", r.Proto)
		}
		w.WriteHeader(http.StatusCreated)
	}), true)
	err := sessionPost(t.Context(), f.client(t, t.Context()), "example.com")
	if err != nil || f.fallback.Load() != 0 || posts.Load() != 1 {
		t.Fatalf("err=%v IPv4 dials=%d posts=%d", err, f.fallback.Load(), posts.Load())
	}
}

func TestSessionFallbackNeverReplaysPost(t *testing.T) {
	f := newSessionFixture(t)
	var received atomic.Int32
	f.serveIPv6(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received.Add(1)
		c, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		c.Close()
	}), false)
	err := sessionPost(t.Context(), f.client(t, t.Context()), "example.com")
	if !errors.Is(err, io.EOF) || received.Load() != 1 || f.fallback.Load() != 0 {
		t.Fatalf("err=%v received=%d IPv4 dials=%d", err, received.Load(), f.fallback.Load())
	}
}

func TestSessionFallbackHonorsProxy(t *testing.T) {
	f := newSessionFixture(t)
	var hits, calls atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "CONNECT" {
			t.Errorf("method %s", r.Method)
		}
		http.Error(w, "proxy refused", http.StatusBadGateway)
	}))
	defer proxy.Close()
	u, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	f.base.Proxy = func(*http.Request) (*url.URL, error) { calls.Add(1); return u, nil }
	f.base.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != u.Host {
			return nil, fmt.Errorf("unexpected direct dial %s", addr)
		}

		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	err = sessionPost(t.Context(), f.client(t, t.Context()), "example.com")
	if err == nil || calls.Load() != 1 || hits.Load() != 1 {
		t.Fatalf("err=%v proxy lookups=%d CONNECTs=%d", err, calls.Load(), hits.Load())
	}
}

func TestCLISessionWithoutDialContext(t *testing.T) {
	old := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = old })
	t.Run("built-in dialer", func(t *testing.T) {
		server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
		defer server.Close()
		http.DefaultClient = &http.Client{Transport: &http.Transport{TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig}, Timeout: time.Second}
		ctx, closeClient := WithCLISessionClient(t.Context())
		defer closeClient()
		client := CLISessionClient(ctx)
		if client == nil {
			t.Fatal("login did not opt in")
		}
		resp, err := client.Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	})
	t.Run("legacy dialer", func(t *testing.T) {
		f := newSessionFixture(t)
		dial := f.base.DialContext
		f.base.DialContext = nil
		f.base.Dial = func(network, addr string) (net.Conn, error) { return dial(t.Context(), network, addr) } //nolint:staticcheck // Exercise a caller that supplies only the legacy hook.
		http.DefaultClient = &http.Client{Transport: f.base, Timeout: time.Second}
		ctx, closeClient := WithCLISessionClient(t.Context())
		defer closeClient()
		client := CLISessionClient(ctx)
		if client == nil {
			t.Fatal("login did not opt in")
		}
		f.eofAfterClientHello(t, nil)
		if err := sessionPost(ctx, client, "example.com"); err != nil {
			t.Fatal(err)
		}
		if f.fallback.Load() != 1 || f.posts.Load() != 1 {
			t.Fatalf("IPv4 dials=%d posts=%d", f.fallback.Load(), f.posts.Load())
		}
	})
}
