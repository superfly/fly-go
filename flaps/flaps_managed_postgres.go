package flaps

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	fly "github.com/superfly/fly-go"
	"github.com/superfly/fly-go/internal/httpretry"
)

type ManagedPostgresEndpoint struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type ManagedPostgresEndpoints struct {
	Primary struct {
		Direct ManagedPostgresEndpoint `json:"direct"`
		Pooler ManagedPostgresEndpoint `json:"pooler"`
	} `json:"primary"`
}

type ManagedPostgresOrganization struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

type ManagedPostgresAttachedApp struct {
	Name string `json:"name"`
}

// Statuses a Managed Postgres cluster reports while provisioning. The API
// documents "failed" as the terminal failure status; "error" is declared too
// because the service behind it reports that spelling for the same state.
const (
	ManagedPostgresStatusReady  = "ready"
	ManagedPostgresStatusFailed = "failed"
	ManagedPostgresStatusError  = "error"
)

// ManagedPostgresCluster is the public projection of a Managed Postgres
// cluster returned by create/show.
type ManagedPostgresCluster struct {
	ID                      string                       `json:"id"`
	Name                    string                       `json:"name"`
	Status                  string                       `json:"status"`
	Region                  string                       `json:"region"`
	Plan                    string                       `json:"plan"`
	DiskSizeGB              int                          `json:"disk_size_gb"`
	StorageUsedBytes        *int64                       `json:"storage_used_bytes"`
	StorageProvisionedBytes *int64                       `json:"storage_provisioned_bytes"`
	CPUs                    int                          `json:"cpus"`
	CPUKind                 string                       `json:"cpu_kind"`
	MemoryMB                int                          `json:"memory_mb"`
	Replicas                int                          `json:"replicas"`
	PGMajorVersion          string                       `json:"pg_major_version"`
	PostGISEnabled          bool                         `json:"postgis_enabled"`
	Endpoints               ManagedPostgresEndpoints     `json:"endpoints"`
	Organization            ManagedPostgresOrganization  `json:"organization"`
	CreatedAt               string                       `json:"created_at"`
	AttachedApps            []ManagedPostgresAttachedApp `json:"attached_apps"`
}

// ManagedPostgresClusterSummary is the public projection returned by
// GET /v1/postgres.
type ManagedPostgresClusterSummary struct {
	ID           string                       `json:"id"`
	Name         string                       `json:"name"`
	Status       string                       `json:"status"`
	Region       string                       `json:"region"`
	Plan         string                       `json:"plan"`
	CreatedAt    string                       `json:"created_at"`
	DeletedAt    string                       `json:"deleted_at"`
	AttachedApps []ManagedPostgresAttachedApp `json:"attached_apps"`
}

// CreateManagedPostgresClusterRequest is the body for POST /v1/postgres.
type CreateManagedPostgresClusterRequest struct {
	OrgSlug        string `json:"org_slug"`
	Name           string `json:"name,omitempty"`
	Region         string `json:"region"`
	Plan           string `json:"plan"`
	DiskSizeGB     int    `json:"disk_size_gb,omitempty"`
	PGMajorVersion string `json:"pg_major_version,omitempty"`
	PostGISEnabled bool   `json:"postgis_enabled"`
}

// ListManagedPostgresClustersRequest contains the query parameters for
// GET /v1/postgres.
type ListManagedPostgresClustersRequest struct {
	OrgSlug        string
	IncludeDeleted bool
}

// ManagedPostgresUserCredentials is the response from
// GET /v1/postgres/:id/users/:username/credentials.
type ManagedPostgresUserCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// ManagedPostgresUserRole is a role assigned to a Managed Postgres user.
type ManagedPostgresUserRole string

// Roles the API accepts when creating or updating a Managed Postgres user.
const (
	ManagedPostgresUserRoleSchemaAdmin ManagedPostgresUserRole = "schema_admin"
	ManagedPostgresUserRoleWriter      ManagedPostgresUserRole = "writer"
	ManagedPostgresUserRoleReader      ManagedPostgresUserRole = "reader"
	// ManagedPostgresUserRoleCustom grants nothing by itself. Give the user
	// access with SetManagedPostgresAccess, with SQL, or by making it a
	// member of a ManagedPostgresRole. Only users with this role can be
	// limited to databases.
	ManagedPostgresUserRoleCustom ManagedPostgresUserRole = "custom"
)

// ManagedPostgresUser is the public projection of a user within a Managed
// Postgres cluster.
type ManagedPostgresUser struct {
	Username string                  `json:"username"`
	Role     ManagedPostgresUserRole `json:"role"`
	// Roles lists the roles, as in ManagedPostgresRole, that the user is a
	// direct member of, sorted by name in byte order. It is nil when the
	// cluster doesn't report them yet, and empty when the user is in none.
	Roles []string `json:"roles"`
	// DatabasesLimited is false when the user can reach every database,
	// including ones created later. Clusters that can't limit users report
	// false. For a user with no built-in role, false says nothing about its
	// access, which comes from its grants.
	DatabasesLimited bool `json:"databases_limited"`
	// Databases lists the databases a limited user can reach, sorted by
	// name. It is empty when DatabasesLimited is false.
	Databases []string `json:"databases"`
}

// CreateManagedPostgresUserRequest is the body for
// POST /v1/postgres/:id/users.
type CreateManagedPostgresUserRequest struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	// Databases limits a custom user to these databases. Leave it nil to
	// give the user every database, including ones created later. A non-nil
	// empty list is sent as is, and the API rejects it.
	Databases []string `json:"databases,omitzero"`
}

// UpdateManagedPostgresUserRoleRequest is the body for
// PATCH /v1/postgres/:id/users/:username.
type UpdateManagedPostgresUserRoleRequest struct {
	Role string `json:"role"`
}

// RotateManagedPostgresUserPasswordRequest is the body for
// POST /v1/postgres/:id/users/:username/rotate_password.
type RotateManagedPostgresUserPasswordRequest struct {
	KillSessions bool `json:"kill_sessions,omitempty"`
}

// SetManagedPostgresUserDatabasesRequest is the body for
// PUT /v1/postgres/:id/users/:username/databases. It replaces the user's
// whole database list.
type SetManagedPostgresUserDatabasesRequest struct {
	// DatabasesLimited false gives the user every database, including ones
	// created later. Databases must then be empty.
	DatabasesLimited bool `json:"databases_limited"`
	// Databases is the full list a limited user can reach. It is required
	// when DatabasesLimited is true. Nil is left out; a non-nil empty list
	// is sent as is, and the API rejects it for a limited user.
	Databases []string `json:"databases,omitzero"`
}

// ManagedPostgresUserList is a cluster's users, and whether the cluster
// supports custom users.
type ManagedPostgresUserList struct {
	Users []ManagedPostgresUser
	// CustomUsersSupported is true when custom users and database limits
	// work on the cluster. While it is false, creating a custom user,
	// changing a user to custom and SetManagedPostgresUserDatabases fail
	// with an error that IsMaintenanceRequiredError matches.
	CustomUsersSupported bool
}

// ManagedPostgresRole is a role without login, created with
// CreateManagedPostgresRole or with SQL, that users and other roles can be
// members of. The built-in schema_admin, writer and reader roles are not
// among them.
type ManagedPostgresRole struct {
	Name        string `json:"name"`
	MemberCount int    `json:"member_count"`
}

// ManagedPostgresRoleList is a cluster's roles, and whether more can be
// created on the cluster.
type ManagedPostgresRoleList struct {
	// Roles is sorted by name in byte order. It is empty, not nil, when the
	// cluster has none.
	Roles []ManagedPostgresRole
	// RoleCreationEnabled is true when CreateManagedPostgresRole and
	// AddManagedPostgresRoleMember work on the cluster. While it is false
	// they fail with an error that IsMaintenanceRequiredError matches.
	// The rest works either way, on roles the cluster's admins manage.
	RoleCreationEnabled bool
}

// managedPostgresRoleCreateRequest is the body for
// POST /v1/postgres/:id/roles.
type managedPostgresRoleCreateRequest struct {
	Name string `json:"name"`
}

// managedPostgresRoleMemberRequest is the body for
// POST /v1/postgres/:id/roles/members.
type managedPostgresRoleMemberRequest struct {
	Role   string `json:"role"`
	Member string `json:"member"`
}

// ManagedPostgresAccessLevel is what a grantee may do with the tables and
// sequences that schema_admin owns in a database or a schema.
type ManagedPostgresAccessLevel string

const (
	// ManagedPostgresAccessLevelRead is SELECT on tables and sequences.
	ManagedPostgresAccessLevelRead ManagedPostgresAccessLevel = "read"
	// ManagedPostgresAccessLevelReadWrite adds INSERT, UPDATE and DELETE on
	// tables, and USAGE and UPDATE on sequences.
	ManagedPostgresAccessLevelReadWrite ManagedPostgresAccessLevel = "read_write"
)

// ManagedPostgresAccess is the access a custom user or a role has to one
// database, or to one schema of it. It covers only the tables and sequences
// that schema_admin owns, including ones created later, and none that other
// roles own.
type ManagedPostgresAccess struct {
	Database string `json:"database"`
	// Schema is nil when the access is to the whole database.
	Schema *string `json:"schema"`
	// Level is empty when the API sends null, for a level it does not know.
	Level ManagedPostgresAccessLevel `json:"level"`
}

// SetManagedPostgresAccessRequest is the body for
// PUT /v1/postgres/:id/access.
type SetManagedPostgresAccessRequest struct {
	// Grantee is a custom user or a role.
	Grantee  string `json:"grantee"`
	Database string `json:"database"`
	// Schema limits the access to one schema. Leave it nil for the whole
	// database, which replaces any access per schema the grantee had
	// there. A pointer to an empty string is sent as is, and the API
	// rejects it.
	Schema *string                    `json:"schema,omitempty"`
	Level  ManagedPostgresAccessLevel `json:"level"`
}

// ManagedPostgresRoleMember is a direct member of a role: a user or another
// role.
type ManagedPostgresRoleMember struct {
	Name string `json:"name"`
}

// ManagedPostgresDatabase is the public projection of a database within a
// Managed Postgres cluster returned by list/create.
type ManagedPostgresDatabase struct {
	Name string `json:"name"`
}

// CreateManagedPostgresDatabaseRequest is the body for
// POST /v1/postgres/:id/databases.
type CreateManagedPostgresDatabaseRequest struct {
	Name string `json:"name"`
}

// ManagedPostgresBackup is the public projection of a backup belonging to a
// Managed Postgres cluster.
type ManagedPostgresBackup struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	Type       string `json:"type"`
	SizeBytes  int64  `json:"size_bytes"`
	StartedAt  string `json:"started_at"`
	FinishedAt string `json:"finished_at"`
}

// CreateManagedPostgresBackupRequest is the body for
// POST /v1/postgres/:id/backups.
type CreateManagedPostgresBackupRequest struct {
	Type string `json:"type"`
}

// RestoreManagedPostgresClusterRequest is the body for
// POST /v1/postgres/:id/restore. Exactly one of BackupID or PITRTime is
// required by the API; Name and Region are optional.
type RestoreManagedPostgresClusterRequest struct {
	BackupID string `json:"backup_id,omitempty"`
	PITRTime string `json:"pitr_time,omitempty"`
	Name     string `json:"name,omitempty"`
	Region   string `json:"region,omitempty"`
}

// ForkManagedPostgresClusterRequest is the body for
// POST /v1/postgres/:id/fork. Both fields are optional; empty values are
// omitted so the API applies its defaults.
type ForkManagedPostgresClusterRequest struct {
	// Name for the fork. Defaults to the source's name with a -fork suffix.
	Name string `json:"name,omitempty"`
	// Plan for the fork. Defaults to the source cluster's plan.
	Plan string `json:"plan,omitempty"`
}

// ManagedPostgresPlan is the public projection of a Managed Postgres plan
// returned by GET /v1/postgres/plans.
type ManagedPostgresPlan struct {
	// Plan is the slug to pass as plan on create/fork, e.g. "basic". Slugs
	// are not uniformly lowercase ("Performance" is capitalized).
	Plan string `json:"plan"`
	// CPUKind is "shared" or "performance".
	CPUKind         string `json:"cpu_kind"`
	CPUs            int    `json:"cpus"`
	MemoryMB        int    `json:"memory_mb"`
	MonthlyPriceUSD int    `json:"monthly_price_usd"`
}

// ManagedPostgresInstalledExtension describes an installed extension version
// and schema.
type ManagedPostgresInstalledExtension struct {
	Version string `json:"version"`
	Schema  string `json:"schema"`
}

// ManagedPostgresExtension is the public projection of an extension available
// to a database.
type ManagedPostgresExtension struct {
	Name           string                             `json:"name"`
	Description    *string                            `json:"description"`
	DefaultVersion *string                            `json:"default_version"`
	System         bool                               `json:"system"`
	Installed      *ManagedPostgresInstalledExtension `json:"installed"`
}

// EnableManagedPostgresExtensionRequest is the body for
// POST /v1/postgres/:id/databases/:database/extensions.
type EnableManagedPostgresExtensionRequest struct {
	Name         string `json:"name"`
	Schema       string `json:"schema,omitempty"`
	CreateSchema bool   `json:"create_schema"`
}

// ManagedPostgresAttachment is the public projection of an attachment between a
// Managed Postgres cluster and an app.
type ManagedPostgresAttachment struct {
	PostgresClusterID string `json:"postgres_cluster_id"`
	AppName           string `json:"app_name"`
	AttachedAt        string `json:"attached_at"`
}

// CreateManagedPostgresAttachmentRequest is the body for
// POST /v1/postgres/:id/attachments.
type CreateManagedPostgresAttachmentRequest struct {
	AppName string `json:"app_name"`
}

// ManagedPostgresMaintenanceWindow is the weekly window during which
// maintenance may be performed on a Managed Postgres cluster, returned by
// GET and PATCH /v1/postgres/:id/maintenance_window.
type ManagedPostgresMaintenanceWindow struct {
	// Day is a lowercase weekday, e.g. "sunday".
	Day string `json:"day"`
	// StartHour is the hour (0-23) in Timezone at which the window opens.
	StartHour     int    `json:"start_hour"`
	DurationHours int    `json:"duration_hours"`
	Timezone      string `json:"timezone"`
}

// UpdateManagedPostgresMaintenanceWindowRequest is the body for
// PATCH /v1/postgres/:id/maintenance_window. Fields are pointers so that 0
// (midnight) can be sent and unset fields are omitted; the API keeps the
// current value of any omitted field.
type UpdateManagedPostgresMaintenanceWindowRequest struct {
	// Day is a lowercase weekday, e.g. "sunday".
	Day *string `json:"day,omitempty"`
	// StartHour is the hour (0-23) at which the window opens.
	StartHour *int `json:"start_hour,omitempty"`
	// DurationHours is the window length in hours (3-8).
	DurationHours *int `json:"duration_hours,omitempty"`
}

type managedPostgresClusterEnvelope struct {
	Data ManagedPostgresCluster `json:"data"`
}

type managedPostgresClusterListEnvelope struct {
	Data []ManagedPostgresClusterSummary `json:"data"`
}

type managedPostgresUserCredentialsEnvelope struct {
	Data ManagedPostgresUserCredentials `json:"data"`
}

type managedPostgresUserEnvelope struct {
	Data ManagedPostgresUser `json:"data"`
}

type managedPostgresUserListEnvelope struct {
	Data                 []ManagedPostgresUser `json:"data"`
	CustomUsersSupported bool                  `json:"custom_users_supported"`
}

type managedPostgresRoleEnvelope struct {
	Data ManagedPostgresRole `json:"data"`
}

type managedPostgresAccessListEnvelope struct {
	Data []ManagedPostgresAccess `json:"data"`
}

type managedPostgresDatabaseEnvelope struct {
	Data ManagedPostgresDatabase `json:"data"`
}

type managedPostgresDatabaseListEnvelope struct {
	Data []ManagedPostgresDatabase `json:"data"`
}

type managedPostgresBackupListEnvelope struct {
	Data []ManagedPostgresBackup `json:"data"`
}

type managedPostgresExtensionListEnvelope struct {
	Data []ManagedPostgresExtension `json:"data"`
}

type managedPostgresMaintenanceWindowEnvelope struct {
	// Data is nil when the API answers "data": null, for a cluster with no
	// maintenance window.
	Data *ManagedPostgresMaintenanceWindow `json:"data"`
}

type managedPostgresPlanListEnvelope struct {
	Data []ManagedPostgresPlan `json:"data"`
}

// managedPostgresPageEnvelope is one page of a paged Managed Postgres list.
// NextCursor is missing or empty on the last page. RoleCreationEnabled is
// sent with every page of the roles list and with no other list.
type managedPostgresPageEnvelope[T any] struct {
	Data                []T    `json:"data"`
	NextCursor          string `json:"next_cursor"`
	RoleCreationEnabled bool   `json:"role_creation_enabled"`
}

// managedPostgresUserPath returns the path of a user of a cluster. It refuses
// the names the API's router can send somewhere else: an empty name, ".",
// ".." and any name with a slash, such as "a/..", are cleaned out of the path,
// and the redirect that follows turns the call into a GET of another resource
// that succeeds. No user name the API accepts has a slash.
func managedPostgresUserPath(id, username string) (string, error) {
	if username == "" || username == "." || username == ".." || strings.Contains(username, "/") {
		return "", fmt.Errorf("invalid Managed Postgres username %q", username)
	}

	return fmt.Sprintf("/postgres/%s/users/%s", url.PathEscape(id), url.PathEscape(username)), nil
}

func (f *Client) CreateManagedPostgresCluster(ctx context.Context, req CreateManagedPostgresClusterRequest) (ManagedPostgresCluster, error) {
	ctx = contextWithAction(ctx, managedPostgresCreate)

	var env managedPostgresClusterEnvelope
	if err := f._sendRequest(ctx, http.MethodPost, "/postgres", req, &env, nil); err != nil {
		return ManagedPostgresCluster{}, fmt.Errorf("failed to create Managed Postgres cluster: %w", err)
	}

	return env.Data, nil
}

func (f *Client) GetManagedPostgresCluster(ctx context.Context, id string) (ManagedPostgresCluster, error) {
	ctx = contextWithAction(ctx, managedPostgresGet)

	endpoint := fmt.Sprintf("/postgres/%s", url.PathEscape(id))

	var env managedPostgresClusterEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, endpoint, nil, &env, nil); err != nil {
		return ManagedPostgresCluster{}, fmt.Errorf("failed to get Managed Postgres cluster: %w", err)
	}

	return env.Data, nil
}

func (f *Client) ListManagedPostgresClusters(ctx context.Context, req ListManagedPostgresClustersRequest) ([]ManagedPostgresClusterSummary, error) {
	ctx = contextWithAction(ctx, managedPostgresList)

	query := url.Values{}
	query.Set("org_slug", req.OrgSlug)
	if req.IncludeDeleted {
		query.Set("include_deleted", "true")
	}

	var env managedPostgresClusterListEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, "/postgres?"+query.Encode(), nil, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to list Managed Postgres clusters: %w", err)
	}

	return env.Data, nil
}

// ListManagedPostgresPlans returns the Managed Postgres plans available to an
// organization. orgSlug may be "personal".
func (f *Client) ListManagedPostgresPlans(ctx context.Context, orgSlug string) ([]ManagedPostgresPlan, error) {
	ctx = contextWithAction(ctx, managedPostgresPlanList)

	query := url.Values{}
	query.Set("org_slug", orgSlug)

	var env managedPostgresPlanListEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, "/postgres/plans?"+query.Encode(), nil, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to list Managed Postgres plans: %w", err)
	}

	return env.Data, nil
}

func (f *Client) DeleteManagedPostgresCluster(ctx context.Context, id string) error {
	ctx = contextWithAction(ctx, managedPostgresDelete)

	endpoint := fmt.Sprintf("/postgres/%s", url.PathEscape(id))
	if err := f._sendRequest(ctx, http.MethodDelete, endpoint, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to delete Managed Postgres cluster: %w", err)
	}

	return nil
}

func (f *Client) GetManagedPostgresUserCredentials(ctx context.Context, id, username string) (ManagedPostgresUserCredentials, error) {
	ctx = contextWithAction(ctx, managedPostgresUserCredentialsGet)

	user, err := managedPostgresUserPath(id, username)
	if err != nil {
		return ManagedPostgresUserCredentials{}, fmt.Errorf("failed to get Managed Postgres user credentials: %w", err)
	}

	var env managedPostgresUserCredentialsEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, user+"/credentials", nil, &env, nil); err != nil {
		return ManagedPostgresUserCredentials{}, fmt.Errorf("failed to get Managed Postgres user credentials: %w", err)
	}

	return env.Data, nil
}

func (f *Client) ListManagedPostgresUsers(ctx context.Context, id string) ([]ManagedPostgresUser, error) {
	list, err := f.ListManagedPostgresUsersWithSupport(ctx, id)

	return list.Users, err
}

// ListManagedPostgresUsersWithSupport returns the cluster's users, and
// whether the cluster supports custom users and database limits.
func (f *Client) ListManagedPostgresUsersWithSupport(ctx context.Context, id string) (ManagedPostgresUserList, error) {
	ctx = contextWithAction(ctx, managedPostgresUserList)

	endpoint := fmt.Sprintf("/postgres/%s/users", url.PathEscape(id))

	var env managedPostgresUserListEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, endpoint, nil, &env, nil); err != nil {
		return ManagedPostgresUserList{}, fmt.Errorf("failed to list Managed Postgres users: %w", err)
	}

	return ManagedPostgresUserList{Users: env.Data, CustomUsersSupported: env.CustomUsersSupported}, nil
}

// CreateManagedPostgresUser creates a user. It is sent once: a create that
// was applied and then answered 503 would come back as "User already exists"
// on a second try. After a 5xx, list the users before trying again. A
// cluster too old for custom users or database limits gives an error that
// IsMaintenanceRequiredError matches.
func (f *Client) CreateManagedPostgresUser(ctx context.Context, id string, req CreateManagedPostgresUserRequest) (ManagedPostgresUser, error) {
	ctx = contextWithAction(ctx, managedPostgresUserCreate)
	ctx = fly.WithoutHTTPRetries(ctx)

	endpoint := fmt.Sprintf("/postgres/%s/users", url.PathEscape(id))

	var env managedPostgresUserEnvelope
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, &env, nil); err != nil {
		return ManagedPostgresUser{}, fmt.Errorf("failed to create Managed Postgres user: %w", err)
	}

	return env.Data, nil
}

// UpdateManagedPostgresUserRole changes a user's role. It is sent once. A
// 500 or a 503 can come after the change applied, and sending the same
// request again is safe and finishes it. A cluster too old for custom users
// gives an error that IsMaintenanceRequiredError matches.
func (f *Client) UpdateManagedPostgresUserRole(ctx context.Context, id, username string, req UpdateManagedPostgresUserRoleRequest) error {
	ctx = contextWithAction(ctx, managedPostgresUserUpdate)
	ctx = fly.WithoutHTTPRetries(ctx)

	endpoint, err := managedPostgresUserPath(id, username)
	if err != nil {
		return fmt.Errorf("failed to update Managed Postgres user role: %w", err)
	}

	if err := f._sendRequest(ctx, http.MethodPatch, endpoint, req, nil, nil); err != nil {
		return fmt.Errorf("failed to update Managed Postgres user role: %w", err)
	}

	return nil
}

func (f *Client) RotateManagedPostgresUserPassword(ctx context.Context, id, username string, req RotateManagedPostgresUserPasswordRequest) (ManagedPostgresUserCredentials, error) {
	ctx = contextWithAction(ctx, managedPostgresUserRotatePassword)
	ctx = fly.WithoutHTTPRetries(ctx)

	user, err := managedPostgresUserPath(id, username)
	if err != nil {
		return ManagedPostgresUserCredentials{}, fmt.Errorf("failed to rotate Managed Postgres user password: %w", err)
	}

	var env managedPostgresUserCredentialsEnvelope
	if err := f._sendRequest(ctx, http.MethodPost, user+"/rotate_password", req, &env, nil); err != nil {
		return ManagedPostgresUserCredentials{}, fmt.Errorf("failed to rotate Managed Postgres user password: %w", err)
	}

	return env.Data, nil
}

// DeleteManagedPostgresUser deletes a user. It is sent once: a delete that
// was applied and then answered 503 would come back as "User not found" on a
// second try. The API refuses, with status 400 and a message that says
// where, while the user owns objects or has granted role memberships to
// others. A 500 can come after the user was deleted, and sending the same
// request again finishes the cleanup or answers 404.
func (f *Client) DeleteManagedPostgresUser(ctx context.Context, id, username string) error {
	ctx = contextWithAction(ctx, managedPostgresUserDelete)
	ctx = fly.WithoutHTTPRetries(ctx)

	endpoint, err := managedPostgresUserPath(id, username)
	if err != nil {
		return fmt.Errorf("failed to delete Managed Postgres user: %w", err)
	}

	if err := f._sendRequest(ctx, http.MethodDelete, endpoint, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to delete Managed Postgres user: %w", err)
	}

	return nil
}

// ListManagedPostgresRoles returns the cluster's roles, sorted by name in
// byte order, and whether more can be created on the cluster. It reads every
// page. A cluster too old to report roles gives an error that
// IsMaintenanceRequiredError matches.
func (f *Client) ListManagedPostgresRoles(ctx context.Context, id string) (ManagedPostgresRoleList, error) {
	ctx = contextWithAction(ctx, managedPostgresRoleList)

	endpoint := fmt.Sprintf("/postgres/%s/roles", url.PathEscape(id))

	roles, last, err := listManagedPostgresPages[ManagedPostgresRole](ctx, f, endpoint, url.Values{})
	if err != nil {
		return ManagedPostgresRoleList{}, fmt.Errorf("failed to list Managed Postgres roles: %w", err)
	}

	return ManagedPostgresRoleList{Roles: roles, RoleCreationEnabled: last.RoleCreationEnabled}, nil
}

// CreateManagedPostgresRole creates a role without login that users and
// other roles can be members of. The name has the format of a user name:
// lowercase letters, digits, hyphens and underscores, starting and ending
// with a letter or digit, up to 63 characters. It is sent once: a create
// that was applied and then answered 503 would come back as a 409 on a
// second try. A cluster where role creation is not on yet gives an error
// that IsMaintenanceRequiredError matches. RoleCreationEnabled in
// ListManagedPostgresRoles says so beforehand.
func (f *Client) CreateManagedPostgresRole(ctx context.Context, id, name string) (ManagedPostgresRole, error) {
	ctx = contextWithAction(ctx, managedPostgresRoleCreate)
	ctx = fly.WithoutHTTPRetries(ctx)

	endpoint := fmt.Sprintf("/postgres/%s/roles", url.PathEscape(id))

	var env managedPostgresRoleEnvelope
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, managedPostgresRoleCreateRequest{Name: name}, &env, nil); err != nil {
		return ManagedPostgresRole{}, fmt.Errorf("failed to create Managed Postgres role: %w", err)
	}

	return env.Data, nil
}

// DeleteManagedPostgresRole deletes a role, with its memberships and its
// privileges in every database. The role goes in the query, so any name
// works. It is sent once: a delete that was applied and then answered 503
// would come back as a 404 on a second try. The API refuses, with status
// 400, while the role owns objects or has granted memberships to others.
func (f *Client) DeleteManagedPostgresRole(ctx context.Context, id, role string) error {
	ctx = contextWithAction(ctx, managedPostgresRoleDelete)
	ctx = fly.WithoutHTTPRetries(ctx)

	query := url.Values{}
	query.Set("role", role)

	endpoint := fmt.Sprintf("/postgres/%s/roles?%s", url.PathEscape(id), query.Encode())
	if err := f._sendRequest(ctx, http.MethodDelete, endpoint, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to delete Managed Postgres role: %w", err)
	}

	return nil
}

// ListManagedPostgresRoleMembers returns the direct members of a role,
// sorted by name in byte order. It reads every page. The role goes in the
// query, so any name works. A 404 matches ErrFlapsNotFound; it means the
// role, the cluster or the API route is missing. A cluster too old to report
// roles gives an error that IsMaintenanceRequiredError matches.
func (f *Client) ListManagedPostgresRoleMembers(ctx context.Context, id, role string) ([]ManagedPostgresRoleMember, error) {
	ctx = contextWithAction(ctx, managedPostgresRoleMemberList)

	endpoint := fmt.Sprintf("/postgres/%s/roles/members", url.PathEscape(id))

	query := url.Values{}
	query.Set("role", role)

	members, _, err := listManagedPostgresPages[ManagedPostgresRoleMember](ctx, f, endpoint, query)
	if err != nil {
		return nil, fmt.Errorf("failed to list Managed Postgres role members: %w", err)
	}

	return members, nil
}

// AddManagedPostgresRoleMember makes a user or another role a member of a
// role. Adding a member that is already in the role succeeds, so sending it
// again is safe. It is sent once. A cluster where role creation is not on
// yet gives an error that IsMaintenanceRequiredError matches.
func (f *Client) AddManagedPostgresRoleMember(ctx context.Context, id, role, member string) error {
	ctx = contextWithAction(ctx, managedPostgresRoleMemberAdd)
	ctx = fly.WithoutHTTPRetries(ctx)

	endpoint := fmt.Sprintf("/postgres/%s/roles/members", url.PathEscape(id))

	req := managedPostgresRoleMemberRequest{Role: role, Member: member}
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, nil, nil); err != nil {
		return fmt.Errorf("failed to add Managed Postgres role member: %w", err)
	}

	return nil
}

// RemoveManagedPostgresRoleMember removes a member from a role, whoever
// granted the membership. Removing a member that is not in the role
// succeeds, as long as both names exist, so sending it again is safe. Both
// names go in the query, so any name works. It is sent once. It works
// whether or not role creation is on.
func (f *Client) RemoveManagedPostgresRoleMember(ctx context.Context, id, role, member string) error {
	ctx = contextWithAction(ctx, managedPostgresRoleMemberRemove)
	ctx = fly.WithoutHTTPRetries(ctx)

	query := url.Values{}
	query.Set("role", role)
	query.Set("member", member)

	endpoint := fmt.Sprintf("/postgres/%s/roles/members?%s", url.PathEscape(id), query.Encode())
	if err := f._sendRequest(ctx, http.MethodDelete, endpoint, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to remove Managed Postgres role member: %w", err)
	}

	return nil
}

// ListManagedPostgresAccess returns the access of a custom user or a role,
// sorted by database, then schema. It is empty, not nil, when the grantee
// has none. Privileges on single tables, columns and functions are not
// listed. They stay in SQL. A cluster too old for access management gives an
// error that IsMaintenanceRequiredError matches.
func (f *Client) ListManagedPostgresAccess(ctx context.Context, id, grantee string) ([]ManagedPostgresAccess, error) {
	ctx = contextWithAction(ctx, managedPostgresAccessList)

	query := url.Values{}
	query.Set("grantee", grantee)

	endpoint := fmt.Sprintf("/postgres/%s/access?%s", url.PathEscape(id), query.Encode())

	var env managedPostgresAccessListEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, endpoint, nil, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to list Managed Postgres access: %w", err)
	}

	if env.Data == nil {
		return []ManagedPostgresAccess{}, nil
	}

	return env.Data, nil
}

// SetManagedPostgresAccess gives a custom user or a role read, or read and
// write, access to a whole database or to one schema. The access covers only
// the tables and sequences that schema_admin owns, including ones created
// later. Those owned by other roles are skipped, and the call still
// succeeds: their owner has to grant access to them with SQL. The call sets
// the level, so sending the same request again is safe, and a request with
// another level replaces the first. It is sent once. A 5xx can come after
// the change applied. A cluster too old for access management gives an error
// that IsMaintenanceRequiredError matches.
func (f *Client) SetManagedPostgresAccess(ctx context.Context, id string, req SetManagedPostgresAccessRequest) error {
	ctx = contextWithAction(ctx, managedPostgresAccessSet)
	ctx = fly.WithoutHTTPRetries(ctx)

	endpoint := fmt.Sprintf("/postgres/%s/access", url.PathEscape(id))
	if err := f._sendRequest(ctx, http.MethodPut, endpoint, req, nil, nil); err != nil {
		return fmt.Errorf("failed to set Managed Postgres access: %w", err)
	}

	return nil
}

// RemoveManagedPostgresAccess removes a grantee's access to one schema of a
// database. With a nil schema it removes the grantee's access in the whole
// database. Like SetManagedPostgresAccess, it skips tables and sequences
// that schema_admin doesn't own. A pointer to an empty string is sent as is,
// and the API rejects it. Removing access that is not there succeeds, so
// sending it again is safe. It is sent once.
func (f *Client) RemoveManagedPostgresAccess(ctx context.Context, id, grantee, database string, schema *string) error {
	ctx = contextWithAction(ctx, managedPostgresAccessRemove)
	ctx = fly.WithoutHTTPRetries(ctx)

	query := url.Values{}
	query.Set("grantee", grantee)
	query.Set("database", database)
	if schema != nil {
		query.Set("schema", *schema)
	}

	endpoint := fmt.Sprintf("/postgres/%s/access?%s", url.PathEscape(id), query.Encode())
	if err := f._sendRequest(ctx, http.MethodDelete, endpoint, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to remove Managed Postgres access: %w", err)
	}

	return nil
}

// SetManagedPostgresUserDatabases replaces the databases a custom user can
// reach. Limiting a user ends its sessions in the databases it loses.
//
// The cluster waits up to 5 seconds for those sessions to end, so a session
// can outlive a call that returned no error. The call is a full replace, so
// sending the same request again is safe, and it ends such a session. The
// call is sent once. A 5xx can come after the change applied. A cluster too
// old for database limits gives an error that IsMaintenanceRequiredError
// matches.
func (f *Client) SetManagedPostgresUserDatabases(ctx context.Context, id, username string, req SetManagedPostgresUserDatabasesRequest) error {
	ctx = contextWithAction(ctx, managedPostgresUserDatabasesSet)
	ctx = fly.WithoutHTTPRetries(ctx)

	user, err := managedPostgresUserPath(id, username)
	if err != nil {
		return fmt.Errorf("failed to set Managed Postgres user databases: %w", err)
	}

	if err := f._sendRequest(ctx, http.MethodPut, user+"/databases", req, nil, nil); err != nil {
		return fmt.Errorf("failed to set Managed Postgres user databases: %w", err)
	}

	return nil
}

// managedPostgresPageSize is the largest page the API serves.
const managedPostgresPageSize = 1_000

// listManagedPostgresPages reads every page of a paged Managed Postgres list.
// query holds the list's own parameters; limit and cursor are added here.
// Only a failed page is retried. Error statuses are retried here and nowhere
// else: the HTTP client's own retry of them is off, or a 502 or 503 would be
// sent 16 times. The HTTP client still retries temporary network errors and a
// missing API host. Any page that still fails fails the whole call. An empty list is a non-nil empty slice.
// The last page read is returned too, for the fields sent beside the items.
func listManagedPostgresPages[T any](ctx context.Context, f *Client, endpoint string, query url.Values) ([]T, managedPostgresPageEnvelope[T], error) {
	ctx = httpretry.WithoutStatusRetries(ctx)

	items := []T{}
	seen := map[string]bool{}
	var cursor string
	for {
		query.Set("limit", strconv.Itoa(managedPostgresPageSize))
		if cursor != "" {
			query.Set("cursor", cursor)
		}

		var page managedPostgresPageEnvelope[T]
		err := retryListAppsPage(ctx, func() error {
			page = managedPostgresPageEnvelope[T]{}
			return f._sendRequest(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil, &page, nil)
		})
		if err != nil {
			return nil, page, err
		}

		items = append(items, page.Data...)
		if page.NextCursor == "" {
			return items, page, nil
		}
		// A cursor seen before means the server is looping.
		if seen[page.NextCursor] {
			return nil, page, errors.New("server returned the same cursor again")
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
}

func (f *Client) ListManagedPostgresDatabases(ctx context.Context, id string) ([]ManagedPostgresDatabase, error) {
	ctx = contextWithAction(ctx, managedPostgresDatabaseList)

	endpoint := fmt.Sprintf("/postgres/%s/databases", url.PathEscape(id))

	var env managedPostgresDatabaseListEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, endpoint, nil, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to list Managed Postgres databases: %w", err)
	}

	return env.Data, nil
}

func (f *Client) CreateManagedPostgresDatabase(ctx context.Context, id string, req CreateManagedPostgresDatabaseRequest) (ManagedPostgresDatabase, error) {
	ctx = contextWithAction(ctx, managedPostgresDatabaseCreate)

	endpoint := fmt.Sprintf("/postgres/%s/databases", url.PathEscape(id))

	var env managedPostgresDatabaseEnvelope
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, &env, nil); err != nil {
		return ManagedPostgresDatabase{}, fmt.Errorf("failed to create Managed Postgres database: %w", err)
	}

	return env.Data, nil
}

func (f *Client) ListManagedPostgresBackups(ctx context.Context, id string) ([]ManagedPostgresBackup, error) {
	ctx = contextWithAction(ctx, managedPostgresBackupList)

	endpoint := fmt.Sprintf("/postgres/%s/backups", url.PathEscape(id))

	var env managedPostgresBackupListEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, endpoint, nil, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to list Managed Postgres backups: %w", err)
	}

	return env.Data, nil
}

func (f *Client) CreateManagedPostgresBackup(ctx context.Context, id string, req CreateManagedPostgresBackupRequest) error {
	ctx = contextWithAction(ctx, managedPostgresBackupCreate)

	endpoint := fmt.Sprintf("/postgres/%s/backups", url.PathEscape(id))
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, nil, nil); err != nil {
		return fmt.Errorf("failed to create Managed Postgres backup: %w", err)
	}

	return nil
}

func (f *Client) RestoreManagedPostgresCluster(ctx context.Context, id string, req RestoreManagedPostgresClusterRequest) (ManagedPostgresCluster, error) {
	ctx = contextWithAction(ctx, managedPostgresRestore)

	endpoint := fmt.Sprintf("/postgres/%s/restore", url.PathEscape(id))

	var env managedPostgresClusterEnvelope
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, &env, nil); err != nil {
		return ManagedPostgresCluster{}, fmt.Errorf("failed to restore Managed Postgres cluster: %w", err)
	}

	return env.Data, nil
}

// ForkManagedPostgresCluster creates a new cluster from the current data of
// the source cluster identified by id. The fork is provisioned asynchronously;
// the returned cluster reflects its initial state.
func (f *Client) ForkManagedPostgresCluster(ctx context.Context, id string, req ForkManagedPostgresClusterRequest) (ManagedPostgresCluster, error) {
	ctx = contextWithAction(ctx, managedPostgresFork)

	endpoint := fmt.Sprintf("/postgres/%s/fork", url.PathEscape(id))

	var env managedPostgresClusterEnvelope
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, &env, nil); err != nil {
		return ManagedPostgresCluster{}, fmt.Errorf("failed to fork Managed Postgres cluster: %w", err)
	}

	return env.Data, nil
}

func (f *Client) ListManagedPostgresExtensions(ctx context.Context, id, database string) ([]ManagedPostgresExtension, error) {
	ctx = contextWithAction(ctx, managedPostgresExtensionList)

	endpoint := fmt.Sprintf("/postgres/%s/databases/%s/extensions", url.PathEscape(id), url.PathEscape(database))

	var env managedPostgresExtensionListEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, endpoint, nil, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to list Managed Postgres extensions: %w", err)
	}

	return env.Data, nil
}

func (f *Client) EnableManagedPostgresExtension(ctx context.Context, id, database string, req EnableManagedPostgresExtensionRequest) error {
	ctx = contextWithAction(ctx, managedPostgresExtensionEnable)

	endpoint := fmt.Sprintf("/postgres/%s/databases/%s/extensions", url.PathEscape(id), url.PathEscape(database))
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, nil, nil); err != nil {
		return fmt.Errorf("failed to enable Managed Postgres extension: %w", err)
	}

	return nil
}

func (f *Client) DisableManagedPostgresExtension(ctx context.Context, id, database, name string, force bool) error {
	ctx = contextWithAction(ctx, managedPostgresExtensionDisable)

	endpoint := fmt.Sprintf("/postgres/%s/databases/%s/extensions/%s", url.PathEscape(id), url.PathEscape(database), url.PathEscape(name))
	if force {
		endpoint += "?force=true"
	}
	if err := f._sendRequest(ctx, http.MethodDelete, endpoint, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to disable Managed Postgres extension: %w", err)
	}

	return nil
}

type managedPostgresAttachmentEnvelope struct {
	Data ManagedPostgresAttachment `json:"data"`
}

// CreateManagedPostgresAttachment attaches an app to a Managed Postgres cluster.
// The server returns 201 if the attachment was created, or 200 if it already
// existed (idempotent find-or-create semantics). Both are treated as success.
// The cluster ID is escaped as URL path segments.
func (f *Client) CreateManagedPostgresAttachment(ctx context.Context, id string, req CreateManagedPostgresAttachmentRequest) (ManagedPostgresAttachment, error) {
	ctx = contextWithAction(ctx, managedPostgresAttachmentCreate)

	endpoint := fmt.Sprintf("/postgres/%s/attachments", url.PathEscape(id))

	var env managedPostgresAttachmentEnvelope
	// Both 200 (the attachment existed) and 201 (it was created) are treated
	// as success.
	if err := f._sendRequest(ctx, http.MethodPost, endpoint, req, &env, nil); err != nil {
		return ManagedPostgresAttachment{}, fmt.Errorf("failed to create Managed Postgres attachment: %w", err)
	}

	return env.Data, nil
}

// DeleteManagedPostgresAttachment removes an app's attachment to a Managed Postgres
// cluster. Returns no content on success. Both the cluster ID and app name are
// escaped as URL path segments.
func (f *Client) DeleteManagedPostgresAttachment(ctx context.Context, id, appName string) error {
	ctx = contextWithAction(ctx, managedPostgresAttachmentDelete)

	endpoint := fmt.Sprintf("/postgres/%s/attachments/%s", url.PathEscape(id), url.PathEscape(appName))
	if err := f._sendRequest(ctx, http.MethodDelete, endpoint, nil, nil, nil); err != nil {
		return fmt.Errorf("failed to delete Managed Postgres attachment: %w", err)
	}

	return nil
}

// GetManagedPostgresMaintenanceWindow returns the maintenance window of a
// Managed Postgres cluster. It returns nil, and no error, for a cluster with
// no window, whose maintenance can run at any time.
func (f *Client) GetManagedPostgresMaintenanceWindow(ctx context.Context, id string) (*ManagedPostgresMaintenanceWindow, error) {
	ctx = contextWithAction(ctx, managedPostgresMaintenanceWindowGet)

	endpoint := fmt.Sprintf("/postgres/%s/maintenance_window", url.PathEscape(id))

	var env managedPostgresMaintenanceWindowEnvelope
	if err := f._sendRequest(ctx, http.MethodGet, endpoint, nil, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to get Managed Postgres maintenance window: %w", err)
	}

	return env.Data, nil
}

// UpdateManagedPostgresMaintenanceWindow changes the maintenance window of a
// Managed Postgres cluster. Fields left nil in req keep their current value.
// The updated window is returned, or nil if the API answers with none.
func (f *Client) UpdateManagedPostgresMaintenanceWindow(ctx context.Context, id string, req UpdateManagedPostgresMaintenanceWindowRequest) (*ManagedPostgresMaintenanceWindow, error) {
	ctx = contextWithAction(ctx, managedPostgresMaintenanceWindowUpdate)

	endpoint := fmt.Sprintf("/postgres/%s/maintenance_window", url.PathEscape(id))

	var env managedPostgresMaintenanceWindowEnvelope
	if err := f._sendRequest(ctx, http.MethodPatch, endpoint, req, &env, nil); err != nil {
		return nil, fmt.Errorf("failed to update Managed Postgres maintenance window: %w", err)
	}

	return env.Data, nil
}
