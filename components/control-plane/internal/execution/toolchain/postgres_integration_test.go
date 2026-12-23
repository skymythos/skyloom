package toolchain

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestPostgresToolchainMigrationCASAndImmutableRelease(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repo := NewPostgresRepository(pool)
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	suffix := fmt.Sprintf("%x", time.Now().UnixNano())
	workspace, releaseID, profileID := "ws-"+suffix, "java-"+suffix, "source-"+suffix
	releaseIDs := []string{releaseID}
	if _, err = pool.Exec(t.Context(), "INSERT INTO workspaces(id,name,is_public,created_at,updated_at,organization_id) VALUES($1,$2,false,now(),now(),'00000000-0000-4000-8000-000000000001')", workspace, workspace); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspace_toolchain_policies WHERE workspace_id=$1", workspace)
		_, _ = pool.Exec(context.Background(), "DELETE FROM dependency_source_profiles WHERE id=$1", profileID)
		for _, id := range releaseIDs {
			_, _ = pool.Exec(context.Background(), "DELETE FROM toolchain_releases WHERE id=$1", id)
		}
		_, _ = pool.Exec(context.Background(), "DELETE FROM workspaces WHERE id=$1", workspace)
	})
	now := time.Now().UTC()
	release := Release{ID: releaseID, Kind: Java, Version: "21.0.11", Platform: "linux/arm64", RunnerImageDigest: "sha256:" + strings.Repeat("a", 64), PublishedBy: "test", PublishedAt: now}
	if _, err = repo.PublishRelease(t.Context(), release); err != nil {
		t.Fatal(err)
	}
	if _, err = repo.PublishRelease(t.Context(), release); !errors.Is(err, ErrReleaseExists) {
		t.Fatalf("duplicate=%v", err)
	}
	allowed := []string{releaseID}
	defaults := map[Kind]string{Java: releaseID}
	for _, kind := range orderedKinds {
		if kind == Java {
			continue
		}
		id := string(kind) + "-" + suffix
		releaseIDs = append(releaseIDs, id)
		allowed = append(allowed, id)
		defaults[kind] = id
		if _, err = repo.PublishRelease(t.Context(), Release{ID: id, Kind: kind, Version: "1.0.0", Platform: "linux/arm64", RunnerImageDigest: release.RunnerImageDigest, PublishedBy: "test", PublishedAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	endpoints := map[Kind]string{}
	for _, kind := range orderedKinds {
		endpoints[kind] = "https://packages.example/" + string(kind)
	}
	profile, err := repo.SaveSourceProfile(t.Context(), SourceProfile{ID: profileID, Name: "Enterprise", Endpoints: endpoints, UpdatedBy: "test", UpdatedAt: now}, 0)
	if err != nil || profile.Revision != 1 {
		t.Fatalf("profile=%+v err=%v", profile, err)
	}
	if _, err = repo.SaveSourceProfile(t.Context(), profile, 0); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale=%v", err)
	}
	policy, err := repo.SavePolicy(t.Context(), WorkspacePolicy{WorkspaceID: workspace, AllowedReleaseIDs: allowed, Defaults: defaults, SourceProfileID: profileID, UpdatedBy: "test", UpdatedAt: now}, 0)
	if err != nil || policy.Revision != 1 {
		t.Fatalf("policy=%+v err=%v", policy, err)
	}
	if _, err = repo.SavePolicy(t.Context(), policy, 0); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale policy=%v", err)
	}
}
