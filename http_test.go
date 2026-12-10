package fly

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type captureLogger struct {
	buf bytes.Buffer
}

func (l *captureLogger) Debug(v ...any) {
	fmt.Fprintln(&l.buf, v...)
}

func (l *captureLogger) Debugf(format string, v ...any) {
	fmt.Fprintf(&l.buf, format, v...)
}

func TestLoggingTransportDoesNotLogBodies(t *testing.T) {
	for _, tc := range []struct {
		name           string
		contentType    string
		requestBody    string
		requestSecret  string
		responseBody   string
		responseSecret string
	}{
		{
			name:           "JSON with unrecognized credential fields",
			contentType:    "application/json",
			requestBody:    `{"private_key":"request-private-key"}`,
			requestSecret:  "request-private-key",
			responseBody:   `{"connectionString":"response-connection-string"}`,
			responseSecret: "response-connection-string",
		},
		{
			name:           "malformed JSON",
			contentType:    "application/json",
			requestBody:    `{"token":"malformed-request-secret"`,
			requestSecret:  "malformed-request-secret",
			responseBody:   `{"token":"malformed-response-secret"`,
			responseSecret: "malformed-response-secret",
		},
		{
			name:           "non-JSON",
			contentType:    "text/plain",
			requestBody:    "plain-request-secret",
			requestSecret:  "plain-request-secret",
			responseBody:   "plain-response-secret",
			responseSecret: "plain-response-secret",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var received []byte
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				received, _ = io.ReadAll(r.Body)
				w.Header().Set("Content-Type", tc.contentType)
				fmt.Fprint(w, tc.responseBody)
			}))
			defer srv.Close()

			logger := &captureLogger{}
			client, err := NewHTTPClient(logger, http.DefaultTransport)
			if err != nil {
				t.Fatal(err)
			}

			resp, err := client.Post(srv.URL+"/body", tc.contentType, strings.NewReader(tc.requestBody))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()

			got, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if string(received) != tc.requestBody {
				t.Errorf("server received body %q, want %q", received, tc.requestBody)
			}
			if string(got) != tc.responseBody {
				t.Errorf("client received body %q, want %q", got, tc.responseBody)
			}

			logged := logger.buf.String()
			for _, secret := range []string{tc.requestSecret, tc.responseSecret} {
				if strings.Contains(logged, secret) {
					t.Errorf("secret %q written to debug log:\n%s", secret, logged)
				}
			}
			for _, metadata := range []string{"--> POST " + srv.URL + "/body", "<-- 200 " + srv.URL + "/body"} {
				if !strings.Contains(logged, metadata) {
					t.Errorf("expected metadata %q in debug log:\n%s", metadata, logged)
				}
			}
		})
	}
}
