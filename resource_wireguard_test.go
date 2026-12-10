package fly

import (
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

type wireGuardDeleteTripper struct {
	body string
}

func (t *wireGuardDeleteTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	t.body = string(body)

	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"data":{}}`)),
		Header:     make(http.Header),
	}, nil
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()

	previous := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe returned error: %v", err)
	}
	os.Stdout = writer
	defer func() {
		os.Stdout = previous
		_ = reader.Close()
		_ = writer.Close()
	}()

	callErr := fn()
	if err := writer.Close(); err != nil {
		t.Fatalf("closing stdout pipe returned error: %v", err)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("reading stdout returned error: %v", err)
	}

	return string(output), callErr
}

func TestDeleteDelegatedWireGuardTokenDoesNotWriteToStdout(t *testing.T) {
	name := "test-token-name"
	token := "test-delegated-token"

	for _, tc := range []struct {
		name      string
		deleteBy  *string
		token     *string
		wantInput string
	}{
		{name: "by name", deleteBy: &name, wantInput: name},
		{name: "by token", token: &token, wantInput: token},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := &wireGuardDeleteTripper{}
			client := NewClientFromOptions(ClientOptions{
				BaseURL:   "http://example.test",
				Transport: &Transport{UnderlyingTransport: transport},
			})

			output, err := captureStdout(t, func() error {
				return client.DeleteDelegatedWireGuardToken(t.Context(), "test-org", tc.deleteBy, tc.token)
			})
			if err != nil {
				t.Fatalf("DeleteDelegatedWireGuardToken returned error: %v", err)
			}
			if output != "" {
				t.Fatalf("DeleteDelegatedWireGuardToken wrote %q to stdout", output)
			}
			if !strings.Contains(transport.body, tc.wantInput) {
				t.Fatalf("request body %q does not contain %q", transport.body, tc.wantInput)
			}
		})
	}
}
