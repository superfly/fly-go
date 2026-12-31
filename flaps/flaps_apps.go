package flaps

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/cenkalti/backoff/v4"
	"github.com/superfly/fly-go/internal/httpretry"
	"go.opentelemetry.io/otel/attribute"
)

type CreateAppRequest struct {
	Name           string `json:"name"`
	Org            string `json:"org_slug"`
	Network        string `json:"network"`
	AppRoleID      string `json:"app_role_id"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

func (f *Client) CreateApp(ctx context.Context, in CreateAppRequest) (app *App, err error) {
	ctx = contextWithAction(ctx, appCreate)
	err = f._sendRequest(ctx, http.MethodPost, "/apps?wait=true", in, &app, nil)
	return
}

type AppOrganizationInfo struct {
	Name              string `json:"name"`
	Slug              string `json:"slug"`
	InternalNumericID int32  `json:"internal_numeric_id"`
}

type App struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	InternalNumericID int32  `json:"internal_numeric_id"`
	Network           string `json:"network"`
	NetworkCIDR       string `json:"network_cidr"`
	Status            string `json:"status"`

	MachineCount int64 `json:"machine_count"`
	VolumeCount  int64 `json:"volume_count"`

	Organization AppOrganizationInfo `json:"organization"`

	// hashid.appname.fly.dev, for ACME HTTP-01 pointing only to v6
	CnameTarget string `json:"cname_target"`
	// a role like "postgres_cluster" or "remote-docker-builder"
	AppRole string `json:"app_role"`
}

func (a *App) Deployed() bool {
	return a.Status == "deployed" || a.Status == "suspended"
}

func (a *App) IsPostgresApp() bool {
	return a.AppRole == "postgres_cluster"
}

type appNameCheckKey struct{}

// WithAppNameCheck asks GetApp and AppNameAvailable to skip the replication
// wait for a missing name. Use it only for suggestions before creation,
// since a recently created app may still be missing.
func WithAppNameCheck(ctx context.Context) context.Context {
	return context.WithValue(ctx, appNameCheckKey{}, true)
}

func (f *Client) GetApp(ctx context.Context, name string) (app *App, err error) {
	ctx = httpretry.WithInventoryRead(ctx, name)
	path := "/apps/" + url.PathEscape(name)
	if check, _ := ctx.Value(appNameCheckKey{}).(bool); check {
		path += "?wait=false"
	}
	// Keep the legacy flaps.none span name for consumers that match it exactly.
	err = f.sendRequestWithStatus(ctx, http.MethodGet, path, nil, &app, nil, 0,
		attribute.String("request.operation", "flaps.get_app"))

	return
}

type ListAppsRequest struct {
	OrgSlug string
	// AppRole is optional
	AppRole string
}

func (f *Client) ListApps(ctx context.Context, req ListAppsRequest) ([]App, error) {
	const pageSize = 5_000

	var apps []App
	var cursor string
	for {
		query := url.Values{}
		query.Set("org_slug", req.OrgSlug)
		query.Set("limit", strconv.Itoa(pageSize))
		if req.AppRole != "" {
			query.Set("app_role", req.AppRole)
		}
		if cursor != "" {
			query.Set("cursor", cursor)
		}

		var page struct {
			Apps       []App   `json:"apps"`
			NextCursor *string `json:"next_cursor,omitempty"`
		}
		// Pages are independent requests, so a transient failure only
		// retries the current page instead of the whole listing.
		err := retryListAppsPage(ctx, func() error {
			return f._sendRequest(ctx, http.MethodGet, "/apps?"+query.Encode(), nil, &page, nil)
		})
		if err != nil {
			return nil, err
		}

		apps = append(apps, page.Apps...)
		if page.NextCursor == nil || *page.NextCursor == "" {
			return apps, nil
		}
		if *page.NextCursor == cursor {
			return nil, fmt.Errorf("listing apps: server returned the same cursor again")
		}
		cursor = *page.NextCursor
	}
}

// retryListAppsPage retries a page request a few times on rate limiting and
// server errors. Other errors, such as an expired cursor, are returned as is.
func retryListAppsPage(ctx context.Context, op func() error) error {
	bo := backoff.NewExponentialBackOff()
	bo.InitialInterval = 100 * time.Millisecond
	bo.MaxInterval = 1 * time.Second
	bo.RandomizationFactor = 0.5

	return backoff.Retry(func() error {
		err := op()
		if err == nil {
			return nil
		}
		var ferr *FlapsError
		if errors.As(err, &ferr) && slices.Contains([]int{
			http.StatusTooManyRequests,
			http.StatusInternalServerError,
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
			http.StatusGatewayTimeout,
		}, ferr.ResponseStatusCode) {
			return err
		}

		return backoff.Permanent(err)
	}, backoff.WithContext(backoff.WithMaxRetries(bo, 3), ctx))
}

func (f *Client) DeleteApp(ctx context.Context, name string) error {
	return f._sendRequest(ctx, http.MethodDelete, "/apps/"+url.PathEscape(name), nil, nil, nil)
}

// AppNameAvailable reports whether name is free to use for a new app.
//
// App names are a single global namespace, so a name can be taken by an app
// this client cannot see. The API does not hide that: it looks the name up
// globally and then refuses the read, so a name held by another organization
// comes back as a 403 and counts as taken just as much as an app we can read.
// A 404 suggests the name is free. Only creation can confirm it.
//
// Any other failure is returned as-is, alongside a false that means "not
// available" rather than "taken", because such a failure says nothing either
// way about the name. That includes a 401, which is what an
// unauthenticated or unusable token gets: reporting it as "taken" would tell
// the caller their name is in use when the truth is that nobody asked the
// question successfully.
func (f *Client) AppNameAvailable(ctx context.Context, name string) (bool, error) {
	_, err := f.GetApp(ctx, name)
	if err == nil {
		// The app exists and we can see it.
		return false, nil
	}

	// Classify on the status code the API sets, not on the prose it wraps: the
	// message is not part of the API and can be reworded without warning.
	var ferr *FlapsError
	if errors.As(err, &ferr) {
		switch ferr.ResponseStatusCode {
		case http.StatusForbidden:
			// The app exists, in an org we do not have access to.
			return false, nil
		case http.StatusNotFound:
			return true, nil
		}
	}

	return false, err
}

func (f *Client) WaitForApp(ctx context.Context, name string) error {
	ctx = contextWithAction(ctx, appGet)

	op := func() error {
		err := f._sendRequest(ctx, http.MethodGet, "/apps/"+url.PathEscape(name), nil, nil, nil)
		if err == nil {
			return nil
		}
		if ferr, ok := err.(*FlapsError); ok && slices.Contains([]int{404, 401}, ferr.ResponseStatusCode) {
			return err
		}

		return backoff.Permanent(err)
	}

	return Retry(ctx, op)
}
