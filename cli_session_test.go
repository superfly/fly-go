package fly

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCLISessionRequestsEscapeID(t *testing.T) {
	ctx := context.Background()
	const sessionID = "a/b?#%"
	tests := []struct {
		name   string
		method string
		uri    string
		run    func() error
	}{
		{
			name:   "get state",
			method: http.MethodGet,
			uri:    "/api/v1/cli_sessions/a%2Fb%3F%23%25",
			run: func() error {
				_, err := GetCLISessionState(ctx, sessionID)
				return err
			},
		},
		{
			name:   "redeem token",
			method: http.MethodPost,
			uri:    "/api/v1/cli_sessions/a%2Fb%3F%23%25/redeem",
			run: func() error {
				_, err := RedeemCLISessionToken(ctx, sessionID, "code", "verifier")
				return err
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != test.method || r.RequestURI != test.uri {
					t.Errorf("request = %s %s, want %s %s", r.Method, r.RequestURI, test.method, test.uri)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("{}"))
			}))
			defer server.Close()

			originalBaseURL := baseURL
			SetBaseURL(server.URL)
			defer SetBaseURL(originalBaseURL)

			if err := test.run(); err != nil {
				t.Fatalf("request error = %v", err)
			}
		})
	}
}
