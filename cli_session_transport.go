package fly

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
)

type (
	sessionClientKey struct{}
	sessionProxyKey  struct{}
)

// WithCLISessionClient shares an HTTP connection pool across a CLI login.
// Call close after the last request, including the authenticated user lookup.
func WithCLISessionClient(ctx context.Context) (context.Context, func()) {
	client := *http.DefaultClient
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	tr, ok := base.(*http.Transport)
	if !ok || tr.DialTLSContext != nil || tr.DialTLS != nil { //nolint:staticcheck // Preserve legacy custom TLS dialers.
		return ctx, func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	transport := newSessionTransport(ctx, tr)
	client.Transport = transport

	return context.WithValue(ctx, sessionClientKey{}, &client), func() {
		cancel()
		transport.close()
	}
}

// CLISessionClient returns the client for this login, or nil outside a login.
func CLISessionClient(ctx context.Context) *http.Client {
	client, _ := ctx.Value(sessionClientKey{}).(*http.Client)
	return client
}

func doSessionRequest(req *http.Request) (*http.Response, error) {
	client := CLISessionClient(req.Context())
	if client == nil {
		client = http.DefaultClient
	}

	return client.Do(req)
}

type sessionTransport struct {
	direct, proxied *http.Transport
	proxy           func(*http.Request) (*url.URL, error)
}

func newSessionTransport(ctx context.Context, base *http.Transport) *sessionTransport {
	direct := base.Clone()
	direct.Proxy = nil
	direct.DialTLSContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		// net/http detaches pooled dials from individual requests. End them when the login ends.
		dialCtx, cancel := context.WithCancel(dialCtx)
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		defer cancel()
		conn, v6, err := sessionHandshake(dialCtx, direct, network, addr, host)
		if v6 && errors.Is(err, io.EOF) && net.ParseIP(host) == nil && ctx.Err() == nil && dialCtx.Err() == nil {
			conn, _, fallbackErr := sessionHandshake(dialCtx, direct, "tcp4", addr, host)
			if fallbackErr != nil {
				return nil, fmt.Errorf("IPv6 TLS handshake: %v; IPv4 fallback: %w", err, fallbackErr)
			}

			return conn, nil
		}

		return conn, err
	}
	proxied := base.Clone()
	proxied.Proxy = func(req *http.Request) (*url.URL, error) {
		proxy, _ := req.Context().Value(sessionProxyKey{}).(*url.URL)
		return proxy, nil
	}

	return &sessionTransport{direct: direct, proxied: proxied, proxy: base.Proxy}
}

func (s *sessionTransport) close() {
	s.direct.CloseIdleConnections()
	s.proxied.CloseIdleConnections()
}

func (s *sessionTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if s.proxy != nil {
		proxy, err := s.proxy(req)
		if err != nil {
			if req.Body != nil {
				req.Body.Close()
			}

			return nil, err
		}
		if proxy != nil {
			return s.proxied.RoundTrip(req.WithContext(context.WithValue(req.Context(), sessionProxyKey{}, proxy)))
		}
	}

	return s.direct.RoundTrip(req)
}

func sessionHandshake(dialCtx context.Context, direct *http.Transport, network, addr, host string) (net.Conn, bool, error) {
	var raw net.Conn
	var err error
	switch {
	case direct.DialContext != nil:
		raw, err = direct.DialContext(dialCtx, network, addr)
	case direct.Dial != nil: //nolint:staticcheck // Match net/http when only the legacy hook is set.
		raw, err = direct.Dial(network, addr) //nolint:staticcheck // Preserve the caller's dialer.
	default:
		raw, err = (&net.Dialer{}).DialContext(dialCtx, network, addr)
	}
	if raw == nil && err == nil {
		err = errors.New("CLI session dialer returned a nil connection")
	}
	if err != nil {
		return nil, false, err
	}
	peer, ok := raw.RemoteAddr().(*net.TCPAddr)
	cfg := direct.TLSClientConfig.Clone()
	if cfg == nil {
		cfg = &tls.Config{}
	}
	if cfg.ServerName == "" {
		cfg.ServerName = host
	}
	conn := tls.Client(raw, cfg)
	hs := dialCtx
	if direct.TLSHandshakeTimeout > 0 {
		var done context.CancelFunc
		hs, done = context.WithTimeout(hs, direct.TLSHandshakeTimeout)
		defer done()
	}
	if err := conn.HandshakeContext(hs); err != nil {
		raw.Close()
		return nil, ok && peer.IP.To4() == nil, err
	}

	return conn, false, nil
}
