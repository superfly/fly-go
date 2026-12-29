package flaps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

type managedPostgresRoundTripper struct {
	req        *http.Request
	statusCode int
	body       string
}

func (t *managedPostgresRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	t.req = req.Clone(req.Context())
	return &http.Response{
		StatusCode: t.statusCode,
		Body:       io.NopCloser(strings.NewReader(t.body)),
		Header:     make(http.Header),
		Request:    req,
	}, nil
}

func TestListManagedPostgresClusters(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body: `{"data":[{"id":"mpg-123","name":"example","status":"ready","region":"iad","plan":"basic",` +
			`"created_at":"2026-08-24T00:00:00Z","attached_apps":[{"name":"example-app"}]}]}`,
	}
	client := newTestFlapsClient(t, transport)

	clusters, err := client.ListManagedPostgresClusters(context.Background(), ListManagedPostgresClustersRequest{
		OrgSlug:        "example-org",
		IncludeDeleted: true,
	})
	if err != nil {
		t.Fatalf("ListManagedPostgresClusters() error = %v", err)
	}
	if transport.req.Method != http.MethodGet {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodGet)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.Query().Get("org_slug"), "example-org"; got != want {
		t.Fatalf("org_slug = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.Query().Get("include_deleted"), "true"; got != want {
		t.Fatalf("include_deleted = %q, want %q", got, want)
	}
	if len(clusters) != 1 {
		t.Fatalf("cluster count = %d, want 1", len(clusters))
	}
	if got, want := clusters[0].ID, "mpg-123"; got != want {
		t.Fatalf("cluster ID = %q, want %q", got, want)
	}
	if got, want := clusters[0].AttachedApps[0].Name, "example-app"; got != want {
		t.Fatalf("attached app = %q, want %q", got, want)
	}
}

func TestListManagedPostgresClustersOmitsIncludeDeletedByDefault(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{"data":[]}`}
	client := newTestFlapsClient(t, transport)

	_, err := client.ListManagedPostgresClusters(context.Background(), ListManagedPostgresClustersRequest{OrgSlug: "example-org"})
	if err != nil {
		t.Fatalf("ListManagedPostgresClusters() error = %v", err)
	}
	if transport.req.URL.Query().Has("include_deleted") {
		t.Fatalf("include_deleted unexpectedly present in query: %q", transport.req.URL.RawQuery)
	}
}

func TestListManagedPostgresClustersClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"not found"}`}
	client := newTestFlapsClient(t, transport)

	_, err := client.ListManagedPostgresClusters(context.Background(), ListManagedPostgresClustersRequest{OrgSlug: "example-org"})
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("ListManagedPostgresClusters() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestDeleteManagedPostgresCluster(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusAccepted}
	client := newTestFlapsClient(t, transport)

	if err := client.DeleteManagedPostgresCluster(context.Background(), "mpg-123"); err != nil {
		t.Fatalf("DeleteManagedPostgresCluster() error = %v", err)
	}
	if transport.req.Method != http.MethodDelete {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodDelete)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-123"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
}

func TestDeleteManagedPostgresClusterClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"not found"}`}
	client := newTestFlapsClient(t, transport)

	err := client.DeleteManagedPostgresCluster(context.Background(), "mpg-123")
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("DeleteManagedPostgresCluster() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestDeleteManagedPostgresClusterClassifiesGone(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusGone, body: `{"error":"gone"}`}
	client := newTestFlapsClient(t, transport)

	err := client.DeleteManagedPostgresCluster(context.Background(), "mpg-123")
	if !errors.Is(err, ErrFlapsGone) {
		t.Fatalf("DeleteManagedPostgresCluster() error = %v, want ErrFlapsGone", err)
	}
}

func TestListManagedPostgresUsers(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body:       `{"data":[{"username":"app_user","role":"writer"},{"username":"analyst","role":"schema_admin"}]}`,
	}
	client := newTestFlapsClient(t, transport)

	users, err := client.ListManagedPostgresUsers(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("ListManagedPostgresUsers() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodGet; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/users"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresUserList; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	if len(users) != 2 {
		t.Fatalf("user count = %d, want 2", len(users))
	}
	if got, want := users[0].Username, "app_user"; got != want {
		t.Fatalf("users[0].Username = %q, want %q", got, want)
	}
	if got, want := users[0].Role, ManagedPostgresUserRoleWriter; got != want {
		t.Fatalf("users[0].Role = %q, want %q", got, want)
	}
	if got, want := users[1].Username, "analyst"; got != want {
		t.Fatalf("users[1].Username = %q, want %q", got, want)
	}
	if got, want := users[1].Role, ManagedPostgresUserRoleSchemaAdmin; got != want {
		t.Fatalf("users[1].Role = %q, want %q", got, want)
	}
}

func TestCreateManagedPostgresUser(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body:       `{"data":{"username":"reporter","role":"reader"}}`,
	}
	client := newTestFlapsClient(t, transport)

	user, err := client.CreateManagedPostgresUser(context.Background(), "mpg-123", CreateManagedPostgresUserRequest{
		Username: "reporter",
		Role:     "reader",
	})
	if err != nil {
		t.Fatalf("CreateManagedPostgresUser() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodPost; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/users"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresUserCreate; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent CreateManagedPostgresUserRequest
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent.Username, "reporter"; got != want {
		t.Fatalf("sent username = %q, want %q", got, want)
	}
	if got, want := sent.Role, "reader"; got != want {
		t.Fatalf("sent role = %q, want %q", got, want)
	}
	if sent.Databases != nil {
		t.Fatalf("sent databases = %#v, want nil", sent.Databases)
	}
	if got, want := user.Username, "reporter"; got != want {
		t.Fatalf("user.Username = %q, want %q", got, want)
	}
	if got, want := user.Role, ManagedPostgresUserRoleReader; got != want {
		t.Fatalf("user.Role = %q, want %q", got, want)
	}
}

func TestUpdateManagedPostgresUserRole(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
	client := newTestFlapsClient(t, transport)

	err := client.UpdateManagedPostgresUserRole(context.Background(), "mpg-123", "reporter", UpdateManagedPostgresUserRoleRequest{Role: "writer"})
	if err != nil {
		t.Fatalf("UpdateManagedPostgresUserRole() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodPatch; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/users/reporter"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresUserUpdate; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent UpdateManagedPostgresUserRoleRequest
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent.Role, "writer"; got != want {
		t.Fatalf("sent role = %q, want %q", got, want)
	}
}

func TestDeleteManagedPostgresUser(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
	client := newTestFlapsClient(t, transport)

	if err := client.DeleteManagedPostgresUser(context.Background(), "mpg-123", "reporter"); err != nil {
		t.Fatalf("DeleteManagedPostgresUser() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodDelete; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/users/reporter"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresUserDelete; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	if transport.req.Body != nil {
		t.Fatalf("request body is non-nil")
	}
}

func TestRotateManagedPostgresUserPassword(t *testing.T) {
	tests := []struct {
		name          string
		killSessions  bool
		wantKeyInJSON bool
	}{
		{
			name:          "kill_sessions_true",
			killSessions:  true,
			wantKeyInJSON: true,
		},
		{
			name:          "kill_sessions_false_omitted",
			killSessions:  false,
			wantKeyInJSON: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{
				statusCode: http.StatusOK,
				body:       `{"data":{"username":"app_user","password":"newpassword123"}}`,
			}
			client := newTestFlapsClient(t, transport)

			creds, err := client.RotateManagedPostgresUserPassword(context.Background(), "mpg-123", "app_user", RotateManagedPostgresUserPasswordRequest{KillSessions: tt.killSessions})
			if err != nil {
				t.Fatalf("RotateManagedPostgresUserPassword() error = %v", err)
			}
			if got, want := transport.req.Method, http.MethodPost; got != want {
				t.Fatalf("request method = %q, want %q", got, want)
			}
			if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/users/app_user/rotate_password"; got != want {
				t.Fatalf("request URI = %q, want %q", got, want)
			}
			if got, want := actionFromContext(transport.req.Context()), managedPostgresUserRotatePassword; got != want {
				t.Fatalf("request action = %q, want %q", got, want)
			}
			body, err := io.ReadAll(transport.req.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			var sent map[string]any
			if err := json.Unmarshal(body, &sent); err != nil {
				t.Fatalf("decode request body %q: %v", string(body), err)
			}
			if tt.wantKeyInJSON {
				if got, ok := sent["kill_sessions"]; !ok {
					t.Fatalf("kill_sessions key unexpectedly absent in request body: %s", body)
				} else if got != true {
					t.Fatalf("kill_sessions = %v, want true", got)
				}
			} else {
				if _, ok := sent["kill_sessions"]; ok {
					t.Fatalf("kill_sessions key unexpectedly present in request body: %s", body)
				}
			}
			if got, want := creds.Username, "app_user"; got != want {
				t.Fatalf("creds.Username = %q, want %q", got, want)
			}
			if got, want := creds.Password, "newpassword123"; got != want {
				t.Fatalf("creds.Password = %q, want %q", got, want)
			}
		})
	}
}

func TestManagedPostgresUsersPreserveEscapedPaths(t *testing.T) {
	operations := []struct {
		name       string
		statusCode int
		body       string
		run        func(*Client, string, string) error
	}{
		{name: "list", statusCode: http.StatusOK, body: `{"data":[]}`, run: func(client *Client, id, _ string) error {
			_, err := client.ListManagedPostgresUsers(context.Background(), id)
			return err
		}},
		{name: "create", statusCode: http.StatusCreated, body: `{"data":{"username":"new_user","role":"reader"}}`, run: func(client *Client, id, _ string) error {
			_, err := client.CreateManagedPostgresUser(context.Background(), id, CreateManagedPostgresUserRequest{Username: "new_user", Role: "reader"})
			return err
		}},
		{name: "update", statusCode: http.StatusNoContent, run: func(client *Client, id, username string) error {
			return client.UpdateManagedPostgresUserRole(context.Background(), id, username, UpdateManagedPostgresUserRoleRequest{Role: "reader"})
		}},
		{name: "rotate", statusCode: http.StatusOK, body: `{"data":{"username":"new_user","password":"newpwd123"}}`, run: func(client *Client, id, username string) error {
			_, err := client.RotateManagedPostgresUserPassword(context.Background(), id, username, RotateManagedPostgresUserPasswordRequest{})
			return err
		}},
		{name: "delete", statusCode: http.StatusNoContent, run: func(client *Client, id, username string) error {
			return client.DeleteManagedPostgresUser(context.Background(), id, username)
		}},
		{name: "set_databases", statusCode: http.StatusNoContent, run: func(client *Client, id, username string) error {
			return client.SetManagedPostgresUserDatabases(context.Background(), id, username, SetManagedPostgresUserDatabasesRequest{})
		}},
		{name: "roles", statusCode: http.StatusOK, body: `{"data":[]}`, run: func(client *Client, id, _ string) error {
			_, err := client.ListManagedPostgresRoles(context.Background(), id)
			return err
		}},
		// The username doubles as the role name, which goes in the query.
		{name: "role_members", statusCode: http.StatusOK, body: `{"data":[]}`, run: func(client *Client, id, role string) error {
			_, err := client.ListManagedPostgresRoleMembers(context.Background(), id, role)
			return err
		}},
	}
	paths := []struct {
		name        string
		clusterID   string
		username    string
		expectedURI func(string) string
	}{
		// A user name with a slash is refused, so only the calls that keep the
		// name out of the path have a URI.
		{name: "slash", clusterID: "a/b", username: "user/name", expectedURI: func(operation string) string {
			switch operation {
			case "list", "create":
				return "/v1/postgres/a%2Fb/users"
			case "roles":
				return "/v1/postgres/a%2Fb/roles?limit=1000"
			case "role_members":
				return "/v1/postgres/a%2Fb/roles/members?limit=1000&role=user%2Fname"
			default:
				return ""
			}
		}},
		{name: "slash_and_dot_segment", clusterID: "a/../b", username: "name", expectedURI: managedPostgresUserURIs("a%2F..%2Fb", "name", "name")},
		{name: "percent", clusterID: "a%b", username: "user%name", expectedURI: managedPostgresUserURIs("a%25b", "user%25name", "user%25name")},
		{name: "space", clusterID: "a b", username: "user name", expectedURI: managedPostgresUserURIs("a%20b", "user%20name", "user+name")},
		{name: "non_ascii", clusterID: "é", username: "é", expectedURI: managedPostgresUserURIs("%C3%A9", "%C3%A9", "%C3%A9")},
		{name: "plus", clusterID: "a+b", username: "a+b", expectedURI: managedPostgresUserURIs("a+b", "a+b", "a%2Bb")},
	}

	for _, operation := range operations {
		for _, path := range paths {
			t.Run(operation.name+"/"+path.name, func(t *testing.T) {
				transport := &managedPostgresRoundTripper{statusCode: operation.statusCode, body: operation.body}
				want := path.expectedURI(operation.name)
				err := operation.run(newTestFlapsClient(t, transport), path.clusterID, path.username)
				if want == "" {
					if err == nil || transport.req != nil {
						t.Fatalf("request error = %v, request = %v, want a refusal and no request", err, transport.req)
					}

					return
				}
				if err != nil {
					t.Fatalf("request error = %v", err)
				}
				if got := transport.req.URL.RequestURI(); got != want {
					t.Fatalf("request URI = %q, want %q", got, want)
				}
			})
		}
	}
}

// managedPostgresUserURIs returns the request URI each operation in
// TestManagedPostgresUsersPreserveEscapedPaths sends, given the escaped
// cluster ID and username path segments and the encoded role query value.
func managedPostgresUserURIs(id, username, roleQuery string) func(string) string {
	return func(operation string) string {
		switch operation {
		case "list", "create":
			return "/v1/postgres/" + id + "/users"
		case "rotate":
			return "/v1/postgres/" + id + "/users/" + username + "/rotate_password"
		case "set_databases":
			return "/v1/postgres/" + id + "/users/" + username + "/databases"
		case "roles":
			return "/v1/postgres/" + id + "/roles?limit=1000"
		case "role_members":
			return "/v1/postgres/" + id + "/roles/members?limit=1000&role=" + roleQuery
		default:
			return "/v1/postgres/" + id + "/users/" + username
		}
	}
}

func TestManagedPostgresUsersClassifyNotFound(t *testing.T) {
	operations := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "list", run: func(client *Client) error {
			_, err := client.ListManagedPostgresUsers(context.Background(), "missing")
			return err
		}},
		{name: "create", run: func(client *Client) error {
			_, err := client.CreateManagedPostgresUser(context.Background(), "missing", CreateManagedPostgresUserRequest{Username: "reporter", Role: "reader"})
			return err
		}},
		{name: "update", run: func(client *Client) error {
			return client.UpdateManagedPostgresUserRole(context.Background(), "mpg-123", "missing", UpdateManagedPostgresUserRoleRequest{Role: "reader"})
		}},
		{name: "rotate", run: func(client *Client) error {
			_, err := client.RotateManagedPostgresUserPassword(context.Background(), "mpg-123", "missing", RotateManagedPostgresUserPasswordRequest{})
			return err
		}},
		{name: "delete", run: func(client *Client) error {
			return client.DeleteManagedPostgresUser(context.Background(), "mpg-123", "missing")
		}},
		{name: "set_databases", run: func(client *Client) error {
			return client.SetManagedPostgresUserDatabases(context.Background(), "mpg-123", "missing", SetManagedPostgresUserDatabasesRequest{})
		}},
		{name: "roles", run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoles(context.Background(), "missing")
			return err
		}},
		{name: "role_members", run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoleMembers(context.Background(), "mpg-123", "missing")
			return err
		}},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"not found"}`}
			err := operation.run(newTestFlapsClient(t, transport))
			if !errors.Is(err, ErrFlapsNotFound) {
				t.Fatalf("request error = %v, want ErrFlapsNotFound", err)
			}
			var flapsErr *FlapsError
			if !errors.As(err, &flapsErr) {
				t.Fatalf("request error = %v, want wrapped FlapsError", err)
			}
		})
	}
}

func TestManagedPostgresUsersPreserveNonNotFoundErrors(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		run        func(*Client) error
	}{
		{name: "create_bad_request", statusCode: http.StatusBadRequest, run: func(client *Client) error {
			_, err := client.CreateManagedPostgresUser(context.Background(), "mpg-123", CreateManagedPostgresUserRequest{Username: "reporter", Role: "invalid"})
			return err
		}},
		{name: "create_conflict", statusCode: http.StatusConflict, run: func(client *Client) error {
			_, err := client.CreateManagedPostgresUser(context.Background(), "mpg-123", CreateManagedPostgresUserRequest{Username: "reporter", Role: "reader"})
			return err
		}},
		{name: "update_unprocessable", statusCode: http.StatusUnprocessableEntity, run: func(client *Client) error {
			return client.UpdateManagedPostgresUserRole(context.Background(), "mpg-123", "reporter", UpdateManagedPostgresUserRoleRequest{Role: "invalid"})
		}},
		{name: "rotate_conflict", statusCode: http.StatusConflict, run: func(client *Client) error {
			_, err := client.RotateManagedPostgresUserPassword(context.Background(), "mpg-123", "reporter", RotateManagedPostgresUserPasswordRequest{})
			return err
		}},
		// Deleting a reserved user (postgres, flypgadmin, …) is rejected with
		// 400 by the API. It must surface as a FlapsError carrying that status,
		// not be silently swallowed or misclassified as 404.
		{name: "delete_bad_request", statusCode: http.StatusBadRequest, run: func(client *Client) error {
			return client.DeleteManagedPostgresUser(context.Background(), "mpg-123", "postgres")
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: test.statusCode, body: `{"error":"request rejected"}`}
			err := test.run(newTestFlapsClient(t, transport))
			if errors.Is(err, ErrFlapsNotFound) {
				t.Fatalf("request error = %v, unexpectedly classified as not found", err)
			}
			var flapsErr *FlapsError
			if !errors.As(err, &flapsErr) {
				t.Fatalf("request error = %v, want FlapsError", err)
			}
			if got, want := flapsErr.ResponseStatusCode, test.statusCode; got != want {
				t.Fatalf("response status = %d, want %d", got, want)
			}
		})
	}
}

func TestListManagedPostgresDatabases(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body:       `{"data":[{"name":"app"},{"name":"reports"}]}`,
	}
	client := newTestFlapsClient(t, transport)

	databases, err := client.ListManagedPostgresDatabases(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("ListManagedPostgresDatabases() error = %v", err)
	}
	if transport.req.Method != http.MethodGet {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodGet)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-123/databases"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
	if len(databases) != 2 {
		t.Fatalf("database count = %d, want 2", len(databases))
	}
	if got, want := databases[0].Name, "app"; got != want {
		t.Fatalf("databases[0].Name = %q, want %q", got, want)
	}
	if got, want := databases[1].Name, "reports"; got != want {
		t.Fatalf("databases[1].Name = %q, want %q", got, want)
	}
}

func TestListManagedPostgresDatabasesEscapesQuestionMarkInClusterID(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{"data":[]}`}
	client := newTestFlapsClient(t, transport)

	if _, err := client.ListManagedPostgresDatabases(context.Background(), "my?cluster"); err != nil {
		t.Fatalf("ListManagedPostgresDatabases() error = %v", err)
	}
	if got, want := transport.req.URL.EscapedPath(), "/v1/postgres/my%3Fcluster/databases"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
}

func TestListManagedPostgresDatabasesClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"Cluster not found"}`}
	client := newTestFlapsClient(t, transport)

	_, err := client.ListManagedPostgresDatabases(context.Background(), "mpg-123")
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("ListManagedPostgresDatabases() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestCreateManagedPostgresDatabase(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body:       `{"data":{"name":"reports"}}`,
	}
	client := newTestFlapsClient(t, transport)

	database, err := client.CreateManagedPostgresDatabase(context.Background(), "mpg-123", CreateManagedPostgresDatabaseRequest{Name: "reports"})
	if err != nil {
		t.Fatalf("CreateManagedPostgresDatabase() error = %v", err)
	}
	if transport.req.Method != http.MethodPost {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodPost)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-123/databases"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}

	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent.Name, "reports"; got != want {
		t.Fatalf("sent name = %q, want %q", got, want)
	}

	if got, want := database.Name, "reports"; got != want {
		t.Fatalf("database.Name = %q, want %q", got, want)
	}
}

func TestCreateManagedPostgresDatabaseEscapesQuestionMarkInClusterID(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusCreated, body: `{"data":{"name":"reports"}}`}
	client := newTestFlapsClient(t, transport)

	if _, err := client.CreateManagedPostgresDatabase(context.Background(), "my?cluster", CreateManagedPostgresDatabaseRequest{Name: "reports"}); err != nil {
		t.Fatalf("CreateManagedPostgresDatabase() error = %v", err)
	}
	if got, want := transport.req.URL.EscapedPath(), "/v1/postgres/my%3Fcluster/databases"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
}

func TestCreateManagedPostgresDatabaseClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"Cluster not found"}`}
	client := newTestFlapsClient(t, transport)

	_, err := client.CreateManagedPostgresDatabase(context.Background(), "mpg-123", CreateManagedPostgresDatabaseRequest{Name: "reports"})
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("CreateManagedPostgresDatabase() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestListManagedPostgresBackups(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body: `{"data":[{"id":"backup-1","status":"completed","type":"full","size_bytes":1234,` +
			`"started_at":"2026-08-26T12:00:00Z","finished_at":"2026-08-26T12:05:00Z"}]}`,
	}
	client := newTestFlapsClient(t, transport)

	backups, err := client.ListManagedPostgresBackups(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("ListManagedPostgresBackups() error = %v", err)
	}
	if transport.req.Method != http.MethodGet {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodGet)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-123/backups"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
	if len(backups) != 1 {
		t.Fatalf("backup count = %d, want 1", len(backups))
	}
	backup := backups[0]
	if got, want := backup.ID, "backup-1"; got != want {
		t.Fatalf("backup ID = %q, want %q", got, want)
	}
	if got, want := backup.SizeBytes, int64(1234); got != want {
		t.Fatalf("backup size = %d, want %d", got, want)
	}
	if got, want := backup.StartedAt, "2026-08-26T12:00:00Z"; got != want {
		t.Fatalf("backup start = %q, want %q", got, want)
	}
}

func TestURLFromBaseURLPreservesRawPathAndQuery(t *testing.T) {
	client := newTestFlapsClient(t, &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{}`})

	got, err := client.urlFromBaseUrl("/v1/postgres/a%2Fb/backups?include_deleted=true")
	if err != nil {
		t.Fatalf("urlFromBaseUrl() error = %v", err)
	}
	if want := "/v1/postgres/a%2Fb/backups?include_deleted=true"; got.RequestURI() != want {
		t.Fatalf("request URI = %q, want %q", got.RequestURI(), want)
	}
}

func TestListManagedPostgresBackupsClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"Cluster not found"}`}
	client := newTestFlapsClient(t, transport)

	_, err := client.ListManagedPostgresBackups(context.Background(), "mpg-123")
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("ListManagedPostgresBackups() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestCreateManagedPostgresBackup(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusAccepted}
	client := newTestFlapsClient(t, transport)

	if err := client.CreateManagedPostgresBackup(context.Background(), "mpg-123", CreateManagedPostgresBackupRequest{Type: "incr"}); err != nil {
		t.Fatalf("CreateManagedPostgresBackup() error = %v", err)
	}
	if transport.req.Method != http.MethodPost {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodPost)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-123/backups"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent CreateManagedPostgresBackupRequest
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent.Type, "incr"; got != want {
		t.Fatalf("sent type = %q, want %q", got, want)
	}
}

func TestManagedPostgresBackupsPreserveEscapedPath(t *testing.T) {
	operations := []struct {
		name       string
		statusCode int
		body       string
		run        func(*Client, string) error
	}{
		{name: "list", statusCode: http.StatusOK, body: `{"data":[]}`, run: func(client *Client, id string) error {
			_, err := client.ListManagedPostgresBackups(context.Background(), id)
			return err
		}},
		{name: "create", statusCode: http.StatusAccepted, run: func(client *Client, id string) error {
			return client.CreateManagedPostgresBackup(context.Background(), id, CreateManagedPostgresBackupRequest{Type: "full"})
		}},
	}
	paths := []struct {
		name        string
		clusterID   string
		expectedURI string
	}{
		{name: "slash", clusterID: "a/b", expectedURI: "/v1/postgres/a%2Fb/backups"},
		{name: "slash_and_dot_segment", clusterID: "a/../b", expectedURI: "/v1/postgres/a%2F..%2Fb/backups"},
	}

	for _, operation := range operations {
		for _, path := range paths {
			t.Run(operation.name+"/"+path.name, func(t *testing.T) {
				transport := &managedPostgresRoundTripper{statusCode: operation.statusCode, body: operation.body}
				if err := operation.run(newTestFlapsClient(t, transport), path.clusterID); err != nil {
					t.Fatalf("request error = %v", err)
				}
				if got := transport.req.URL.RequestURI(); got != path.expectedURI {
					t.Fatalf("request URI = %q, want %q", got, path.expectedURI)
				}
			})
		}
	}
}

func TestCreateManagedPostgresBackupClassifiesConflict(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusConflict, body: `{"error":"backup already in progress"}`}
	client := newTestFlapsClient(t, transport)

	err := client.CreateManagedPostgresBackup(context.Background(), "mpg-123", CreateManagedPostgresBackupRequest{Type: "full"})
	var flapsErr *FlapsError
	if !errors.As(err, &flapsErr) {
		t.Fatalf("CreateManagedPostgresBackup() error = %v, want FlapsError", err)
	}
	if got, want := flapsErr.ResponseStatusCode, http.StatusConflict; got != want {
		t.Fatalf("response status = %d, want %d", got, want)
	}
	if got, want := flapsErr.Error(), "backup already in progress"; got != want {
		t.Fatalf("error message = %q, want %q", got, want)
	}
}

func TestCreateManagedPostgresBackupClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"Cluster not found"}`}
	client := newTestFlapsClient(t, transport)

	err := client.CreateManagedPostgresBackup(context.Background(), "mpg-123", CreateManagedPostgresBackupRequest{Type: "full"})
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("CreateManagedPostgresBackup() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestRestoreManagedPostgresClusterFromBackup(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body: `{"data":{"id":"mpg-restored","name":"restored-db","status":"creating",` +
			`"region":"iad","plan":"basic","disk_size_gb":25,"pg_major_version":"17"}}`,
	}
	client := newTestFlapsClient(t, transport)

	cluster, err := client.RestoreManagedPostgresCluster(context.Background(), "mpg-source", RestoreManagedPostgresClusterRequest{
		BackupID: "20260601-120000F",
		Name:     "restored-db",
		Region:   "iad",
	})
	if err != nil {
		t.Fatalf("RestoreManagedPostgresCluster() error = %v", err)
	}
	if transport.req.Method != http.MethodPost {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodPost)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-source/restore"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}

	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent["backup_id"], "20260601-120000F"; got != want {
		t.Fatalf("sent backup_id = %v, want %q", got, want)
	}
	if got, want := sent["name"], "restored-db"; got != want {
		t.Fatalf("sent name = %v, want %q", got, want)
	}
	if got, want := sent["region"], "iad"; got != want {
		t.Fatalf("sent region = %v, want %q", got, want)
	}
	if _, ok := sent["pitr_time"]; ok {
		t.Fatalf("pitr_time unexpectedly present in request: %s", body)
	}
	if got, want := cluster.ID, "mpg-restored"; got != want {
		t.Fatalf("cluster ID = %q, want %q", got, want)
	}
	if got, want := cluster.Status, "creating"; got != want {
		t.Fatalf("cluster status = %q, want %q", got, want)
	}
}

func TestRestoreManagedPostgresClusterToPointInTime(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body:       `{"data":{"id":"mpg-restored","status":"creating"}}`,
	}
	client := newTestFlapsClient(t, transport)

	_, err := client.RestoreManagedPostgresCluster(context.Background(), "mpg-source", RestoreManagedPostgresClusterRequest{
		PITRTime: "2026-06-01T12:02:30Z",
	})
	if err != nil {
		t.Fatalf("RestoreManagedPostgresCluster() error = %v", err)
	}
	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent["pitr_time"], "2026-06-01T12:02:30Z"; got != want {
		t.Fatalf("sent pitr_time = %v, want %q", got, want)
	}
	if _, ok := sent["backup_id"]; ok {
		t.Fatalf("backup_id unexpectedly present in request: %s", body)
	}
	if _, ok := sent["region"]; ok {
		t.Fatalf("region unexpectedly present in request: %s", body)
	}
	if _, ok := sent["name"]; ok {
		t.Fatalf("name unexpectedly present in request: %s", body)
	}
}

func TestRestoreManagedPostgresClusterPreservesEscapedPath(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body:       `{"data":{"id":"mpg-restored"}}`,
	}
	client := newTestFlapsClient(t, transport)

	_, err := client.RestoreManagedPostgresCluster(context.Background(), "a/../b", RestoreManagedPostgresClusterRequest{
		BackupID: "backup-1",
	})
	if err != nil {
		t.Fatalf("RestoreManagedPostgresCluster() error = %v", err)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/a%2F..%2Fb/restore"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
}

func TestRestoreManagedPostgresClusterClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusNotFound,
		body:       `{"error":"Backup missing not found"}`,
	}
	client := newTestFlapsClient(t, transport)

	_, err := client.RestoreManagedPostgresCluster(context.Background(), "mpg-source", RestoreManagedPostgresClusterRequest{
		BackupID: "missing",
	})
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("RestoreManagedPostgresCluster() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestRestoreManagedPostgresClusterPreservesValidationError(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusUnprocessableEntity,
		body:       `{"error":"backup_id and pitr_time are mutually exclusive"}`,
	}
	client := newTestFlapsClient(t, transport)

	_, err := client.RestoreManagedPostgresCluster(context.Background(), "mpg-source", RestoreManagedPostgresClusterRequest{
		BackupID: "backup-1",
		PITRTime: "2026-06-01T12:02:30Z",
	})
	var flapsErr *FlapsError
	if !errors.As(err, &flapsErr) {
		t.Fatalf("RestoreManagedPostgresCluster() error = %v, want FlapsError", err)
	}
	if got, want := flapsErr.ResponseStatusCode, http.StatusUnprocessableEntity; got != want {
		t.Fatalf("response status = %d, want %d", got, want)
	}
	if got, want := flapsErr.Error(), "backup_id and pitr_time are mutually exclusive"; got != want {
		t.Fatalf("error message = %q, want %q", got, want)
	}
}

func TestForkManagedPostgresCluster(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body: `{"data":{"id":"mpg-fork","name":"forked-db","status":"creating",` +
			`"region":"iad","plan":"starter","disk_size_gb":25,"pg_major_version":"17"}}`,
	}
	client := newTestFlapsClient(t, transport)

	cluster, err := client.ForkManagedPostgresCluster(context.Background(), "mpg-source", ForkManagedPostgresClusterRequest{
		Name: "forked-db",
		Plan: "starter",
	})
	if err != nil {
		t.Fatalf("ForkManagedPostgresCluster() error = %v", err)
	}
	if transport.req.Method != http.MethodPost {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodPost)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-source/fork"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}

	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent["name"], "forked-db"; got != want {
		t.Fatalf("sent name = %v, want %q", got, want)
	}
	if got, want := sent["plan"], "starter"; got != want {
		t.Fatalf("sent plan = %v, want %q", got, want)
	}
	if got, want := cluster.ID, "mpg-fork"; got != want {
		t.Fatalf("cluster ID = %q, want %q", got, want)
	}
	if got, want := cluster.Name, "forked-db"; got != want {
		t.Fatalf("cluster name = %q, want %q", got, want)
	}
	if got, want := cluster.Status, "creating"; got != want {
		t.Fatalf("cluster status = %q, want %q", got, want)
	}
	if got, want := cluster.Plan, "starter"; got != want {
		t.Fatalf("cluster plan = %q, want %q", got, want)
	}
}

func TestForkManagedPostgresClusterOmitsEmptyNameAndPlan(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body:       `{"data":{"id":"mpg-fork","name":"source-db-fork","status":"creating","plan":"basic"}}`,
	}
	client := newTestFlapsClient(t, transport)

	cluster, err := client.ForkManagedPostgresCluster(context.Background(), "mpg-source", ForkManagedPostgresClusterRequest{})
	if err != nil {
		t.Fatalf("ForkManagedPostgresCluster() error = %v", err)
	}
	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if _, ok := sent["plan"]; ok {
		t.Fatalf("plan unexpectedly present in request: %s", body)
	}
	if _, ok := sent["name"]; ok {
		t.Fatalf("name unexpectedly present in request: %s", body)
	}
	if got, want := cluster.Name, "source-db-fork"; got != want {
		t.Fatalf("cluster name = %q, want %q", got, want)
	}
}

func TestForkManagedPostgresClusterPreservesEscapedPath(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body:       `{"data":{"id":"mpg-fork"}}`,
	}
	client := newTestFlapsClient(t, transport)

	_, err := client.ForkManagedPostgresCluster(context.Background(), "a/../b", ForkManagedPostgresClusterRequest{})
	if err != nil {
		t.Fatalf("ForkManagedPostgresCluster() error = %v", err)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/a%2F..%2Fb/fork"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
}

func TestForkManagedPostgresClusterClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusNotFound,
		body:       `{"error":"not found"}`,
	}
	client := newTestFlapsClient(t, transport)

	_, err := client.ForkManagedPostgresCluster(context.Background(), "mpg-missing", ForkManagedPostgresClusterRequest{})
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("ForkManagedPostgresCluster() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestForkManagedPostgresClusterPreservesValidationError(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusUnprocessableEntity,
		body:       `{"error":"plan is invalid"}`,
	}
	client := newTestFlapsClient(t, transport)

	_, err := client.ForkManagedPostgresCluster(context.Background(), "mpg-source", ForkManagedPostgresClusterRequest{
		Plan: "nope",
	})
	var flapsErr *FlapsError
	if !errors.As(err, &flapsErr) {
		t.Fatalf("ForkManagedPostgresCluster() error = %v, want FlapsError", err)
	}
	if got, want := flapsErr.ResponseStatusCode, http.StatusUnprocessableEntity; got != want {
		t.Fatalf("response status = %d, want %d", got, want)
	}
	if got, want := flapsErr.Error(), "plan is invalid"; got != want {
		t.Fatalf("error message = %q, want %q", got, want)
	}
}

func TestListManagedPostgresPlans(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body: `{"data":[` +
			`{"plan":"basic","cpu_kind":"shared","cpus":2,"memory_mb":1024,"monthly_price_usd":38},` +
			`{"plan":"Performance","cpu_kind":"performance","cpus":2,"memory_mb":8192,"monthly_price_usd":282}]}`,
	}
	client := newTestFlapsClient(t, transport)

	plans, err := client.ListManagedPostgresPlans(context.Background(), "personal")
	if err != nil {
		t.Fatalf("ListManagedPostgresPlans() error = %v", err)
	}
	if transport.req.Method != http.MethodGet {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodGet)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/plans"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.Query().Get("org_slug"), "personal"; got != want {
		t.Fatalf("org_slug = %q, want %q", got, want)
	}
	want := []ManagedPostgresPlan{
		{Plan: "basic", CPUKind: "shared", CPUs: 2, MemoryMB: 1024, MonthlyPriceUSD: 38},
		{Plan: "Performance", CPUKind: "performance", CPUs: 2, MemoryMB: 8192, MonthlyPriceUSD: 282},
	}
	if len(plans) != len(want) {
		t.Fatalf("plan count = %d, want %d", len(plans), len(want))
	}
	for i := range want {
		if plans[i] != want[i] {
			t.Fatalf("plans[%d] = %+v, want %+v", i, plans[i], want[i])
		}
	}
}

func TestListManagedPostgresPlansEncodesOrgSlug(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{"data":[]}`}
	client := newTestFlapsClient(t, transport)

	_, err := client.ListManagedPostgresPlans(context.Background(), "a&b=c")
	if err != nil {
		t.Fatalf("ListManagedPostgresPlans() error = %v", err)
	}
	if got, want := transport.req.URL.RawQuery, "org_slug=a%26b%3Dc"; got != want {
		t.Fatalf("raw query = %q, want %q", got, want)
	}
}

func TestListManagedPostgresPlansClassifiesNotFound(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"not found"}`}
	client := newTestFlapsClient(t, transport)

	_, err := client.ListManagedPostgresPlans(context.Background(), "missing-org")
	if !errors.Is(err, ErrFlapsNotFound) {
		t.Fatalf("ListManagedPostgresPlans() error = %v, want ErrFlapsNotFound", err)
	}
}

func TestManagedPostgresForkAndPlanActions(t *testing.T) {
	actions := map[flapsAction]string{
		managedPostgresFork:     "managedPostgresFork",
		managedPostgresPlanList: "managedPostgresPlanList",
	}
	for action, want := range actions {
		if got := action.String(); got != want {
			t.Errorf("action string = %q, want %q", got, want)
		}
	}
}

func TestListManagedPostgresExtensions(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body: `{"data":[` +
			`{"name":"pg_trgm","description":"text similarity","default_version":"1.6","system":false,"installed":null},` +
			`{"name":"postgis","description":"geographic objects","default_version":"3.4","system":true,"installed":{"version":"3.4.1","schema":"public"}},` +
			`{"name":"hstore","description":null,"default_version":null,"system":false,"installed":null}]}`,
	}
	client := newTestFlapsClient(t, transport)

	extensions, err := client.ListManagedPostgresExtensions(context.Background(), "mpg-123", "app")
	if err != nil {
		t.Fatalf("ListManagedPostgresExtensions() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodGet; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/databases/app/extensions"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresExtensionList; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	if len(extensions) != 3 || extensions[0].Installed != nil || extensions[1].Installed == nil || extensions[2].Installed != nil {
		t.Fatalf("extensions = %#v, want uninstalled and installed extensions", extensions)
	}
	if got, want := extensions[0].Name, "pg_trgm"; got != want {
		t.Fatalf("extensions[0].Name = %q, want %q", got, want)
	}
	if extensions[0].Description == nil || *extensions[0].Description != "text similarity" {
		t.Fatalf("extensions[0].Description = %v, want %q", extensions[0].Description, "text similarity")
	}
	if extensions[0].DefaultVersion == nil || *extensions[0].DefaultVersion != "1.6" {
		t.Fatalf("extensions[0].DefaultVersion = %v, want %q", extensions[0].DefaultVersion, "1.6")
	}
	if got, want := extensions[1].Name, "postgis"; got != want {
		t.Fatalf("installed extension name = %q, want %q", got, want)
	}
	if extensions[1].Description == nil || *extensions[1].Description != "geographic objects" {
		t.Fatalf("installed extension description = %v, want %q", extensions[1].Description, "geographic objects")
	}
	if extensions[1].DefaultVersion == nil || *extensions[1].DefaultVersion != "3.4" {
		t.Fatalf("installed extension default version = %v, want %q", extensions[1].DefaultVersion, "3.4")
	}
	if !extensions[1].System {
		t.Fatal("installed extension system = false, want true")
	}
	if got, want := *extensions[1].Installed, (ManagedPostgresInstalledExtension{Version: "3.4.1", Schema: "public"}); got != want {
		t.Fatalf("installed extension = %#v, want %#v", got, want)
	}
	if extensions[2].Description != nil || extensions[2].DefaultVersion != nil {
		t.Fatalf("extensions[2] = %#v, want nil description and default version", extensions[2])
	}
}

func TestEnableManagedPostgresExtension(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
	client := newTestFlapsClient(t, transport)

	err := client.EnableManagedPostgresExtension(context.Background(), "mpg-123", "app", EnableManagedPostgresExtensionRequest{
		Name:         "pg_trgm",
		Schema:       "extensions",
		CreateSchema: true,
	})
	if err != nil {
		t.Fatalf("EnableManagedPostgresExtension() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodPost; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/databases/app/extensions"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresExtensionEnable; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	var sent map[string]any
	if err := json.NewDecoder(transport.req.Body).Decode(&sent); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	want := map[string]any{"name": "pg_trgm", "schema": "extensions", "create_schema": true}
	if !maps.Equal(sent, want) {
		t.Fatalf("request body = %#v, want %#v", sent, want)
	}
}

func TestEnableManagedPostgresExtensionOmitsEmptySchemaAndSendsFalse(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
	client := newTestFlapsClient(t, transport)

	err := client.EnableManagedPostgresExtension(context.Background(), "mpg-123", "app", EnableManagedPostgresExtensionRequest{Name: "pg_trgm"})
	if err != nil {
		t.Fatalf("EnableManagedPostgresExtension() error = %v", err)
	}
	var sent map[string]any
	if err := json.NewDecoder(transport.req.Body).Decode(&sent); err != nil {
		t.Fatalf("decode request body: %v", err)
	}
	want := map[string]any{"name": "pg_trgm", "create_schema": false}
	if !maps.Equal(sent, want) {
		t.Fatalf("request body = %#v, want %#v", sent, want)
	}
}

func TestDisableManagedPostgresExtensionWithForce(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
	client := newTestFlapsClient(t, transport)

	if err := client.DisableManagedPostgresExtension(context.Background(), "mpg-123", "app", "pg_trgm", true); err != nil {
		t.Fatalf("DisableManagedPostgresExtension() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodDelete; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/databases/app/extensions/pg_trgm?force=true"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresExtensionDisable; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
}

func TestManagedPostgresExtensionsPreserveEscapedPaths(t *testing.T) {
	operations := []struct {
		name        string
		statusCode  int
		body        string
		expectedURI string
		run         func(*Client) error
	}{
		{name: "list", statusCode: http.StatusOK, body: `{"data":[]}`, expectedURI: "/v1/postgres/a%2F..%2Fb/databases/db%2F..%2Fname/extensions", run: func(client *Client) error {
			_, err := client.ListManagedPostgresExtensions(context.Background(), "a/../b", "db/../name")
			return err
		}},
		{name: "enable", statusCode: http.StatusNoContent, expectedURI: "/v1/postgres/a%2F..%2Fb/databases/db%2F..%2Fname/extensions", run: func(client *Client) error {
			return client.EnableManagedPostgresExtension(context.Background(), "a/../b", "db/../name", EnableManagedPostgresExtensionRequest{Name: "pg_trgm"})
		}},
		{name: "disable", statusCode: http.StatusNoContent, expectedURI: "/v1/postgres/a%2F..%2Fb/databases/db%2F..%2Fname/extensions/ext%2F..%2Fname", run: func(client *Client) error {
			return client.DisableManagedPostgresExtension(context.Background(), "a/../b", "db/../name", "ext/../name", false)
		}},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: operation.statusCode, body: operation.body}
			if err := operation.run(newTestFlapsClient(t, transport)); err != nil {
				t.Fatalf("operation error = %v", err)
			}
			if got := transport.req.URL.RequestURI(); got != operation.expectedURI {
				t.Fatalf("request URI = %q, want %q", got, operation.expectedURI)
			}
		})
	}
}

func TestDisableManagedPostgresExtensionOmitsForceWhenFalse(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
	client := newTestFlapsClient(t, transport)

	if err := client.DisableManagedPostgresExtension(context.Background(), "mpg-123", "app", "pg_trgm", false); err != nil {
		t.Fatalf("DisableManagedPostgresExtension() error = %v", err)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/databases/app/extensions/pg_trgm"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
}

func TestManagedPostgresExtensionsClassifyNotFound(t *testing.T) {
	operations := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "list", run: func(client *Client) error {
			_, err := client.ListManagedPostgresExtensions(context.Background(), "mpg-123", "app")
			return err
		}},
		{name: "enable", run: func(client *Client) error {
			return client.EnableManagedPostgresExtension(context.Background(), "mpg-123", "app", EnableManagedPostgresExtensionRequest{Name: "pg_trgm"})
		}},
		{name: "disable", run: func(client *Client) error {
			return client.DisableManagedPostgresExtension(context.Background(), "mpg-123", "app", "pg_trgm", false)
		}},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"Cluster not found"}`}
			err := operation.run(newTestFlapsClient(t, transport))
			if !errors.Is(err, ErrFlapsNotFound) {
				t.Fatalf("operation error = %v, want ErrFlapsNotFound", err)
			}
		})
	}
}

func TestManagedPostgresExtensionPreservesFlapsError(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusUnprocessableEntity,
		body:       `{"error":"create_schema must be true or false"}`,
	}
	client := newTestFlapsClient(t, transport)

	err := client.EnableManagedPostgresExtension(context.Background(), "mpg-123", "app", EnableManagedPostgresExtensionRequest{Name: "pg_trgm"})
	var flapsErr *FlapsError
	if !errors.As(err, &flapsErr) {
		t.Fatalf("EnableManagedPostgresExtension() error = %v, want FlapsError", err)
	}
	if got, want := flapsErr.ResponseStatusCode, http.StatusUnprocessableEntity; got != want {
		t.Fatalf("status code = %d, want %d", got, want)
	}
	if got, want := flapsErr.ResponseBodyString(), `{"error":"create_schema must be true or false"}`; got != want {
		t.Fatalf("response body = %q, want %q", got, want)
	}
}

func TestManagedPostgresExtensionActions(t *testing.T) {
	actions := map[flapsAction]string{
		managedPostgresExtensionList:    "managedPostgresExtensionList",
		managedPostgresExtensionEnable:  "managedPostgresExtensionEnable",
		managedPostgresExtensionDisable: "managedPostgresExtensionDisable",
	}
	for action, want := range actions {
		if got := action.String(); got != want {
			t.Errorf("action string = %q, want %q", got, want)
		}
	}
}

func TestCreateManagedPostgresAttachment(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusCreated,
		body:       `{"data":{"postgres_cluster_id":"mpg-123","app_name":"my-app","attached_at":"2026-08-31T12:00:00.000000Z"}}`,
	}
	client := newTestFlapsClient(t, transport)

	attachment, err := client.CreateManagedPostgresAttachment(context.Background(), "mpg-123", CreateManagedPostgresAttachmentRequest{
		AppName: "my-app",
	})
	if err != nil {
		t.Fatalf("CreateManagedPostgresAttachment() error = %v", err)
	}
	if transport.req.Method != http.MethodPost {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodPost)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-123/attachments"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
	body, err := io.ReadAll(transport.req.Body)
	if err != nil {
		t.Fatalf("read request body: %v", err)
	}
	var sent CreateManagedPostgresAttachmentRequest
	if err := json.Unmarshal(body, &sent); err != nil {
		t.Fatalf("decode request body %q: %v", string(body), err)
	}
	if got, want := sent.AppName, "my-app"; got != want {
		t.Fatalf("request app_name = %q, want %q", got, want)
	}
	if got, want := attachment.PostgresClusterID, "mpg-123"; got != want {
		t.Fatalf("attachment.PostgresClusterID = %q, want %q", got, want)
	}
	if got, want := attachment.AppName, "my-app"; got != want {
		t.Fatalf("attachment.AppName = %q, want %q", got, want)
	}
	if got, want := attachment.AttachedAt, "2026-08-31T12:00:00.000000Z"; got != want {
		t.Fatalf("attachment.AttachedAt = %q, want %q", got, want)
	}
}

func TestCreateManagedPostgresAttachmentAccepts200(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body:       `{"data":{"postgres_cluster_id":"mpg-123","app_name":"my-app","attached_at":"2026-08-31T12:00:00.000000Z"}}`,
	}
	client := newTestFlapsClient(t, transport)

	attachment, err := client.CreateManagedPostgresAttachment(context.Background(), "mpg-123", CreateManagedPostgresAttachmentRequest{
		AppName: "my-app",
	})
	if err != nil {
		t.Fatalf("CreateManagedPostgresAttachment() error = %v", err)
	}
	if got, want := attachment.PostgresClusterID, "mpg-123"; got != want {
		t.Fatalf("attachment.PostgresClusterID = %q, want %q", got, want)
	}
}

func TestDeleteManagedPostgresAttachment(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
	client := newTestFlapsClient(t, transport)

	if err := client.DeleteManagedPostgresAttachment(context.Background(), "mpg-123", "my-app"); err != nil {
		t.Fatalf("DeleteManagedPostgresAttachment() error = %v", err)
	}
	if transport.req.Method != http.MethodDelete {
		t.Fatalf("request method = %q, want %q", transport.req.Method, http.MethodDelete)
	}
	if got, want := transport.req.URL.Path, "/v1/postgres/mpg-123/attachments/my-app"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
}

func TestManagedPostgresAttachmentsPreserveEscapedPaths(t *testing.T) {
	deleteOperations := []struct {
		name         string
		clusterID    string
		appName      string
		expectedPath string
	}{
		{name: "slash", clusterID: "a/b", appName: "x/y", expectedPath: "/v1/postgres/a%2Fb/attachments/x%2Fy"},
		{name: "dot_segment", clusterID: "a/../b", appName: "x/../y", expectedPath: "/v1/postgres/a%2F..%2Fb/attachments/x%2F..%2Fy"},
	}

	for _, op := range deleteOperations {
		t.Run("delete/"+op.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
			client := newTestFlapsClient(t, transport)
			if err := client.DeleteManagedPostgresAttachment(context.Background(), op.clusterID, op.appName); err != nil {
				t.Fatalf("request error = %v", err)
			}
			if got := transport.req.URL.RequestURI(); got != op.expectedPath {
				t.Fatalf("request URI = %q, want %q", got, op.expectedPath)
			}
		})
	}

	// Create operations don't include app_name in the URL path (it's in the request body),
	// but the cluster ID should still be properly escaped.
	createOperations := []struct {
		name         string
		clusterID    string
		expectedPath string
	}{
		{name: "slash", clusterID: "a/b", expectedPath: "/v1/postgres/a%2Fb/attachments"},
		{name: "dot_segment", clusterID: "a/../b", expectedPath: "/v1/postgres/a%2F..%2Fb/attachments"},
	}

	for _, op := range createOperations {
		t.Run("create/"+op.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{
				statusCode: http.StatusCreated,
				body:       `{"data":{"postgres_cluster_id":"a%2Fb","app_name":"x%2Fy","attached_at":"2026-08-31T12:00:00.000000Z"}}`,
			}
			client := newTestFlapsClient(t, transport)
			if _, err := client.CreateManagedPostgresAttachment(context.Background(), op.clusterID, CreateManagedPostgresAttachmentRequest{AppName: "x/y"}); err != nil {
				t.Fatalf("request error = %v", err)
			}
			if got := transport.req.URL.RequestURI(); got != op.expectedPath {
				t.Fatalf("request URI = %q, want %q", got, op.expectedPath)
			}
		})
	}
}

func TestManagedPostgresAttachmentsClassifyNotFound(t *testing.T) {
	operations := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "create", run: func(client *Client) error {
			_, err := client.CreateManagedPostgresAttachment(context.Background(), "mpg-123", CreateManagedPostgresAttachmentRequest{AppName: "my-app"})
			return err
		}},
		{name: "delete", run: func(client *Client) error {
			return client.DeleteManagedPostgresAttachment(context.Background(), "mpg-123", "my-app")
		}},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusNotFound, body: `{"error":"not found"}`}
			err := operation.run(newTestFlapsClient(t, transport))
			if !errors.Is(err, ErrFlapsNotFound) {
				t.Fatalf("request error = %v, want ErrFlapsNotFound", err)
			}
			var flapsErr *FlapsError
			if !errors.As(err, &flapsErr) {
				t.Fatalf("request error = %v, want wrapped FlapsError", err)
			}
		})
	}
}

func TestManagedPostgresAttachmentsClassifyGone(t *testing.T) {
	operations := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "create", run: func(client *Client) error {
			_, err := client.CreateManagedPostgresAttachment(context.Background(), "mpg-123", CreateManagedPostgresAttachmentRequest{AppName: "my-app"})
			return err
		}},
		{name: "delete", run: func(client *Client) error {
			return client.DeleteManagedPostgresAttachment(context.Background(), "mpg-123", "my-app")
		}},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusGone, body: `{"error":"gone"}`}
			err := operation.run(newTestFlapsClient(t, transport))
			if !errors.Is(err, ErrFlapsGone) {
				t.Fatalf("request error = %v, want ErrFlapsGone", err)
			}
			var flapsErr *FlapsError
			if !errors.As(err, &flapsErr) {
				t.Fatalf("request error = %v, want wrapped FlapsError", err)
			}
		})
	}
}

func TestManagedPostgresAttachmentsPreserveNonNotFoundErrors(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		run        func(*Client) error
	}{
		{name: "create_forbidden", statusCode: http.StatusForbidden, run: func(client *Client) error {
			_, err := client.CreateManagedPostgresAttachment(context.Background(), "mpg-123", CreateManagedPostgresAttachmentRequest{AppName: "my-app"})
			return err
		}},
		{name: "delete_forbidden", statusCode: http.StatusForbidden, run: func(client *Client) error {
			return client.DeleteManagedPostgresAttachment(context.Background(), "mpg-123", "my-app")
		}},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: test.statusCode, body: `{"error":"request rejected"}`}
			err := test.run(newTestFlapsClient(t, transport))
			if errors.Is(err, ErrFlapsNotFound) {
				t.Fatalf("request error = %v, unexpectedly classified as not found", err)
			}
			var flapsErr *FlapsError
			if !errors.As(err, &flapsErr) {
				t.Fatalf("request error = %v, want FlapsError", err)
			}
			if got, want := flapsErr.ResponseStatusCode, test.statusCode; got != want {
				t.Fatalf("response status = %d, want %d", got, want)
			}
		})
	}
}

const nonSensitiveClusterBody = `{"data":{"id":"mpg-123","name":"MARKER_NOT_SENSITIVE","status":"ready","region":"iad","plan":"basic","disk_size_gb":0,"cpus":0,"cpu_kind":"","memory_mb":0,"replicas":0,"pg_major_version":"","postgis_enabled":false,"endpoints":{"primary":{"direct":{"host":"","port":0},"pooler":{"host":"","port":0}}},"organization":{"name":"","slug":""},"created_at":"","attached_apps":[]}}`

func TestManagedPostgresCredentialResponsesAreNotLogged(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		secret string
		call   func(*Client) (string, error)
	}{
		{
			name:   "rotate password",
			body:   `{"data":{"username":"appuser","password":"sekret-XYZ"}}`,
			secret: "sekret-XYZ",
			call: func(c *Client) (string, error) {
				creds, err := c.RotateManagedPostgresUserPassword(context.Background(), "mpg-123", "appuser", RotateManagedPostgresUserPasswordRequest{})
				return creds.Password, err
			},
		},
		{
			name:   "get credentials",
			body:   `{"data":{"username":"appuser","password":"sekret-ABC"}}`,
			secret: "sekret-ABC",
			call: func(c *Client) (string, error) {
				creds, err := c.GetManagedPostgresUserCredentials(context.Background(), "mpg-123", "appuser")
				return creds.Password, err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logger := &fakeLogger{}
			opts := NewClientOpts{
				Transport: &managedPostgresRoundTripper{statusCode: http.StatusOK, body: tt.body},
				Logger:    logger,
			}
			t.Setenv("FLY_FLAPS_BASE_URL", "http://example.test")
			client, err := NewWithOptions(context.Background(), opts)
			if err != nil {
				t.Fatalf("NewWithOptions: %v", err)
			}

			got, err := tt.call(client)
			if err != nil {
				t.Fatalf("call error = %v", err)
			}
			if got != tt.secret {
				t.Fatalf("decoded value = %q, want %q", got, tt.secret)
			}

			var secretLogged bool
			for _, line := range logger.lines {
				if strings.Contains(line, tt.secret) {
					secretLogged = true
				}
			}

			if secretLogged {
				t.Fatalf("secret %q was logged", tt.secret)
			}
		})
	}
}

func TestManagedPostgresRotatePasswordErrorBodyIsNotLogged(t *testing.T) {
	logger := &fakeLogger{}
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusUnprocessableEntity,
		body:       `{"error":"ROTATE_VALIDATION_MARKER"}`,
	}
	opts := NewClientOpts{
		Transport: transport,
		Logger:    logger,
	}
	t.Setenv("FLY_FLAPS_BASE_URL", "http://example.test")
	client, err := NewWithOptions(context.Background(), opts)
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}

	_, err = client.RotateManagedPostgresUserPassword(context.Background(), "mpg-123", "appuser", RotateManagedPostgresUserPasswordRequest{})
	if err == nil {
		t.Fatalf("RotateManagedPostgresUserPassword() expected error, got nil")
	}

	var markerLogged bool
	for _, line := range logger.lines {
		if strings.Contains(line, "ROTATE_VALIDATION_MARKER") {
			markerLogged = true
		}
	}

	if markerLogged {
		t.Fatalf("error body marker was logged: %v", logger.lines)
	}
}

// Retrying a rotation can change the password twice.
func TestManagedPostgresRotatePasswordSkipsAutoRetry(t *testing.T) {
	tests := []struct {
		name          string
		body          string
		call          func(*Client) error
		wantErr       bool
		wantCallCount int
	}{
		{
			name: "rotate password does not retry",
			body: `{"data":{"username":"appuser","password":"new-pw"}}`,
			call: func(c *Client) error {
				_, err := c.RotateManagedPostgresUserPassword(context.Background(), "mpg-123", "appuser", RotateManagedPostgresUserPasswordRequest{})
				return err
			},
			wantErr:       true,
			wantCallCount: 1,
		},
		{
			name: "get cluster retries (control)",
			body: nonSensitiveClusterBody,
			call: func(c *Client) error {
				_, err := c.GetManagedPostgresCluster(context.Background(), "mpg-123")
				return err
			},
			wantErr:       false,
			wantCallCount: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &scriptedTripper{steps: []step{
				{statusCode: http.StatusBadGateway, body: `{"error":"bad gateway"}`},
				{statusCode: http.StatusOK, body: tt.body},
			}}
			t.Setenv("FLY_FLAPS_BASE_URL", "http://example.test")
			client, err := NewWithOptions(context.Background(), NewClientOpts{Transport: transport})
			if err != nil {
				t.Fatalf("NewWithOptions: %v", err)
			}

			err = tt.call(client)
			if tt.wantErr {
				var flapsErr *FlapsError
				if !errors.As(err, &flapsErr) {
					t.Fatalf("error = %v, want FlapsError", err)
				}
				if got, want := flapsErr.ResponseStatusCode, http.StatusBadGateway; got != want {
					t.Fatalf("response status = %d, want %d", got, want)
				}
			} else if err != nil {
				t.Fatalf("call error = %v", err)
			}

			if got, want := transport.callCount(), tt.wantCallCount; got != want {
				t.Fatalf("transport called %d times, want %d", got, want)
			}
		})
	}
}

func TestManagedPostgresAttachmentActions(t *testing.T) {
	actions := map[flapsAction]string{
		managedPostgresAttachmentCreate: "managedPostgresAttachmentCreate",
		managedPostgresAttachmentDelete: "managedPostgresAttachmentDelete",
	}
	for action, want := range actions {
		if got := action.String(); got != want {
			t.Errorf("action string = %q, want %q", got, want)
		}
	}
}

func TestGetManagedPostgresClusterDecodesStorageFields(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body: `{"data":{"id":"mpg-123","name":"example","status":"ready","region":"iad",` +
			`"disk_size_gb":10,"storage_used_bytes":1288490188,"storage_provisioned_bytes":21474836480}}`,
	}
	client := newTestFlapsClient(t, transport)

	cluster, err := client.GetManagedPostgresCluster(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("GetManagedPostgresCluster() error = %v", err)
	}
	if cluster.StorageUsedBytes == nil || *cluster.StorageUsedBytes != 1288490188 {
		t.Fatalf("StorageUsedBytes = %v, want 1288490188", cluster.StorageUsedBytes)
	}
	if cluster.StorageProvisionedBytes == nil || *cluster.StorageProvisionedBytes != 21474836480 {
		t.Fatalf("StorageProvisionedBytes = %v, want 21474836480", cluster.StorageProvisionedBytes)
	}
}

func TestGetManagedPostgresClusterStorageFieldsNullWhenAbsent(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body:       `{"data":{"id":"mpg-123","name":"example","status":"creating","region":"iad","disk_size_gb":10}}`,
	}
	client := newTestFlapsClient(t, transport)

	cluster, err := client.GetManagedPostgresCluster(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("GetManagedPostgresCluster() error = %v", err)
	}
	if cluster.StorageUsedBytes != nil || cluster.StorageProvisionedBytes != nil {
		t.Fatalf("storage fields = %v/%v, want nil/nil", cluster.StorageUsedBytes, cluster.StorageProvisionedBytes)
	}
}

func TestListManagedPostgresUsersDecodesRolesAndDatabases(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body: `{"data":[` +
			`{"username":"old_agent","role":"writer","roles":null},` +
			`{"username":"no_key","role":"reader"},` +
			`{"username":"no_roles","role":"reader","roles":[],"databases_limited":false,"databases":[]},` +
			`{"username":"analytics","role":"custom","roles":["Team B","analytics"],"databases_limited":true,"databases":["app1","app2"]}` +
			`]}`,
	}
	client := newTestFlapsClient(t, transport)

	users, err := client.ListManagedPostgresUsers(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("ListManagedPostgresUsers() error = %v", err)
	}
	if len(users) != 4 {
		t.Fatalf("user count = %d, want 4", len(users))
	}
	for _, i := range []int{0, 1} {
		if users[i].Roles != nil {
			t.Fatalf("users[%d].Roles = %#v, want nil", i, users[i].Roles)
		}
		if users[i].DatabasesLimited {
			t.Fatalf("users[%d].DatabasesLimited = true, want false", i)
		}
	}
	if users[2].Roles == nil || len(users[2].Roles) != 0 {
		t.Fatalf("users[2].Roles = %#v, want an empty non-nil slice", users[2].Roles)
	}
	if got, want := users[3].Role, ManagedPostgresUserRoleCustom; got != want {
		t.Fatalf("users[3].Role = %q, want %q", got, want)
	}
	if got, want := strings.Join(users[3].Roles, ","), "Team B,analytics"; got != want {
		t.Fatalf("users[3].Roles = %q, want %q", got, want)
	}
	if !users[3].DatabasesLimited {
		t.Fatalf("users[3].DatabasesLimited = false, want true")
	}
	if got, want := strings.Join(users[3].Databases, ","), "app1,app2"; got != want {
		t.Fatalf("users[3].Databases = %q, want %q", got, want)
	}
}

func TestCreateManagedPostgresUserDatabases(t *testing.T) {
	tests := []struct {
		name      string
		databases []string
		wantKey   bool
	}{
		{name: "nil_omitted", databases: nil},
		// An empty list is sent so the API rejects it, instead of reading
		// a missing key as every database.
		{name: "empty_sent", databases: []string{}, wantKey: true},
		{name: "set", databases: []string{"app1", "app2"}, wantKey: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{
				statusCode: http.StatusCreated,
				body:       `{"data":{"username":"analytics","role":"custom","roles":[],"databases_limited":true,"databases":["app1","app2"]}}`,
			}
			client := newTestFlapsClient(t, transport)

			user, err := client.CreateManagedPostgresUser(context.Background(), "mpg-123", CreateManagedPostgresUserRequest{
				Username:  "analytics",
				Role:      string(ManagedPostgresUserRoleCustom),
				Databases: tt.databases,
			})
			if err != nil {
				t.Fatalf("CreateManagedPostgresUser() error = %v", err)
			}
			body, err := io.ReadAll(transport.req.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			var sent map[string]any
			if err := json.Unmarshal(body, &sent); err != nil {
				t.Fatalf("decode request body %q: %v", string(body), err)
			}
			got, ok := sent["databases"]
			if ok != tt.wantKey {
				t.Fatalf("databases key present = %v, want %v in %s", ok, tt.wantKey, body)
			}
			if tt.wantKey {
				list, isList := got.([]any)
				if !isList || len(list) != len(tt.databases) {
					t.Fatalf("sent databases = %#v, want %#v", got, tt.databases)
				}
				for i, name := range tt.databases {
					if list[i] != name {
						t.Fatalf("sent databases = %#v, want %#v", got, tt.databases)
					}
				}
			}
			if !user.DatabasesLimited || strings.Join(user.Databases, ",") != "app1,app2" {
				t.Fatalf("user = %#v, want limited to app1, app2", user)
			}
			if user.Roles == nil || len(user.Roles) != 0 {
				t.Fatalf("user.Roles = %#v, want an empty non-nil slice", user.Roles)
			}
		})
	}
}

func TestSetManagedPostgresUserDatabases(t *testing.T) {
	tests := []struct {
		name string
		req  SetManagedPostgresUserDatabasesRequest
		want string
	}{
		{
			name: "not_limited",
			req:  SetManagedPostgresUserDatabasesRequest{DatabasesLimited: false},
			want: `{"databases_limited":false}`,
		},
		{
			name: "not_limited_sends_empty_list",
			req:  SetManagedPostgresUserDatabasesRequest{DatabasesLimited: false, Databases: []string{}},
			want: `{"databases_limited":false,"databases":[]}`,
		},
		{
			// Sent as is, so the API rejects it instead of reading it as
			// every database.
			name: "limited_sends_empty_list",
			req:  SetManagedPostgresUserDatabasesRequest{DatabasesLimited: true, Databases: []string{}},
			want: `{"databases_limited":true,"databases":[]}`,
		},
		{
			name: "limited",
			req:  SetManagedPostgresUserDatabasesRequest{DatabasesLimited: true, Databases: []string{"app1"}},
			want: `{"databases_limited":true,"databases":["app1"]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusNoContent}
			client := newTestFlapsClient(t, transport)

			if err := client.SetManagedPostgresUserDatabases(context.Background(), "mpg-123", "analytics", tt.req); err != nil {
				t.Fatalf("SetManagedPostgresUserDatabases() error = %v", err)
			}
			if got, want := transport.req.Method, http.MethodPut; got != want {
				t.Fatalf("request method = %q, want %q", got, want)
			}
			if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/users/analytics/databases"; got != want {
				t.Fatalf("request URI = %q, want %q", got, want)
			}
			if got, want := actionFromContext(transport.req.Context()), managedPostgresUserDatabasesSet; got != want {
				t.Fatalf("request action = %q, want %q", got, want)
			}
			body, err := io.ReadAll(transport.req.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			if got := strings.TrimSpace(string(body)); got != tt.want {
				t.Fatalf("request body = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestListManagedPostgresRolesTraversesPages(t *testing.T) {
	transport := &listAppsRoundTripper{bodies: []string{
		`{"data":[{"name":"Team B","member_count":1}],"next_cursor":"AXsi="}`,
		`{"data":[{"name":"analytics","member_count":3},{"name":"empty"}]}`,
	}}
	client := newTestFlapsClient(t, transport)

	list, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
	roles := list.Roles
	if err != nil {
		t.Fatalf("ListManagedPostgresRoles() error = %v", err)
	}
	want := []ManagedPostgresRole{{Name: "Team B", MemberCount: 1}, {Name: "analytics", MemberCount: 3}, {Name: "empty"}}
	if !slices.Equal(roles, want) {
		t.Fatalf("roles = %#v, want %#v", roles, want)
	}
	if len(transport.requests) != 2 {
		t.Fatalf("request count = %d, want 2", len(transport.requests))
	}
	for i, req := range transport.requests {
		if got, want := req.Method, http.MethodGet; got != want {
			t.Fatalf("request %d method = %q, want %q", i, got, want)
		}
		if got, want := req.URL.Path, "/v1/postgres/mpg-123/roles"; got != want {
			t.Fatalf("request %d path = %q, want %q", i, got, want)
		}
		if got, want := req.URL.Query().Get("limit"), "1000"; got != want {
			t.Fatalf("request %d limit = %q, want %q", i, got, want)
		}
		if got, want := actionFromContext(req.Context()), managedPostgresRoleList; got != want {
			t.Fatalf("request %d action = %q, want %q", i, got, want)
		}
	}
	if transport.requests[0].URL.Query().Has("cursor") {
		t.Fatalf("first request has a cursor: %q", transport.requests[0].URL.RawQuery)
	}
	// Cursors can end in "=", so they must be URL-encoded.
	if got, want := transport.requests[1].URL.RawQuery, "cursor=AXsi%3D&limit=1000"; got != want {
		t.Fatalf("second request query = %q, want %q", got, want)
	}
}

func TestListManagedPostgresRoleMembersTraversesPages(t *testing.T) {
	transport := &listAppsRoundTripper{bodies: []string{
		`{"data":[{"name":"alice"},{"name":"reporting"}],"next_cursor":"page-2"}`,
		`{"data":[{"name":"writer"}],"next_cursor":""}`,
	}}
	client := newTestFlapsClient(t, transport)

	members, err := client.ListManagedPostgresRoleMembers(context.Background(), "mpg-123", "analytics")
	if err != nil {
		t.Fatalf("ListManagedPostgresRoleMembers() error = %v", err)
	}
	want := []ManagedPostgresRoleMember{{Name: "alice"}, {Name: "reporting"}, {Name: "writer"}}
	if !slices.Equal(members, want) {
		t.Fatalf("members = %#v, want %#v", members, want)
	}
	if len(transport.requests) != 2 {
		t.Fatalf("request count = %d, want 2", len(transport.requests))
	}
	for i, req := range transport.requests {
		if got, want := req.URL.Path, "/v1/postgres/mpg-123/roles/members"; got != want {
			t.Fatalf("request %d path = %q, want %q", i, got, want)
		}
		query := req.URL.Query()
		if got, want := query.Get("role"), "analytics"; got != want {
			t.Fatalf("request %d role = %q, want %q", i, got, want)
		}
		if got, want := query.Get("limit"), "1000"; got != want {
			t.Fatalf("request %d limit = %q, want %q", i, got, want)
		}
		if got, want := actionFromContext(req.Context()), managedPostgresRoleMemberList; got != want {
			t.Fatalf("request %d action = %q, want %q", i, got, want)
		}
	}
	if got, want := transport.requests[1].URL.Query().Get("cursor"), "page-2"; got != want {
		t.Fatalf("second request cursor = %q, want %q", got, want)
	}
}

func TestListManagedPostgresRolesRetriesFailedPage(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusServiceUnavailable, http.StatusTooManyRequests} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			transport := &listAppsRoundTripper{
				bodies: []string{
					`{"data":[{"name":"a","member_count":1}],"next_cursor":"page-2"}`,
					`{"error":"try again"}`,
					`{"data":[{"name":"b","member_count":2}]}`,
				},
				statuses: []int{0, status},
			}
			client := newTestFlapsClient(t, transport)

			list, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			roles := list.Roles
			if err != nil {
				t.Fatalf("ListManagedPostgresRoles() error = %v", err)
			}
			if len(roles) != 2 || roles[0].Name != "a" || roles[1].Name != "b" {
				t.Fatalf("roles = %#v, want a, b", roles)
			}
			if len(transport.requests) != 3 {
				t.Fatalf("request count = %d, want 3", len(transport.requests))
			}
			if got, want := transport.requests[2].URL.Query().Get("cursor"), "page-2"; got != want {
				t.Fatalf("retried request cursor = %q, want %q", got, want)
			}
		})
	}
}

func TestListManagedPostgresRolesGivesUpOnPageThatKeepsFailing(t *testing.T) {
	transport := &listAppsRoundTripper{
		bodies: []string{
			`{"data":[{"name":"a","member_count":1}],"next_cursor":"page-2"}`,
			`{"error":"boom"}`,
			`{"error":"boom"}`,
			`{"error":"boom"}`,
			`{"error":"boom"}`,
		},
		statuses: []int{0, 500, 500, 500, 500},
	}
	client := newTestFlapsClient(t, transport)

	list, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
	roles := list.Roles
	var ferr *FlapsError
	if !errors.As(err, &ferr) || ferr.ResponseStatusCode != http.StatusInternalServerError {
		t.Fatalf("ListManagedPostgresRoles() error = %v, want a 500 FlapsError", err)
	}
	if roles != nil {
		t.Fatalf("roles = %#v, want nil", roles)
	}
	if len(transport.requests) != 5 {
		t.Fatalf("request count = %d, want 5", len(transport.requests))
	}
	for i, req := range transport.requests[1:] {
		if got, want := req.URL.Query().Get("cursor"), "page-2"; got != want {
			t.Fatalf("attempt %d cursor = %q, want %q", i+1, got, want)
		}
	}
}

func TestListManagedPostgresRolesStopsWhenCanceledBetweenPages(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var requests atomic.Int32
	var secondCursor atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			fmt.Fprint(w, `{"data":[{"name":"a","member_count":1}],"next_cursor":"page-2"}`)
			return
		}
		// The client asks for page 2 only after it has read page 1. Cancel
		// now, and answer only once the client has dropped the request.
		secondCursor.Store(r.URL.Query().Get("cursor"))
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()

	t.Setenv("FLY_FLAPS_BASE_URL", server.URL)
	client, err := NewWithOptions(context.Background(), NewClientOpts{})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}

	list, err := client.ListManagedPostgresRoles(ctx, "mpg-123")
	roles := list.Roles
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListManagedPostgresRoles() error = %v, want context.Canceled", err)
	}
	if roles != nil {
		t.Fatalf("roles = %#v, want nil", roles)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("server saw %d requests, want 2", got)
	}
	if got, want := secondCursor.Load(), "page-2"; got != want {
		t.Fatalf("second request cursor = %v, want %q", got, want)
	}
}

func TestListManagedPostgresRolesEmptyIsNotNil(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{"data":[]}`}
	client := newTestFlapsClient(t, transport)

	list, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
	roles := list.Roles
	if err != nil {
		t.Fatalf("ListManagedPostgresRoles() error = %v", err)
	}
	if roles == nil || len(roles) != 0 {
		t.Fatalf("roles = %#v, want an empty non-nil slice", roles)
	}
	out, err := json.Marshal(roles)
	if err != nil {
		t.Fatalf("encode roles: %v", err)
	}
	if got, want := string(out), "[]"; got != want {
		t.Fatalf("encoded roles = %s, want %s", got, want)
	}
}

func TestListManagedPostgresRolesDoesNotRetryPagingOrVersionErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{name: "expired_cursor", status: http.StatusBadRequest, body: `{"error":"cursor is expired"}`},
		{name: "maintenance_required", status: http.StatusUnprocessableEntity, body: maintenanceRequiredBody("Customer roles are not available on this cluster yet")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &listAppsRoundTripper{bodies: []string{tt.body}, statuses: []int{tt.status}}
			client := newTestFlapsClient(t, transport)

			_, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			var ferr *FlapsError
			if !errors.As(err, &ferr) || ferr.ResponseStatusCode != tt.status {
				t.Fatalf("ListManagedPostgresRoles() error = %v, want a %d FlapsError", err, tt.status)
			}
			if len(transport.requests) != 1 {
				t.Fatalf("request count = %d, want 1", len(transport.requests))
			}
		})
	}
}

func TestListManagedPostgresRolesRejectsRepeatedCursor(t *testing.T) {
	tests := []struct {
		name    string
		cursors []string
	}{
		{name: "immediate", cursors: []string{"A", "A"}},
		{name: "earlier", cursors: []string{"A", "B", "A"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var bodies []string
			for i, cursor := range tt.cursors {
				bodies = append(bodies, fmt.Sprintf(`{"data":[{"name":"r%d"}],"next_cursor":%q}`, i, cursor))
			}
			transport := &listAppsRoundTripper{bodies: bodies}
			client := newTestFlapsClient(t, transport)

			list, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			roles := list.Roles
			if err == nil {
				t.Fatalf("ListManagedPostgresRoles() = %#v, want an error", roles)
			}
			if !strings.Contains(err.Error(), "same cursor") {
				t.Fatalf("ListManagedPostgresRoles() error = %v, want a repeated cursor error", err)
			}
			if got, want := len(transport.requests), len(tt.cursors); got != want {
				t.Fatalf("request count = %d, want %d", got, want)
			}
		})
	}
}

// maintenanceRequiredBody is what the API answers, with status 422, when a
// cluster can't do the call yet.
func maintenanceRequiredBody(message string) string {
	return fmt.Sprintf(`{"error":%q,"status":"maintenance_required"}`, message)
}

func TestManagedPostgresClassifiesMaintenanceRequired(t *testing.T) {
	const (
		rolesMessage  = "Customer roles are not available on this cluster yet"
		usersMessage  = "Custom users and database limits are not available on this cluster yet"
		accessMessage = "Access management is not available on this cluster yet"
	)
	schema := "reports"

	operations := []struct {
		name    string
		prefix  string
		message string
		run     func(*Client) error
	}{
		{name: "roles", prefix: "failed to list Managed Postgres roles", message: rolesMessage, run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			return err
		}},
		{name: "role_members", prefix: "failed to list Managed Postgres role members", message: rolesMessage, run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoleMembers(context.Background(), "mpg-123", "analytics")
			return err
		}},
		{name: "create_role", prefix: "failed to create Managed Postgres role", message: rolesMessage, run: func(client *Client) error {
			_, err := client.CreateManagedPostgresRole(context.Background(), "mpg-123", "analytics")
			return err
		}},
		{name: "delete_role", prefix: "failed to delete Managed Postgres role", message: rolesMessage, run: func(client *Client) error {
			return client.DeleteManagedPostgresRole(context.Background(), "mpg-123", "analytics")
		}},
		{name: "add_member", prefix: "failed to add Managed Postgres role member", message: rolesMessage, run: func(client *Client) error {
			return client.AddManagedPostgresRoleMember(context.Background(), "mpg-123", "analytics", "alice")
		}},
		{name: "remove_member", prefix: "failed to remove Managed Postgres role member", message: rolesMessage, run: func(client *Client) error {
			return client.RemoveManagedPostgresRoleMember(context.Background(), "mpg-123", "analytics", "alice")
		}},
		{name: "set_databases", prefix: "failed to set Managed Postgres user databases", message: usersMessage, run: func(client *Client) error {
			return client.SetManagedPostgresUserDatabases(context.Background(), "mpg-123", "analytics", SetManagedPostgresUserDatabasesRequest{DatabasesLimited: true, Databases: []string{"app1"}})
		}},
		{name: "create", prefix: "failed to create Managed Postgres user", message: usersMessage, run: func(client *Client) error {
			_, err := client.CreateManagedPostgresUser(context.Background(), "mpg-123", CreateManagedPostgresUserRequest{Username: "analytics", Role: "custom"})
			return err
		}},
		{name: "update", prefix: "failed to update Managed Postgres user role", message: usersMessage, run: func(client *Client) error {
			return client.UpdateManagedPostgresUserRole(context.Background(), "mpg-123", "analytics", UpdateManagedPostgresUserRoleRequest{Role: string(ManagedPostgresUserRoleCustom)})
		}},
		{name: "list_access", prefix: "failed to list Managed Postgres access", message: accessMessage, run: func(client *Client) error {
			_, err := client.ListManagedPostgresAccess(context.Background(), "mpg-123", "analytics")
			return err
		}},
		{name: "set_access", prefix: "failed to set Managed Postgres access", message: accessMessage, run: func(client *Client) error {
			return client.SetManagedPostgresAccess(context.Background(), "mpg-123", SetManagedPostgresAccessRequest{Grantee: "analytics", Database: "app", Schema: &schema, Level: ManagedPostgresAccessLevelRead})
		}},
		{name: "remove_access", prefix: "failed to remove Managed Postgres access", message: accessMessage, run: func(client *Client) error {
			return client.RemoveManagedPostgresAccess(context.Background(), "mpg-123", "analytics", "app", nil)
		}},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusUnprocessableEntity, body: maintenanceRequiredBody(operation.message)}

			err := operation.run(newTestFlapsClient(t, transport))
			if !IsMaintenanceRequiredError(err) {
				t.Fatalf("request error = %v, want a maintenance required error", err)
			}
			if errors.Is(err, ErrFlapsNotFound) {
				t.Fatalf("request error = %v, unexpectedly classified as not found", err)
			}
			if got, want := err.Error(), operation.prefix+": "+operation.message; got != want {
				t.Fatalf("request error = %q, want %q", got, want)
			}
		})
		// A 422 without the status is a rejected request, and other statuses
		// carrying no status word are not "needs an update" either.
		for _, other := range []struct {
			name   string
			status int
			body   string
		}{
			{name: "invalid_request", status: http.StatusUnprocessableEntity, body: `{"error":"role is required"}`},
			{name: "waking", status: http.StatusConflict, body: `{"status":"cluster_waking","error":"The cluster is waking up. Please retry shortly."}`},
			{name: "internal_error", status: http.StatusInternalServerError, body: `{"error":"boom"}`},
		} {
			t.Run(operation.name+"/"+other.name, func(t *testing.T) {
				transport := &listAppsRoundTripper{
					bodies:   []string{other.body, other.body, other.body, other.body},
					statuses: []int{other.status, other.status, other.status, other.status},
				}

				err := operation.run(newTestFlapsClient(t, transport))
				var ferr *FlapsError
				if !errors.As(err, &ferr) || ferr.ResponseStatusCode != other.status {
					t.Fatalf("request error = %v, want a %d FlapsError", err, other.status)
				}
				if IsMaintenanceRequiredError(err) {
					t.Fatalf("request error = %v, unexpectedly classified as maintenance required", err)
				}
			})
		}
	}

	if IsMaintenanceRequiredError(nil) || IsMaintenanceRequiredError(errors.New("maintenance_required")) {
		t.Fatal("a nil error and a plain error must not be classified as maintenance required")
	}
}

// TestManagedPostgresWritesAreSentOnce covers the writes whose 5xx can come
// after the change applied. The first answer is the API's write timeout. A
// second request would get the scripted answer that follows it.
func TestManagedPostgresWritesAreSentOnce(t *testing.T) {
	const timeout = `{"error":"The cluster did not answer in time. The change may have been applied. Check before trying again."}`
	schema := "reports"

	writes := []struct {
		name string
		// second is what the API would answer if the request were sent again
		// after the first one applied.
		secondStatus int
		secondBody   string
		run          func(*Client) error
	}{
		{name: "create_user", secondStatus: http.StatusConflict, secondBody: `{"error":"User already exists"}`, run: func(client *Client) error {
			_, err := client.CreateManagedPostgresUser(context.Background(), "mpg-123", CreateManagedPostgresUserRequest{Username: "analytics", Role: "custom"})
			return err
		}},
		{name: "update_user_role", secondStatus: http.StatusNoContent, run: func(client *Client) error {
			return client.UpdateManagedPostgresUserRole(context.Background(), "mpg-123", "analytics", UpdateManagedPostgresUserRoleRequest{Role: "reader"})
		}},
		{name: "delete_user", secondStatus: http.StatusNotFound, secondBody: `{"error":"User not found"}`, run: func(client *Client) error {
			return client.DeleteManagedPostgresUser(context.Background(), "mpg-123", "analytics")
		}},
		{name: "set_databases", secondStatus: http.StatusNoContent, run: func(client *Client) error {
			return client.SetManagedPostgresUserDatabases(context.Background(), "mpg-123", "analytics", SetManagedPostgresUserDatabasesRequest{DatabasesLimited: true, Databases: []string{"app1"}})
		}},
		{name: "create_role", secondStatus: http.StatusConflict, secondBody: `{"error":"A user or role named \"analytics\" already exists"}`, run: func(client *Client) error {
			_, err := client.CreateManagedPostgresRole(context.Background(), "mpg-123", "analytics")
			return err
		}},
		{name: "delete_role", secondStatus: http.StatusNotFound, secondBody: `{"error":"role \"analytics\" does not exist"}`, run: func(client *Client) error {
			return client.DeleteManagedPostgresRole(context.Background(), "mpg-123", "analytics")
		}},
		{name: "add_member", secondStatus: http.StatusNoContent, run: func(client *Client) error {
			return client.AddManagedPostgresRoleMember(context.Background(), "mpg-123", "analytics", "alice")
		}},
		{name: "remove_member", secondStatus: http.StatusNoContent, run: func(client *Client) error {
			return client.RemoveManagedPostgresRoleMember(context.Background(), "mpg-123", "analytics", "alice")
		}},
		{name: "set_access", secondStatus: http.StatusNoContent, run: func(client *Client) error {
			return client.SetManagedPostgresAccess(context.Background(), "mpg-123", SetManagedPostgresAccessRequest{Grantee: "analytics", Database: "app", Schema: &schema, Level: ManagedPostgresAccessLevelReadWrite})
		}},
		{name: "remove_access", secondStatus: http.StatusNoContent, run: func(client *Client) error {
			return client.RemoveManagedPostgresAccess(context.Background(), "mpg-123", "analytics", "app", nil)
		}},
	}

	for _, write := range writes {
		t.Run(write.name, func(t *testing.T) {
			transport := &scriptedTripper{steps: []step{
				{statusCode: http.StatusServiceUnavailable, body: timeout},
				{statusCode: write.secondStatus, body: write.secondBody},
			}}

			err := write.run(newTestFlapsClient(t, transport))
			var ferr *FlapsError
			if !errors.As(err, &ferr) || ferr.ResponseStatusCode != http.StatusServiceUnavailable {
				t.Fatalf("request error = %v, want the first answer, a 503 FlapsError", err)
			}
			if got := transport.callCount(); got != 1 {
				t.Fatalf("request count = %d, want 1", got)
			}
		})
	}
}

// TestManagedPostgresPagedListsRetryInOnePlace pins how often a failing page
// is asked for. The page loop retries three times. With the HTTP client's own
// three retries on top, a 502 or a 503 would be sent 16 times.
func TestManagedPostgresPagedListsRetryInOnePlace(t *testing.T) {
	lists := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "roles", run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			return err
		}},
		{name: "role_members", run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoleMembers(context.Background(), "mpg-123", "analytics")
			return err
		}},
	}

	for _, list := range lists {
		for _, status := range []int{http.StatusBadGateway, http.StatusServiceUnavailable} {
			t.Run(list.name+"/"+strconv.Itoa(status), func(t *testing.T) {
				steps := []step{{body: `{"data":[{"name":"a"}],"next_cursor":"page-2"}`}}
				for range 20 {
					steps = append(steps, step{statusCode: status, body: `{"error":"try again"}`})
				}
				transport := &scriptedTripper{steps: steps}

				err := list.run(newTestFlapsClient(t, transport))
				var ferr *FlapsError
				if !errors.As(err, &ferr) || ferr.ResponseStatusCode != status {
					t.Fatalf("request error = %v, want a %d FlapsError", err, status)
				}
				// Page 1, then page 2 once and three retries.
				if got := transport.callCount(); got != 5 {
					t.Fatalf("request count = %d, want 5", got)
				}
			})
		}
	}
}

// TestManagedPostgresPagedListsRetryNetworkErrors covers the errors that come
// with no answer from the API. A page is asked for again as often as any other
// GET is, and the pages already read are kept.
func TestManagedPostgresPagedListsRetryNetworkErrors(t *testing.T) {
	missing := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{
		Name: "api.machines.dev", Err: "no such host", IsNotFound: true,
	}}
	temporary := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{
		Name: "api.machines.dev", Err: "i/o timeout", IsTimeout: true, IsTemporary: true,
	}}
	lists := []struct {
		name string
		run  func(*Client) ([]string, error)
	}{
		{name: "roles", run: func(client *Client) ([]string, error) {
			list, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			var names []string
			for _, role := range list.Roles {
				names = append(names, role.Name)
			}

			return names, err
		}},
		{name: "role_members", run: func(client *Client) ([]string, error) {
			members, err := client.ListManagedPostgresRoleMembers(context.Background(), "mpg-123", "analytics")
			var names []string
			for _, member := range members {
				names = append(names, member.Name)
			}

			return names, err
		}},
	}
	page1 := step{body: `{"data":[{"name":"a"}],"next_cursor":"page-2"}`}
	page2 := step{body: `{"data":[{"name":"b"}]}`}
	tests := []struct {
		name    string
		steps   []step
		wantErr error
	}{
		{name: "missing_host_first_page", steps: []step{{err: missing}, page1, page2}},
		{name: "missing_host_later_page", steps: []step{page1, {err: missing}, page2}},
		{name: "missing_host_persists", steps: []step{page1, {err: missing}, {err: missing}}, wantErr: missing},
		{name: "temporary_first_page", steps: []step{{err: temporary}, page1, page2}},
		{name: "temporary_later_page", steps: []step{page1, {err: temporary}, page2}},
		{name: "temporary_persists", steps: []step{page1, {err: temporary}, {err: temporary}, {err: temporary}, {err: temporary}}, wantErr: temporary},
	}

	for _, list := range lists {
		for _, tc := range tests {
			t.Run(list.name+"/"+tc.name, func(t *testing.T) {
				// Only the real API host is dialed again after a missing name.
				t.Setenv("FLY_FLAPS_BASE_URL", "")
				transport := &scriptedTripper{steps: tc.steps}
				client, err := NewWithOptions(context.Background(), NewClientOpts{Transport: transport})
				if err != nil {
					t.Fatalf("NewWithOptions: %v", err)
				}

				names, err := list.run(client)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("request error = %v, want %v", err, tc.wantErr)
				}
				if tc.wantErr == nil && !slices.Equal(names, []string{"a", "b"}) {
					t.Fatalf("names = %q, want a, b", names)
				}
				if got, want := transport.callCount(), len(tc.steps); got != want {
					t.Fatalf("request count = %d, want %d", got, want)
				}
			})
		}
	}
}

func TestListManagedPostgresRoleMembersRetriesFailedPage(t *testing.T) {
	transport := &listAppsRoundTripper{
		bodies: []string{
			`{"data":[{"name":"alice"}],"next_cursor":"page-2"}`,
			`{"error":"try again"}`,
			`{"data":[{"name":"bob"}]}`,
		},
		statuses: []int{0, http.StatusInternalServerError},
	}
	client := newTestFlapsClient(t, transport)

	members, err := client.ListManagedPostgresRoleMembers(context.Background(), "mpg-123", "analytics")
	if err != nil {
		t.Fatalf("ListManagedPostgresRoleMembers() error = %v", err)
	}
	if len(members) != 2 || members[0].Name != "alice" || members[1].Name != "bob" {
		t.Fatalf("members = %#v, want alice, bob", members)
	}
	if len(transport.requests) != 3 {
		t.Fatalf("request count = %d, want 3", len(transport.requests))
	}
	retried := transport.requests[2].URL.Query()
	if retried.Get("cursor") != "page-2" || retried.Get("role") != "analytics" {
		t.Fatalf("retried request query = %q, want cursor page-2 and role analytics", transport.requests[2].URL.RawQuery)
	}
}

func TestListManagedPostgresRoleMembersStopsWhenCanceledBetweenPages(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			fmt.Fprint(w, `{"data":[{"name":"alice"}],"next_cursor":"page-2"}`)
			return
		}
		// The client asks for page 2 only after it has read page 1. Cancel
		// now, and answer only once the client has dropped the request.
		cancel()
		<-r.Context().Done()
	}))
	defer server.Close()

	t.Setenv("FLY_FLAPS_BASE_URL", server.URL)
	client, err := NewWithOptions(context.Background(), NewClientOpts{})
	if err != nil {
		t.Fatalf("NewWithOptions: %v", err)
	}

	members, err := client.ListManagedPostgresRoleMembers(ctx, "mpg-123", "analytics")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ListManagedPostgresRoleMembers() error = %v, want context.Canceled", err)
	}
	if members != nil {
		t.Fatalf("members = %#v, want nil", members)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("server saw %d requests, want 2", got)
	}
}

func TestListManagedPostgresRolesReportsRoleCreation(t *testing.T) {
	tests := []struct {
		name   string
		bodies []string
		want   bool
	}{
		{name: "enabled", bodies: []string{`{"data":[{"name":"a","member_count":1}],"role_creation_enabled":true}`}, want: true},
		{name: "disabled", bodies: []string{`{"data":[],"role_creation_enabled":false}`}},
		// An API that predates the field says nothing, which reads as off.
		{name: "absent", bodies: []string{`{"data":[{"name":"a","member_count":1}]}`}},
		// Every page carries the field. The last one read is the newest.
		{name: "last_page_wins", bodies: []string{
			`{"data":[{"name":"a","member_count":1}],"next_cursor":"page-2","role_creation_enabled":false}`,
			`{"data":[{"name":"b","member_count":0}],"role_creation_enabled":true}`,
		}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newTestFlapsClient(t, &listAppsRoundTripper{bodies: tt.bodies})

			list, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			if err != nil {
				t.Fatalf("ListManagedPostgresRoles() error = %v", err)
			}
			if list.RoleCreationEnabled != tt.want {
				t.Fatalf("RoleCreationEnabled = %v, want %v", list.RoleCreationEnabled, tt.want)
			}
			if list.Roles == nil {
				t.Fatal("Roles = nil, want a non-nil slice")
			}
		})
	}
}

func TestListManagedPostgresUsersWithSupport(t *testing.T) {
	const users = `"data":[{"username":"alice","role":"custom","roles":["analytics"],"databases_limited":true,"databases":["app"]}]`

	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "supported", body: `{` + users + `,"custom_users_supported":true}`, want: true},
		{name: "not_supported", body: `{` + users + `,"custom_users_supported":false}`},
		// An API that predates the field says nothing, which reads as no.
		{name: "absent", body: `{` + users + `}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: tt.body}
			client := newTestFlapsClient(t, transport)

			list, err := client.ListManagedPostgresUsersWithSupport(context.Background(), "mpg-123")
			if err != nil {
				t.Fatalf("ListManagedPostgresUsersWithSupport() error = %v", err)
			}
			if list.CustomUsersSupported != tt.want {
				t.Fatalf("CustomUsersSupported = %v, want %v", list.CustomUsersSupported, tt.want)
			}
			if len(list.Users) != 1 || list.Users[0].Username != "alice" || !list.Users[0].DatabasesLimited {
				t.Fatalf("Users = %#v, want alice, limited", list.Users)
			}
			if got, want := transport.req.Method+" "+transport.req.URL.RequestURI(), "GET /v1/postgres/mpg-123/users"; got != want {
				t.Fatalf("request = %q, want %q", got, want)
			}
			if got, want := actionFromContext(transport.req.Context()), managedPostgresUserList; got != want {
				t.Fatalf("request action = %q, want %q", got, want)
			}

			// The older call reads the same answer and returns only the users.
			users, err := client.ListManagedPostgresUsers(context.Background(), "mpg-123")
			if err != nil || len(users) != 1 || users[0].Username != "alice" {
				t.Fatalf("ListManagedPostgresUsers() = %#v, %v, want alice", users, err)
			}
		})
	}
}

func TestManagedPostgresRoleAndAccessWrites(t *testing.T) {
	schema, empty := "my/schema", ""

	tests := []struct {
		name       string
		statusCode int
		respBody   string
		run        func(*Client) error
		wantMethod string
		wantURI    string
		wantBody   string
		wantAction flapsAction
	}{
		{
			name: "create_role", statusCode: http.StatusCreated, respBody: `{"data":{"name":"analytics","member_count":0}}`,
			run: func(client *Client) error {
				role, err := client.CreateManagedPostgresRole(context.Background(), "mpg-123", "analytics")
				if err == nil && (role != ManagedPostgresRole{Name: "analytics"}) {
					return fmt.Errorf("role = %#v, want analytics with no members", role)
				}

				return err
			},
			wantMethod: http.MethodPost, wantURI: "/v1/postgres/mpg-123/roles", wantBody: `{"name":"analytics"}`, wantAction: managedPostgresRoleCreate,
		},
		{
			// A role made with SQL can hold any character. It goes in the
			// query, where "+" must be sent as %2B and "/" can't end the path.
			name: "delete_role", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.DeleteManagedPostgresRole(context.Background(), "mpg-123", "Team B+/..")
			},
			wantMethod: http.MethodDelete, wantURI: "/v1/postgres/mpg-123/roles?role=Team+B%2B%2F..", wantAction: managedPostgresRoleDelete,
		},
		{
			name: "add_member", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.AddManagedPostgresRoleMember(context.Background(), "mpg-123", "Team B", "alice")
			},
			wantMethod: http.MethodPost, wantURI: "/v1/postgres/mpg-123/roles/members", wantBody: `{"role":"Team B","member":"alice"}`, wantAction: managedPostgresRoleMemberAdd,
		},
		{
			name: "remove_member", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.RemoveManagedPostgresRoleMember(context.Background(), "mpg-123", "Team B", "a+b")
			},
			wantMethod: http.MethodDelete, wantURI: "/v1/postgres/mpg-123/roles/members?member=a%2Bb&role=Team+B", wantAction: managedPostgresRoleMemberRemove,
		},
		{
			name: "set_access_to_schema", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.SetManagedPostgresAccess(context.Background(), "mpg-123", SetManagedPostgresAccessRequest{Grantee: "analytics", Database: "app", Schema: &schema, Level: ManagedPostgresAccessLevelRead})
			},
			wantMethod: http.MethodPut, wantURI: "/v1/postgres/mpg-123/access", wantBody: `{"grantee":"analytics","database":"app","schema":"my/schema","level":"read"}`, wantAction: managedPostgresAccessSet,
		},
		{
			// No schema key means the whole database.
			name: "set_access_to_database", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.SetManagedPostgresAccess(context.Background(), "mpg-123", SetManagedPostgresAccessRequest{Grantee: "analytics", Database: "app", Level: ManagedPostgresAccessLevelReadWrite})
			},
			wantMethod: http.MethodPut, wantURI: "/v1/postgres/mpg-123/access", wantBody: `{"grantee":"analytics","database":"app","level":"read_write"}`, wantAction: managedPostgresAccessSet,
		},
		{
			// An empty schema is sent so the API rejects it, instead of
			// reading a missing key as the whole database.
			name: "set_access_sends_empty_schema", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.SetManagedPostgresAccess(context.Background(), "mpg-123", SetManagedPostgresAccessRequest{Grantee: "analytics", Database: "app", Schema: &empty, Level: ManagedPostgresAccessLevelRead})
			},
			wantMethod: http.MethodPut, wantURI: "/v1/postgres/mpg-123/access", wantBody: `{"grantee":"analytics","database":"app","schema":"","level":"read"}`, wantAction: managedPostgresAccessSet,
		},
		{
			name: "remove_access_to_schema", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.RemoveManagedPostgresAccess(context.Background(), "mpg-123", "a+b", "app", &schema)
			},
			wantMethod: http.MethodDelete, wantURI: "/v1/postgres/mpg-123/access?database=app&grantee=a%2Bb&schema=my%2Fschema", wantAction: managedPostgresAccessRemove,
		},
		{
			name: "remove_access_to_database", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.RemoveManagedPostgresAccess(context.Background(), "mpg-123", "analytics", "app", nil)
			},
			wantMethod: http.MethodDelete, wantURI: "/v1/postgres/mpg-123/access?database=app&grantee=analytics", wantAction: managedPostgresAccessRemove,
		},
		{
			name: "remove_access_sends_empty_schema", statusCode: http.StatusNoContent,
			run: func(client *Client) error {
				return client.RemoveManagedPostgresAccess(context.Background(), "mpg-123", "analytics", "app", &empty)
			},
			wantMethod: http.MethodDelete, wantURI: "/v1/postgres/mpg-123/access?database=app&grantee=analytics&schema=", wantAction: managedPostgresAccessRemove,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: tt.statusCode, body: tt.respBody}

			if err := tt.run(newTestFlapsClient(t, transport)); err != nil {
				t.Fatalf("request error = %v", err)
			}
			if got := transport.req.Method; got != tt.wantMethod {
				t.Fatalf("request method = %q, want %q", got, tt.wantMethod)
			}
			if got := transport.req.URL.RequestURI(); got != tt.wantURI {
				t.Fatalf("request URI = %q, want %q", got, tt.wantURI)
			}
			if got := actionFromContext(transport.req.Context()); got != tt.wantAction {
				t.Fatalf("request action = %q, want %q", got, tt.wantAction)
			}
			var body []byte
			if transport.req.Body != nil {
				var err error
				if body, err = io.ReadAll(transport.req.Body); err != nil {
					t.Fatalf("read request body: %v", err)
				}
			}
			if got := strings.TrimSpace(string(body)); got != tt.wantBody {
				t.Fatalf("request body = %s, want %s", got, tt.wantBody)
			}
		})
	}
}

func TestListManagedPostgresAccess(t *testing.T) {
	transport := &managedPostgresRoundTripper{
		statusCode: http.StatusOK,
		body: `{"data":[{"database":"app","schema":null,"level":"read"},` +
			`{"database":"billing","schema":"reports","level":"read_write"},` +
			`{"database":"billing","schema":"x","level":null}]}`,
	}
	client := newTestFlapsClient(t, transport)

	access, err := client.ListManagedPostgresAccess(context.Background(), "mpg-123", "Team B+")
	if err != nil {
		t.Fatalf("ListManagedPostgresAccess() error = %v", err)
	}
	if got, want := transport.req.Method+" "+transport.req.URL.RequestURI(), "GET /v1/postgres/mpg-123/access?grantee=Team+B%2B"; got != want {
		t.Fatalf("request = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresAccessList; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	if len(access) != 3 {
		t.Fatalf("access = %#v, want 3 entries", access)
	}
	if access[0].Database != "app" || access[0].Schema != nil || access[0].Level != ManagedPostgresAccessLevelRead {
		t.Fatalf("access[0] = %#v, want read on all of app", access[0])
	}
	if access[1].Schema == nil || *access[1].Schema != "reports" || access[1].Level != ManagedPostgresAccessLevelReadWrite {
		t.Fatalf("access[1] = %#v, want read_write on schema reports", access[1])
	}
	// A level this version does not know arrives as null.
	if access[2].Level != "" {
		t.Fatalf("access[2].Level = %q, want empty", access[2].Level)
	}

	for _, body := range []string{`{"data":[]}`, `{"data":null}`} {
		empty, err := newTestFlapsClient(t, &managedPostgresRoundTripper{statusCode: http.StatusOK, body: body}).
			ListManagedPostgresAccess(context.Background(), "mpg-123", "analytics")
		if err != nil || empty == nil || len(empty) != 0 {
			t.Fatalf("ListManagedPostgresAccess() with %s = %#v, %v, want an empty non-nil slice", body, empty, err)
		}
	}
}

// TestManagedPostgresRoleAndAccessErrors covers the answers a caller has to
// tell apart on the new calls: a waking cluster, a deleted one, and a refusal.
func TestManagedPostgresRoleAndAccessErrors(t *testing.T) {
	calls := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "create_role", run: func(client *Client) error {
			_, err := client.CreateManagedPostgresRole(context.Background(), "mpg-123", "analytics")
			return err
		}},
		{name: "delete_role", run: func(client *Client) error {
			return client.DeleteManagedPostgresRole(context.Background(), "mpg-123", "analytics")
		}},
		{name: "add_member", run: func(client *Client) error {
			return client.AddManagedPostgresRoleMember(context.Background(), "mpg-123", "analytics", "alice")
		}},
		{name: "remove_member", run: func(client *Client) error {
			return client.RemoveManagedPostgresRoleMember(context.Background(), "mpg-123", "analytics", "alice")
		}},
		{name: "list_access", run: func(client *Client) error {
			_, err := client.ListManagedPostgresAccess(context.Background(), "mpg-123", "analytics")
			return err
		}},
		{name: "set_access", run: func(client *Client) error {
			return client.SetManagedPostgresAccess(context.Background(), "mpg-123", SetManagedPostgresAccessRequest{Grantee: "analytics", Database: "app", Level: ManagedPostgresAccessLevelRead})
		}},
		{name: "remove_access", run: func(client *Client) error {
			return client.RemoveManagedPostgresAccess(context.Background(), "mpg-123", "analytics", "app", nil)
		}},
		{name: "set_databases", run: func(client *Client) error {
			return client.SetManagedPostgresUserDatabases(context.Background(), "mpg-123", "analytics", SetManagedPostgresUserDatabasesRequest{})
		}},
		{name: "roles", run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoles(context.Background(), "mpg-123")
			return err
		}},
		{name: "role_members", run: func(client *Client) error {
			_, err := client.ListManagedPostgresRoleMembers(context.Background(), "mpg-123", "analytics")
			return err
		}},
	}

	for _, call := range calls {
		t.Run(call.name+"/waking", func(t *testing.T) {
			transport := &scriptedTripper{steps: []step{
				{statusCode: http.StatusConflict, body: `{"status":"cluster_waking","error":"The cluster is waking up. Please retry shortly."}`},
				{statusCode: http.StatusNoContent},
			}}

			err := call.run(newTestFlapsClient(t, transport))
			var ferr *FlapsError
			if !errors.As(err, &ferr) || ferr.ResponseStatusCode != http.StatusConflict {
				t.Fatalf("request error = %v, want a 409 FlapsError", err)
			}
			if code := GetErrorStatusCode(err); code == nil || *code != "cluster_waking" {
				t.Fatalf("status code = %v, want cluster_waking", code)
			}
			// A 409 is the caller's to retry, after the Retry-After delay.
			if got := transport.callCount(); got != 1 {
				t.Fatalf("request count = %d, want 1", got)
			}
		})
		t.Run(call.name+"/deleted", func(t *testing.T) {
			transport := &scriptedTripper{steps: []step{
				{statusCode: http.StatusGone, body: `{"error":"This cluster has been deleted"}`},
				{statusCode: http.StatusNoContent},
			}}

			err := call.run(newTestFlapsClient(t, transport))
			if !errors.Is(err, ErrFlapsGone) {
				t.Fatalf("request error = %v, want ErrFlapsGone", err)
			}
			if !strings.HasSuffix(err.Error(), ": This cluster has been deleted") {
				t.Fatalf("request error = %q, want the API's message", err)
			}
			if got := transport.callCount(); got != 1 {
				t.Fatalf("request count = %d, want 1", got)
			}
		})
	}
}

// TestManagedPostgresUserCallsRefuseNamesTheRouterRewrites covers user names
// the API's router cleans out of the path. The redirect that follows turns
// the call into a GET of another resource, which succeeds.
func TestManagedPostgresUserCallsRefuseNamesTheRouterRewrites(t *testing.T) {
	calls := []struct {
		name string
		run  func(*Client, string) error
	}{
		{name: "credentials", run: func(client *Client, username string) error {
			_, err := client.GetManagedPostgresUserCredentials(context.Background(), "mpg-123", username)
			return err
		}},
		{name: "update", run: func(client *Client, username string) error {
			return client.UpdateManagedPostgresUserRole(context.Background(), "mpg-123", username, UpdateManagedPostgresUserRoleRequest{Role: "reader"})
		}},
		{name: "rotate", run: func(client *Client, username string) error {
			_, err := client.RotateManagedPostgresUserPassword(context.Background(), "mpg-123", username, RotateManagedPostgresUserPasswordRequest{})
			return err
		}},
		{name: "delete", run: func(client *Client, username string) error {
			return client.DeleteManagedPostgresUser(context.Background(), "mpg-123", username)
		}},
		{name: "set_databases", run: func(client *Client, username string) error {
			return client.SetManagedPostgresUserDatabases(context.Background(), "mpg-123", username, SetManagedPostgresUserDatabasesRequest{})
		}},
	}

	for _, call := range calls {
		for _, username := range []string{"", ".", "..", "a/..", "../databases", "a/b"} {
			t.Run(call.name+"/"+strconv.Quote(username), func(t *testing.T) {
				transport := &scriptedTripper{steps: []step{{body: `{"data":{}}`}}}

				err := call.run(newTestFlapsClient(t, transport), username)
				if err == nil || !strings.Contains(err.Error(), "invalid Managed Postgres username "+strconv.Quote(username)) {
					t.Fatalf("request error = %v, want an invalid username error", err)
				}
				if got := transport.callCount(); got != 0 {
					t.Fatalf("request count = %d, want 0", got)
				}
			})
		}
		// A name that only contains dots, or holds other odd characters, is a
		// path segment like any other.
		t.Run(call.name+"/ordinary", func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{"data":{}}`}

			if err := call.run(newTestFlapsClient(t, transport), "a..b"); err != nil {
				t.Fatalf("request error = %v", err)
			}
			if !strings.HasPrefix(transport.req.URL.Path, "/v1/postgres/mpg-123/users/a..b") {
				t.Fatalf("request path = %q, want the user a..b", transport.req.URL.Path)
			}
		})
	}
}

const managedPostgresMaintenanceWindowBody = `{"data":{"day":"sunday","start_hour":1,"duration_hours":3,"timezone":"America/New_York"}}`

func TestGetManagedPostgresMaintenanceWindow(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: managedPostgresMaintenanceWindowBody}
	client := newTestFlapsClient(t, transport)

	window, err := client.GetManagedPostgresMaintenanceWindow(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("GetManagedPostgresMaintenanceWindow() error = %v", err)
	}
	if got, want := transport.req.Method, http.MethodGet; got != want {
		t.Fatalf("request method = %q, want %q", got, want)
	}
	if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/maintenance_window"; got != want {
		t.Fatalf("request URI = %q, want %q", got, want)
	}
	if got, want := actionFromContext(transport.req.Context()), managedPostgresMaintenanceWindowGet; got != want {
		t.Fatalf("request action = %q, want %q", got, want)
	}
	if transport.req.Body != nil {
		t.Fatalf("request body is non-nil")
	}
	want := ManagedPostgresMaintenanceWindow{Day: "sunday", StartHour: 1, DurationHours: 3, Timezone: "America/New_York"}
	if window == nil || *window != want {
		t.Fatalf("window = %+v, want %+v", window, want)
	}
}

func TestGetManagedPostgresMaintenanceWindowWithoutWindow(t *testing.T) {
	transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: `{"data":null}`}
	client := newTestFlapsClient(t, transport)

	window, err := client.GetManagedPostgresMaintenanceWindow(context.Background(), "mpg-123")
	if err != nil {
		t.Fatalf("GetManagedPostgresMaintenanceWindow() error = %v", err)
	}
	if window != nil {
		t.Fatalf("window = %+v, want nil", *window)
	}
}

func TestUpdateManagedPostgresMaintenanceWindow(t *testing.T) {
	day := "monday"
	startHour := 0
	durationHours := 4

	tests := []struct {
		name     string
		req      UpdateManagedPostgresMaintenanceWindowRequest
		wantBody map[string]any
	}{
		{
			name: "all_fields",
			req: UpdateManagedPostgresMaintenanceWindowRequest{
				Day:           &day,
				StartHour:     &startHour,
				DurationHours: &durationHours,
			},
			wantBody: map[string]any{"day": "monday", "start_hour": float64(0), "duration_hours": float64(4)},
		},
		{
			name:     "start_hour_midnight_only",
			req:      UpdateManagedPostgresMaintenanceWindowRequest{StartHour: &startHour},
			wantBody: map[string]any{"start_hour": float64(0)},
		},
		{
			name:     "day_only",
			req:      UpdateManagedPostgresMaintenanceWindowRequest{Day: &day},
			wantBody: map[string]any{"day": "monday"},
		},
		{
			name:     "empty",
			req:      UpdateManagedPostgresMaintenanceWindowRequest{},
			wantBody: map[string]any{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{
				statusCode: http.StatusOK,
				body:       `{"data":{"day":"monday","start_hour":0,"duration_hours":4,"timezone":"UTC"}}`,
			}
			client := newTestFlapsClient(t, transport)

			window, err := client.UpdateManagedPostgresMaintenanceWindow(context.Background(), "mpg-123", test.req)
			if err != nil {
				t.Fatalf("UpdateManagedPostgresMaintenanceWindow() error = %v", err)
			}
			if got, want := transport.req.Method, http.MethodPatch; got != want {
				t.Fatalf("request method = %q, want %q", got, want)
			}
			if got, want := transport.req.URL.RequestURI(), "/v1/postgres/mpg-123/maintenance_window"; got != want {
				t.Fatalf("request URI = %q, want %q", got, want)
			}
			if got, want := actionFromContext(transport.req.Context()), managedPostgresMaintenanceWindowUpdate; got != want {
				t.Fatalf("request action = %q, want %q", got, want)
			}
			body, err := io.ReadAll(transport.req.Body)
			if err != nil {
				t.Fatalf("read request body: %v", err)
			}
			var sent map[string]any
			if err := json.Unmarshal(body, &sent); err != nil {
				t.Fatalf("decode request body %q: %v", string(body), err)
			}
			if !maps.Equal(sent, test.wantBody) {
				t.Fatalf("request body = %s, want %v", body, test.wantBody)
			}
			want := ManagedPostgresMaintenanceWindow{Day: "monday", StartHour: 0, DurationHours: 4, Timezone: "UTC"}
			if window == nil || *window != want {
				t.Fatalf("window = %+v, want %+v", window, want)
			}
		})
	}
}

func TestManagedPostgresMaintenanceWindowPreservesEscapedPath(t *testing.T) {
	operations := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "get", run: func(client *Client) error {
			_, err := client.GetManagedPostgresMaintenanceWindow(context.Background(), "a/../b?c")
			return err
		}},
		{name: "update", run: func(client *Client) error {
			_, err := client.UpdateManagedPostgresMaintenanceWindow(context.Background(), "a/../b?c", UpdateManagedPostgresMaintenanceWindowRequest{})
			return err
		}},
	}

	for _, operation := range operations {
		t.Run(operation.name, func(t *testing.T) {
			transport := &managedPostgresRoundTripper{statusCode: http.StatusOK, body: managedPostgresMaintenanceWindowBody}
			if err := operation.run(newTestFlapsClient(t, transport)); err != nil {
				t.Fatalf("operation error = %v", err)
			}
			if got, want := transport.req.URL.RequestURI(), "/v1/postgres/a%2F..%2Fb%3Fc/maintenance_window"; got != want {
				t.Fatalf("request URI = %q, want %q", got, want)
			}
		})
	}
}

func TestManagedPostgresMaintenanceWindowClassifiesErrors(t *testing.T) {
	operations := []struct {
		name string
		run  func(*Client) error
	}{
		{name: "get", run: func(client *Client) error {
			_, err := client.GetManagedPostgresMaintenanceWindow(context.Background(), "mpg-123")
			return err
		}},
		{name: "update", run: func(client *Client) error {
			startHour := 25
			_, err := client.UpdateManagedPostgresMaintenanceWindow(context.Background(), "mpg-123", UpdateManagedPostgresMaintenanceWindowRequest{StartHour: &startHour})
			return err
		}},
	}
	statuses := []struct {
		statusCode int
		sentinel   error
	}{
		{statusCode: http.StatusNotFound, sentinel: ErrFlapsNotFound},
		{statusCode: http.StatusGone, sentinel: ErrFlapsGone},
		{statusCode: http.StatusConflict},
		{statusCode: http.StatusUnprocessableEntity},
	}

	for _, operation := range operations {
		for _, status := range statuses {
			t.Run(operation.name+"_"+http.StatusText(status.statusCode), func(t *testing.T) {
				transport := &managedPostgresRoundTripper{statusCode: status.statusCode, body: `{"error":"nope"}`}
				err := operation.run(newTestFlapsClient(t, transport))
				if status.sentinel != nil && !errors.Is(err, status.sentinel) {
					t.Fatalf("request error = %v, want %v", err, status.sentinel)
				}
				var flapsErr *FlapsError
				if !errors.As(err, &flapsErr) {
					t.Fatalf("request error = %v, want wrapped FlapsError", err)
				}
				if got, want := flapsErr.ResponseStatusCode, status.statusCode; got != want {
					t.Fatalf("response status = %d, want %d", got, want)
				}
				if got, want := flapsErr.ResponseBody, []byte(`{"error":"nope"}`); string(got) != string(want) {
					t.Fatalf("response body = %q, want %q", got, want)
				}
			})
		}
	}
}

func TestManagedPostgresMaintenanceWindowActions(t *testing.T) {
	actions := map[flapsAction]string{
		managedPostgresMaintenanceWindowGet:    "managedPostgresMaintenanceWindowGet",
		managedPostgresMaintenanceWindowUpdate: "managedPostgresMaintenanceWindowUpdate",
	}
	for action, want := range actions {
		if got := action.String(); got != want {
			t.Errorf("action string = %q, want %q", got, want)
		}
	}
}
