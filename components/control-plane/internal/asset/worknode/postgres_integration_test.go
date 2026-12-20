package stageregistry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresRepositoryCASAndImmutableRelease(t *testing.T) {
	dsn := pgtest.Isolated(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}
	workspaceID := fmt.Sprintf("worknode-pg-%x", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_stage_definitions WHERE workspace_id=$1`, workspaceID)
	})
	definitions, err := repository.List(t.Context(), workspaceID)
	if err != nil || len(definitions) != 0 {
		t.Fatalf("List()=%d,%v; new workspace must start empty", len(definitions), err)
	}
	spec := Spec{
		Title:        "Review",
		Model:        "task-default",
		Skills:       []string{"skymythos-code-review"},
		MCP:          []string{},
		Subagents:    []SubagentSpec{},
		UnitGate:     "contract-check",
		Timeout:      "45 min",
		Prompt:       "Review the change.",
		AgentRuntime: executionmanifest.AgentRuntime{Name: "codex"},
	}
	draft, err := repository.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: workspaceID, Name: "postgres-worknode", Spec: spec})
	if err != nil || draft.Draft == nil || draft.Draft.Revision != 1 {
		t.Fatalf("SaveDraft()=%#v,%v", draft, err)
	}
	if _, err = repository.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: workspaceID, Name: "postgres-worknode", Spec: spec}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale SaveDraft()=%v", err)
	}
	published, err := repository.Publish(t.Context(), PublishRequest{WorkspaceID: workspaceID, Name: "postgres-worknode", ExpectedRevision: 1, Version: "1.0.0", Notes: "initial", UpdateLatest: true})
	if err != nil || published.Tags["latest"] != "1.0.0" || len(published.Releases) != 1 {
		t.Fatalf("Publish()=%#v,%v", published, err)
	}
	if _, err = repository.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: workspaceID, Name: "postgres-worknode", ExpectedRevision: 0, Spec: spec}); err != nil {
		t.Fatal(err)
	}
	if _, err = repository.Publish(t.Context(), PublishRequest{WorkspaceID: workspaceID, Name: "postgres-worknode", ExpectedRevision: 1, ExpectedTagRev: published.TagRev, Version: "1.0.0", Notes: "duplicate", UpdateLatest: true}); !errors.Is(err, ErrVersionExists) {
		t.Fatalf("immutable release error=%v", err)
	}
	if err = repository.Delete(t.Context(), DeleteRequest{WorkspaceID: workspaceID, Name: "postgres-worknode", ExpectedDraftRev: 1, ExpectedTagRev: published.TagRev}); err != nil {
		t.Fatalf("Delete()=%v", err)
	}
	definitions, err = repository.List(t.Context(), workspaceID)
	if err != nil || len(definitions) != 0 {
		t.Fatalf("List() after Delete() = %#v, %v; deleted WorkNode must stay deleted", definitions, err)
	}
}

func TestNewPostgresRepositoryRejectsNilPool(t *testing.T) {
	if _, err := NewPostgresRepository(nil); !errors.Is(err, ErrInvalid) {
		t.Fatalf("NewPostgresRepository(nil) error=%v", err)
	}
}

func auditPostgres(t *testing.T) *PostgresRepository {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return repository
}

func TestPostgresResourceAuditAndPermissions(t *testing.T) {
	repository := auditPostgres(t)
	checkResourceAudit(t, repository)
	// 新实例重载不得遗失顶层审计。
	reloaded, err := NewPostgresRepository(repository.pool)
	if err != nil {
		t.Fatal(err)
	}
	definitions, err := reloaded.List(t.Context(), "audit-space")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range definitions {
		if value.Name == "lifecycle" && (value.CreatedBy != "creator" || value.UpdatedBy != "editor" || value.CreatedAt == "") {
			t.Fatalf("reload audit: %#v", value)
		}
	}
}

func TestPostgresAuditMigrationPreservesUnknownCreator(t *testing.T) {
	repository := auditPostgres(t)
	old, err := repository.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "audit-space", Name: "migrated", SaveCurrent: true, Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
	if err != nil {
		t.Fatal(err)
	}
	// 复原升级前的表结构，保留原有草稿、Release 与标签，再重放迁移。
	if _, err = repository.pool.Exec(t.Context(), `ALTER TABLE workflow_stage_definitions DROP COLUMN created_by, DROP COLUMN updated_by, DROP COLUMN created_at, DROP COLUMN updated_at`); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), auditPrincipal("editor", identity.WorkspaceMember))
	saved, err := repository.SaveDraft(ctx, SaveDraftRequest{WorkspaceID: "audit-space", Name: "migrated", ExpectedRevision: old.Draft.Revision, Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}})
	if err != nil {
		t.Fatal(err)
	}
	if saved.CreatedBy != "" || saved.CreatedAt != "" || saved.UpdatedBy != "editor" || saved.UpdatedAt == "" {
		t.Fatalf("migration claimed old resource: %#v", saved)
	}
	if len(saved.Releases) != len(old.Releases) || saved.Releases[0].Digest != old.Releases[0].Digest || saved.Tags["latest"] != old.Tags["latest"] {
		t.Fatalf("migration lost release/tag content: %#v", saved)
	}
	if err = repository.Delete(ctx, DeleteRequest{WorkspaceID: "audit-space", Name: "migrated", ExpectedDraftRev: saved.Draft.Revision, ExpectedTagRev: old.TagRev}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown creator delete: %v", err)
	}
}

func TestPostgresDeleteAuthorCheckedAfterRowLock(t *testing.T) {
	repository := auditPostgres(t)
	owner := identity.WithPrincipal(t.Context(), auditPrincipal("creator", identity.WorkspaceMember))
	if _, err := repository.SaveDraft(owner, SaveDraftRequest{WorkspaceID: "audit-space", Name: "locked", Spec: Spec{Title: "Review", Model: "task-default", Prompt: "Review", UnitGate: "contract-check"}}); err != nil {
		t.Fatal(err)
	}
	tx, err := repository.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err = tx.Exec(t.Context(), `UPDATE workflow_stage_definitions SET created_by='replacement' WHERE workspace_id='audit-space' AND name='locked'`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(owner, 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- repository.Delete(ctx, DeleteRequest{WorkspaceID: "audit-space", Name: "locked", ExpectedDraftRev: 1})
	}()
	waitForAuditRowLock(t, repository.pool)
	if err = tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = <-done; !errors.Is(err, ErrForbidden) {
		t.Fatalf("delete used stale creator: %v", err)
	}
}

func TestPostgresMigrationRemovesUnmodifiedDefaultSeedWorkNodes(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), stageRegistryMigration+stageVisibilityMigration+stageAuditMigration); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `
		CREATE TABLE IF NOT EXISTS workflow_flow_definitions (workspace_id TEXT NOT NULL, name TEXT NOT NULL, draft JSONB, tag_revision BIGINT NOT NULL DEFAULT 0, PRIMARY KEY (workspace_id, name));
		CREATE TABLE IF NOT EXISTS workflow_flow_releases (workspace_id TEXT NOT NULL, name TEXT NOT NULL, version TEXT NOT NULL, spec JSONB NOT NULL, digest TEXT NOT NULL, published_at TEXT NOT NULL, notes TEXT NOT NULL, PRIMARY KEY (workspace_id, name, version));
	`); err != nil {
		t.Fatal(err)
	}
	seedLegacyDefaultWorkNodeFixtures(t, pool)
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(t.Context()); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}
	assertDefaultSeedMigrationState(t, repository)
}

func seedLegacyDefaultWorkNodeFixtures(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	seeds := []struct {
		workspace, name, version, title, model, skill, prompt string
	}{
		{"ws-clean", "understand-requirement", "1.2.0", "理解需求", "Claude Sonnet 4.5", "skymythos-product-spec", "Interpret every declared input, extract constraints and acceptance criteria, and produce every output in the injected execution contract."},
		{"ws-clean", "implement-change", "2.4.1", "实现代码", "GPT-5.3 Codex", "skymythos-codegraph", "Implement the responsibility in the injected execution contract, validate the change, and produce every declared output."},
		{"ws-clean", "independent-review", "1.8.0", "独立审查", "GPT-5.3 Codex", "skymythos-code-review", "Review the declared inputs independently and report findings through every output in the injected execution contract."},
		{"ws-clean", "prepare-delivery", "1.3.2", "整理交付", "Claude Sonnet 4.5", "skymythos-mr-delivery", "Prepare the requested delivery from all declared inputs and produce every output in the injected execution contract."},
		{"ws-draft", "understand-requirement", "1.2.0", "理解需求", "Claude Sonnet 4.5", "skymythos-product-spec", "Interpret every declared input, extract constraints and acceptance criteria, and produce every output in the injected execution contract."},
		{"ws-author", "implement-change", "2.4.1", "实现代码", "GPT-5.3 Codex", "skymythos-codegraph", "Implement the responsibility in the injected execution contract, validate the change, and produce every declared output."},
		{"ws-public", "independent-review", "1.8.0", "独立审查", "GPT-5.3 Codex", "skymythos-code-review", "Review the declared inputs independently and report findings through every output in the injected execution contract."},
		{"ws-flow-draft", "prepare-delivery", "1.3.2", "整理交付", "Claude Sonnet 4.5", "skymythos-mr-delivery", "Prepare the requested delivery from all declared inputs and produce every output in the injected execution contract."},
		{"ws-flow-rel", "understand-requirement", "1.2.0", "理解需求", "Claude Sonnet 4.5", "skymythos-product-spec", "Interpret every declared input, extract constraints and acceptance criteria, and produce every output in the injected execution contract."},
	}
	for _, s := range seeds {
		skills := []string{s.skill}
		if s.name == "implement-change" {
			skills = []string{"skymythos-codegraph", "skymythos-tdd"}
		}
		spec := Spec{Title: s.title, Model: s.model, Skills: skills, MCP: []string{}, Subagents: []SubagentSpec{}, UnitGate: "contract-check", Timeout: "45 min", Prompt: s.prompt}
		rawSpec, err := json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		digest, err := specDigest(spec)
		if err != nil {
			t.Fatal(err)
		}
		insertLegacyDefaultWorkNode(t, pool, s.workspace, s.name, s.version, rawSpec, digest)
	}
	seedLegacyWorkNodeProtections(t, pool)
}

func insertLegacyDefaultWorkNode(t *testing.T, pool *pgxpool.Pool, workspace, name, version string, rawSpec []byte, digest string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `INSERT INTO workflow_stage_definitions(workspace_id,name,tag_revision) VALUES($1,$2,1)`, workspace, name); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO workflow_stage_releases(workspace_id,name,version,spec,digest,published_at,notes) VALUES($1,$2,$3,$4,$5,$6,'当前稳定版本')`, workspace, name, version, rawSpec, digest, time.Now().UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `INSERT INTO workflow_stage_tags(workspace_id,name,tag,version) VALUES($1,$2,'latest',$3)`, workspace, name, version); err != nil {
		t.Fatal(err)
	}
}

func seedLegacyWorkNodeProtections(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	for _, query := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE workflow_stage_definitions SET draft='{"revision":1,"updatedAt":"2026-11-22T00:00:00Z","spec":{"title":"Edited"}}'::jsonb WHERE workspace_id='ws-draft' AND name='understand-requirement'`, nil},
		{`UPDATE workflow_stage_definitions SET created_by='alice' WHERE workspace_id='ws-author' AND name='implement-change'`, nil},
		{`UPDATE workflow_stage_definitions SET scope='public' WHERE workspace_id='ws-public' AND name='independent-review'`, nil},
		{`INSERT INTO workflow_flow_definitions(workspace_id,name,draft) VALUES('ws-flow-draft','draft-flow','{"revision":1,"updatedAt":"2026-11-22T00:00:00Z","spec":{"title":"Flow","worknodes":[{"id":"deliver","title":"Deliver","kind":"template","template":{"name":"prepare-delivery"}}]}}'::jsonb)`, nil},
		{`INSERT INTO workflow_flow_definitions(workspace_id,name) VALUES('ws-flow-rel','released-flow')`, nil},
		{`INSERT INTO workflow_flow_releases(workspace_id,name,version,spec,digest,published_at,notes) VALUES('ws-flow-rel','released-flow','1.0.0','{"title":"Flow","worknodes":[{"id":"req","title":"Req","kind":"template","template":{"name":"understand-requirement"}}]}'::jsonb,'digest','2026-11-22T00:00:00Z','n')`, nil},
	} {
		if _, err := pool.Exec(t.Context(), query.sql, query.args...); err != nil {
			t.Fatal(err)
		}
	}
}

func assertDefaultSeedMigrationState(t *testing.T, repository *PostgresRepository) {
	t.Helper()
	var deletionsExists bool
	if err := repository.pool.QueryRow(t.Context(), `SELECT to_regclass('workflow_stage_deletions') IS NOT NULL`).Scan(&deletionsExists); err != nil || deletionsExists {
		t.Fatalf("workflow_stage_deletions still exists=%v err=%v", deletionsExists, err)
	}
	clean, err := repository.List(t.Context(), "ws-clean")
	if err != nil {
		t.Fatal(err)
	}
	for _, def := range clean {
		if def.WorkspaceID == "ws-clean" {
			t.Fatalf("unmodified default seed in ws-clean survived migration: %#v", def)
		}
	}
	for _, preserved := range []struct{ workspace, name string }{
		{"ws-draft", "understand-requirement"},
		{"ws-author", "implement-change"},
		{"ws-public", "independent-review"},
		{"ws-flow-draft", "prepare-delivery"},
		{"ws-flow-rel", "understand-requirement"},
	} {
		var count int
		if err := repository.pool.QueryRow(t.Context(), `SELECT count(*) FROM workflow_stage_definitions WHERE workspace_id=$1 AND name=$2`, preserved.workspace, preserved.name).Scan(&count); err != nil || count != 1 {
			t.Fatalf("protected WorkNode (%s, %s) count=%d err=%v", preserved.workspace, preserved.name, count, err)
		}
	}
}

func waitForAuditRowLock(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var blocked bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock')`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("delete did not wait on locked definition")
		case <-ticker.C:
		}
	}
}
