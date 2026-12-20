package skillsync

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
)

func TestNewPostgresRepositoryRejectsNilPool(t *testing.T) {
	t.Parallel()
	if _, err := NewPostgresRepository(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("NewPostgresRepository(nil) error = %v", err)
	}
}

func TestPostgresRepositorySourceSnapshotAndCommitSyncCAS(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	identityRepository := identity.NewPostgresRepository(pool)
	if err := identityRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	workspaceID := uuid.NewString()
	if err := identityRepository.CreateWorkspace(t.Context(), identity.Workspace{ID: workspaceID, Name: "Skill source origin", CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	gitRepository := gitconnector.NewPostgresRepository(pool)
	if err := gitRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}

	suffix := strings.ReplaceAll(time.Now().UTC().Format("150405.000000000"), ".", "")
	connectorID := "skill-sync-git-" + suffix
	sourceID := "skill-sync-source-" + suffix
	if _, err := gitRepository.SaveConnector(t.Context(), gitconnector.Connector{
		ID: connectorID, Name: "Skill Sync Test", Provider: gitconnector.ProviderGitHub,
		BaseURL: "https://" + suffix + ".example.test", APIBaseURL: "https://" + suffix + ".example.test/api", Enabled: true,
	}, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM skill_sync_sources WHERE id=$1`, sourceID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM git_connectors WHERE id=$1`, connectorID)
	})

	source := Source{
		CredentialSource: "anonymous",
		ID:               sourceID, GitServiceID: connectorID, Repository: "org/skills", Ref: "main", DiscoveryRoot: "skills",
		IncludePaths: []string{"skills/**"}, ExcludePatterns: []string{"skills/examples/**"},
		Scope: ScopePublic, WorkspaceID: workspaceID, OwnerUserID: "source-author", Owner: "Platform Team", PollInterval: 15 * time.Minute,
	}
	source, err = repository.SaveSource(t.Context(), source, 0)
	if err != nil || source.Revision != 1 {
		t.Fatalf("SaveSource() = %#v, %v", source, err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatalf("repeat migration over public source with origin: %v", err)
	}
	loaded, err := repository.GetSource(t.Context(), source.ID)
	if err != nil || loaded.WorkspaceID != workspaceID || loaded.OwnerUserID != "source-author" || loaded.Owner != "Platform Team" || len(loaded.IncludePaths) != 1 || loaded.ExcludePatterns[0] != "skills/examples/**" {
		t.Fatalf("GetSource() = %#v, %v", loaded, err)
	}
	listed, err := repository.ListSources(t.Context())
	if err != nil || !containsSource(listed, source.ID) {
		t.Fatalf("ListSources() missing %q: %#v, %v", source.ID, listed, err)
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	firstBinding := Binding{SourceID: source.ID, CapabilityID: "skill-first-" + suffix, Path: "skills/first", Name: "first", State: BindingActive, ResolvedCommit: "aaaaaaaa", BundleSHA256: "bundle-a", Version: "1.0.0", UpdatedAt: now}
	firstRun := SyncRun{ID: "run-first-" + suffix, SourceID: source.ID, ResolvedCommit: "aaaaaaaa", StartedAt: now, FinishedAt: now.Add(time.Second), Items: []SyncItem{{Path: firstBinding.Path, Name: firstBinding.Name, CapabilityID: firstBinding.CapabilityID, Version: firstBinding.Version, Status: ItemPublished}}}
	source.LastSyncAt, source.LastSuccessAt = &firstRun.FinishedAt, &firstRun.FinishedAt
	if err := repository.CommitSync(t.Context(), source, []Binding{firstBinding}, firstRun, source.Revision); err != nil {
		t.Fatal(err)
	}
	source, err = repository.GetSource(t.Context(), source.ID)
	if err != nil || source.Revision != 2 || source.LastSuccessAt == nil {
		t.Fatalf("source after CommitSync = %#v, %v", source, err)
	}
	bindings, err := repository.ListBindings(t.Context(), source.ID)
	if err != nil || len(bindings) != 1 || bindings[0].CapabilityID != firstBinding.CapabilityID {
		t.Fatalf("bindings = %#v, %v", bindings, err)
	}
	runs, err := repository.ListRuns(t.Context(), source.ID)
	if err != nil || len(runs) != 1 || len(runs[0].Items) != 1 || runs[0].Items[0].Status != ItemPublished {
		t.Fatalf("runs = %#v, %v", runs, err)
	}

	type candidate struct {
		binding Binding
		run     SyncRun
	}
	candidates := []candidate{
		{
			binding: Binding{SourceID: source.ID, CapabilityID: "skill-a-" + suffix, Path: "skills/a", Name: "a", State: BindingActive, ResolvedCommit: "bbbbbbbb", BundleSHA256: "bundle-b", Version: "1.1.0", UpdatedAt: now.Add(2 * time.Second)},
			run:     SyncRun{ID: "run-a-" + suffix, SourceID: source.ID, ResolvedCommit: "bbbbbbbb", StartedAt: now.Add(2 * time.Second), FinishedAt: now.Add(3 * time.Second), Items: []SyncItem{{Path: "skills/a", Name: "a", Status: ItemPublished}}},
		},
		{
			binding: Binding{SourceID: source.ID, CapabilityID: "skill-b-" + suffix, Path: "skills/b", Name: "b", State: BindingActive, ResolvedCommit: "cccccccc", BundleSHA256: "bundle-c", Version: "2.0.0", UpdatedAt: now.Add(2 * time.Second)},
			run:     SyncRun{ID: "run-b-" + suffix, SourceID: source.ID, ResolvedCommit: "cccccccc", StartedAt: now.Add(2 * time.Second), FinishedAt: now.Add(3 * time.Second), Items: []SyncItem{{Path: "skills/b", Name: "b", Status: ItemPublished}}},
		},
	}
	results := make(chan error, len(candidates))
	var wait sync.WaitGroup
	for _, value := range candidates {
		wait.Add(1)
		go func(value candidate) {
			defer wait.Done()
			results <- repository.CommitSync(context.Background(), source, []Binding{value.binding}, value.run, source.Revision)
		}(value)
	}
	wait.Wait()
	close(results)
	succeeded, conflicted := 0, 0
	for result := range results {
		if result == nil {
			succeeded++
		} else if errors.Is(result, ErrRevision) {
			conflicted++
		} else {
			t.Fatalf("concurrent CommitSync error = %v", result)
		}
	}
	if succeeded != 1 || conflicted != 1 {
		t.Fatalf("CAS outcomes succeeded=%d conflicted=%d", succeeded, conflicted)
	}
	bindings, err = repository.ListBindings(t.Context(), source.ID)
	if err != nil || len(bindings) != 1 || bindings[0].Name != "a" && bindings[0].Name != "b" {
		t.Fatalf("bindings after CAS = %#v, %v", bindings, err)
	}
	runs, err = repository.ListRuns(t.Context(), source.ID)
	if err != nil || len(runs) != 2 {
		t.Fatalf("runs after CAS = %#v, %v; failed transaction must not persist its run", runs, err)
	}
	if (bindings[0].Name == "a") != (runs[1].ID == "run-a-"+suffix) {
		t.Fatalf("binding/run transaction was not atomic: binding=%#v run=%#v", bindings[0], runs[1])
	}
}

func containsSource(values []Source, id string) bool {
	for _, value := range values {
		if value.ID == id {
			return true
		}
	}
	return false
}

func TestPostgresMigrationUpgradesLegacyGitSourceScope(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := identity.NewPostgresRepository(pool).Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	gitRepository := gitconnector.NewPostgresRepository(pool)
	if err := gitRepository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	_, err = gitRepository.SaveConnector(t.Context(), gitconnector.Connector{
		ID: "legacy-git", Name: "Legacy Git", Provider: gitconnector.ProviderGitHub,
		BaseURL: "https://legacy.example.test", APIBaseURL: "https://legacy.example.test/api", Enabled: true,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Exec(t.Context(), `CREATE TABLE skill_sync_sources (
		id text PRIMARY KEY,
		git_service_id text NOT NULL REFERENCES git_connectors(id) ON DELETE RESTRICT,
		repository text NOT NULL,
		git_ref text NOT NULL,
		discovery_root text NOT NULL,
		include_paths jsonb NOT NULL DEFAULT '[]'::jsonb,
		exclude_patterns jsonb NOT NULL DEFAULT '[]'::jsonb,
		scope text NOT NULL CHECK (scope IN ('self', 'public', 'workspace_private')),
		workspace_id text NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		owner text NOT NULL DEFAULT '',
		poll_interval_ns bigint NOT NULL CHECK (poll_interval_ns BETWEEN 300000000000 AND 86400000000000),
		paused boolean NOT NULL DEFAULT false,
		revision bigint NOT NULL CHECK (revision > 0),
		last_sync_at timestamptz NULL,
		last_success_at timestamptz NULL,
		last_error text NOT NULL DEFAULT '',
		updated_at timestamptz NOT NULL DEFAULT now(),
		CHECK ((scope IN ('self','public') AND workspace_id IS NULL)
			OR (scope = 'workspace_private' AND workspace_id IS NOT NULL))
	);
	INSERT INTO skill_sync_sources(id, git_service_id, repository, git_ref, discovery_root, scope, owner, poll_interval_ns, revision)
	VALUES ('legacy-source', 'legacy-git', 'org/legacy', 'main', 'skills', 'public', 'Platform', 900000000000, 1),
		('personal-source', 'legacy-git', 'org/personal', 'main', 'skills', 'self', 'Alice', 900000000000, 1),
		('converted-source', 'legacy-git', 'org/converted', 'main', 'skills', 'public', 'Alice', 900000000000, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), skillSyncMigration+`
		INSERT INTO skill_sync_bindings (source_id,path,capability_id,name,state,updated_at)
		VALUES ('personal-source','skills/review','self:alice:skill:review','review','active',now()),
			('converted-source','skills/previous','self:alice:skill:previous','previous','active',now());
		INSERT INTO skill_sync_runs (id,source_id,started_at,finished_at)
		VALUES ('personal-run','personal-source',now(),now());
		INSERT INTO skill_sync_run_items (run_id,ordinal,path,capability_id,status)
		VALUES ('personal-run',0,'skills/review','self:alice:skill:review','published');
	`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := repository.Migrate(t.Context()); err != nil {
			t.Fatalf("upgrade legacy Git source: %v", err)
		}
	}
	legacy, err := repository.GetSource(t.Context(), "legacy-source")
	if err != nil || legacy.Scope != ScopePublic || legacy.OwnerUserID != "" || legacy.Owner != "Platform" {
		t.Fatalf("legacy Git source after upgrade = %#v, %v", legacy, err)
	}
	for _, id := range []string{"personal-source", "converted-source"} {
		if _, err = repository.GetSource(t.Context(), id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("retired sync source %s persisted: %v", id, err)
		}
	}
	for _, table := range []string{"skill_sync_bindings", "skill_sync_runs", "skill_sync_run_items"} {
		var count int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("leftover records in %s: %d, %v", table, count, err)
		}
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO skill_sync_sources(id, git_service_id, repository, git_ref, discovery_root, scope, owner, poll_interval_ns, revision)
		VALUES ('personal-source', 'legacy-git', 'org/personal', 'main', 'skills', 'self', 'Alice', 900000000000, 1)`); err == nil {
		t.Fatal("database accepted retired sync scope")
	}
}
