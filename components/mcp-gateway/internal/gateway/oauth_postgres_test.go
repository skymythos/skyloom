package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/oauth"
	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type postgresOAuthFixture struct {
	first, second *Service
	binding       api.BindingRequest
	probe         *oauthReuseProbe
	pool          *pgxpool.Pool
}

// 两个 Gateway 使用独立连接池，共享真实加密 Store；上游 OAuth/工具仍由 HTTP 夹具控制。
func newPostgresOAuthFixture(t *testing.T) postgresOAuthFixture {
	t.Helper()
	dsn := os.Getenv("FUSION_MCP_GATEWAY_TEST_DATABASE_URL")
	if dsn == "" {
		dsn = os.Getenv("FUSION_TEST_DATABASE_URL")
	}
	if dsn == "" {
		t.Skip("requires isolated Gateway test PostgreSQL")
	}
	admin, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := pgx.Identifier{"oauth_reuse_" + strconv.FormatInt(time.Now().UnixNano(), 36)}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(context.WithoutCancel(t.Context()), "DROP SCHEMA "+schema+" CASCADE") })
	first, binding, probe := oauthReuseFixture(t)
	pools := make([]*pgxpool.Pool, 2)
	stores := make([]*storage.Postgres, 2)
	for i := range pools {
		config, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		config.ConnConfig.RuntimeParams["search_path"] = schema
		pools[i], err = pgxpool.NewWithConfig(t.Context(), config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(pools[i].Close)
		stores[i], err = storage.NewPostgres(t.Context(), pools[i], bytes.Repeat([]byte("k"), 32))
		if err != nil {
			t.Fatal(err)
		}
	}
	first.config.Store = stores[0]
	first.oauth = oauth.New(stores[0], first.config.Client, first.checkURL)
	config := first.config
	config.Store = stores[1]
	second, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	return postgresOAuthFixture{first, second, binding, probe, pools[0]}
}

func TestPostgresOAuthCrossVersionReuseRevocationAndEncryptedPersistence(t *testing.T) {
	f := newPostgresOAuthFixture(t)
	first := prepareOAuthVersion(t, f.first, f.binding)
	authorizeOAuthReuse(t, f.first, first.ConnectionID, "initial")
	q := f.binding
	q.Version = "2.0.0"
	second := prepareOAuthVersion(t, f.second, q)
	if second.AuthStatus != "authorized" || second.ConnectionID == first.ConnectionID {
		t.Fatal("another instance could not reuse the grant with an independent version binding")
	}
	if _, err := f.second.call(t.Context(), second.ConnectionID, "hello", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"owner", "workspace", "environment", "client"} {
		other := q
		switch change {
		case "owner":
			other.OwnerUserID = "bob"
		case "workspace":
			other.WorkspaceID = "other-workspace"
		case "environment":
			other.EnvironmentID = "other-environment"
		case "client":
			other.Version = "2.1.0"
			config := *q.Source.Auth.OAuth
			config.ClientID = "other-client"
			other.Source.Auth.OAuth = &config
		}
		if p := prepareOAuthVersion(t, f.second, other); p.AuthStatus != "authorization_required" {
			t.Fatal("PostgreSQL grant crossed an identity/configuration boundary", change)
		}
	}
	if _, err := f.second.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.first.call(t.Context(), first.ConnectionID, "hello", json.RawMessage(`{}`)); !errors.Is(err, ErrAuthorization) {
		t.Fatal("first instance used its grant after the second revoked it", err)
	}
	q.Version = "3.0.0"
	if p := prepareOAuthVersion(t, f.first, q); p.AuthStatus != "revoked" {
		t.Fatal("a new version resurrected a persistent revocation")
	}
	authorizeOAuthReuse(t, f.second, second.ConnectionID, "reauthorized")
	if p := prepareOAuthVersion(t, f.first, f.binding); p.AuthStatus != "authorized" {
		t.Fatal("explicit reauthorization was not visible to the other instance")
	}
	rows, err := f.pool.Query(t.Context(), `SELECT ciphertext FROM mcp_gateway_records`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var value []byte
		if err := rows.Scan(&value); err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(value, []byte("upstream-access")) || bytes.Contains(value, []byte("upstream-refresh")) {
			t.Fatal("OAuth token persisted without encryption")
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if f.probe.tokens.Load() != 2 || f.probe.calls.Load() != 1 {
		t.Fatal("reuse or a denied request unexpectedly contacted upstream")
	}
}

func TestPostgresOAuthRefreshCASAcrossInstances(t *testing.T) {
	f := newPostgresOAuthFixture(t)
	first := prepareOAuthVersion(t, f.first, f.binding)
	authorizeOAuthReuse(t, f.first, first.ConnectionID, "expiring")
	q := f.binding
	q.Version = "2.0.0"
	second := prepareOAuthVersion(t, f.second, q)
	var workers sync.WaitGroup
	results := make(chan error, 2)
	for _, call := range []struct {
		s  *Service
		id string
	}{{f.first, first.ConnectionID}, {f.second, second.ConnectionID}} {
		workers.Go(func() { _, err := call.s.call(t.Context(), call.id, "hello", json.RawMessage(`{}`)); results <- err })
	}
	workers.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if f.probe.refresh.Load() != 1 || f.probe.calls.Load() != 2 {
		t.Fatal("PostgreSQL CAS did not serialize the shared refresh")
	}
}

func TestPostgresOAuthRevocationWinsInflightCallbackAndRefresh(t *testing.T) {
	for _, phase := range []string{"callback", "refresh"} {
		t.Run(phase, func(t *testing.T) {
			f := newPostgresOAuthFixture(t)
			entered, release := make(chan struct{}), make(chan struct{})
			f.probe.onToken = func(r *http.Request) {
				if r.Form.Get("code") == "late" || r.Form.Get("grant_type") == "refresh_token" {
					close(entered)
					<-release
				}
			}
			first := prepareOAuthVersion(t, f.first, f.binding)
			var state string
			if phase == "callback" {
				state = beginOAuthReuse(t, f.first, first.ConnectionID)
			} else {
				authorizeOAuthReuse(t, f.first, first.ConnectionID, "expiring")
			}
			q := f.binding
			q.Version = "2.0.0"
			second := prepareOAuthVersion(t, f.second, q)
			done := make(chan error, 1)
			go func() {
				if phase == "callback" {
					_, err := f.first.oauth.Finish(t.Context(), api.OAuthCallback{State: state, Code: "late"})
					done <- err
				} else {
					_, err := f.first.call(t.Context(), first.ConnectionID, "hello", json.RawMessage(`{}`))
					done <- err
				}
			}()
			<-entered
			_, err := f.second.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID})
			close(release)
			if err != nil {
				t.Fatal(err)
			}
			if err := <-done; !errors.Is(err, oauth.ErrRevoked) && !errors.Is(err, ErrAuthorization) {
				t.Fatal("late grant write survived PostgreSQL revocation", err)
			}
			if p := prepareOAuthVersion(t, f.second, q); p.AuthStatus != "revoked" || f.probe.calls.Load() != 0 {
				t.Fatal("persistent revocation was lost")
			}
		})
	}
}

func TestPostgresOAuthRotatedConfigurationsKeepIndependentGrants(t *testing.T) {
	for _, field := range []string{"CLIENT_SECRET", "CLIENT_ID"} {
		t.Run(field, func(t *testing.T) {
			f := newPostgresOAuthFixture(t)
			first := prepareOAuthVersion(t, f.first, f.binding)
			authorizeOAuthReuse(t, f.first, first.ConnectionID, "original")
			old := f.binding
			old.Version = "2.0.0"
			second := prepareOAuthVersion(t, f.second, old)
			rotated := f.binding
			config := *rotated.Source.Auth.OAuth
			if field == "CLIENT_ID" {
				config.ClientID = "rotated"
			} else {
				config.ClientSecret = "rotated"
			}
			rotated.Source.Auth.OAuth = &config
			changed := prepareOAuthVersion(t, f.first, rotated)
			authorizeOAuthReuse(t, f.first, changed.ConnectionID, "rotated")
			authorizeOAuthReuse(t, f.second, second.ConnectionID, "reauthorized-old-config")
			if p := prepareOAuthVersion(t, f.first, rotated); p.AuthStatus != "authorized" {
				t.Fatal("old configuration overwrote another PostgreSQL grant")
			}
			if _, err := f.second.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID}); err != nil {
				t.Fatal(err)
			}
			if p := prepareOAuthVersion(t, f.first, rotated); p.AuthStatus != "authorized" {
				t.Fatal("old configuration revoked another PostgreSQL grant")
			}
		})
	}
}

func TestPostgresOAuthLegacyMigrationCannotRestoreRevokedSharedGrant(t *testing.T) {
	f := newPostgresOAuthFixture(t)
	first := prepareOAuthVersion(t, f.first, f.binding)
	legacyAuthorize := func(code string) {
		begin, err := f.first.oauth.Begin(t.Context(), first.ConnectionID, f.binding.Source, "https://console.test/callback", "/marketplace")
		if err != nil {
			t.Fatal(err)
		}
		target, err := url.Parse(begin.URL)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.first.oauth.Finish(t.Context(), api.OAuthCallback{State: target.Query().Get("state"), Code: code}); err != nil {
			t.Fatal(err)
		}
	}
	legacyAuthorize("legacy-before-upgrade")
	q := f.binding
	q.Version = "2.0.0"
	if p := prepareOAuthVersion(t, f.second, q); p.AuthStatus != "authorization_required" {
		t.Fatal("unvisited legacy grant was guessed from another version")
	}
	if p := prepareOAuthVersion(t, f.second, f.binding); p.AuthStatus != "authorized" {
		t.Fatal("matching encrypted legacy grant was not adopted")
	}
	second := prepareOAuthVersion(t, f.first, q)
	if second.AuthStatus != "authorized" {
		t.Fatal("migrated grant was not shared across instances and versions")
	}
	if _, err := f.second.revokeOAuth(t.Context(), api.ConnectionRequest{ConnectionID: second.ConnectionID}); err != nil {
		t.Fatal(err)
	}
	legacyAuthorize("late-legacy-authorization")
	if p := prepareOAuthVersion(t, f.first, q); p.AuthStatus != "revoked" {
		t.Fatal("late legacy grant replaced the shared PostgreSQL revocation tombstone")
	}
	if _, err := f.second.call(t.Context(), first.ConnectionID, "hello", json.RawMessage(`{}`)); !errors.Is(err, ErrAuthorization) {
		t.Fatal("revoked migrated grant reached upstream", err)
	}
}
