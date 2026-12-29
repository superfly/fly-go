package fly

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetAppLogsEscapesAppNameAndToken(t *testing.T) {
	const wantURI = "/api/v1/apps/a%2Fb%3F%23%25/logs?next_token=next%26token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.RequestURI != wantURI {
			t.Errorf("request = %s %s, want GET %s", r.Method, r.RequestURI, wantURI)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer server.Close()

	originalBaseURL := baseURL
	SetBaseURL(server.URL)
	defer SetBaseURL(originalBaseURL)

	client := NewClientFromOptions(ClientOptions{})
	if _, _, err := client.GetAppLogs(context.Background(), "a/b?#%", "next&token", "", ""); err != nil {
		t.Fatalf("GetAppLogs() error = %v", err)
	}
}
