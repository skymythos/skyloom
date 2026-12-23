package flowregistry

import (
	"context"
	"errors"
	"fmt"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"testing"
	"time"

	workflowschema "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/schema/workflow"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresRepositoryCASRelease(t *testing.T) {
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
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatalf("migration is not idempotent: %v", err)
	}
	workspaceID := fmt.Sprintf("flow-pg-%x", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_generated_flow_snapshots WHERE workspace_id=$1`, workspaceID)
		_, _ = pool.Exec(t.Context(), `DELETE FROM workflow_flow_definitions WHERE workspace_id=$1`, workspaceID)
	})
	draft, err := repository.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: workspaceID, Name: "postgres-flow", Spec: validSpec()})
	if err != nil || draft.Draft == nil || draft.Draft.Revision != 1 {
		t.Fatalf("SaveDraft()=%#v,%v", draft, err)
	}
	published, err := repository.Publish(t.Context(), PublishRequest{WorkspaceID: workspaceID, Name: "postgres-flow", ExpectedRevision: 1, ExpectedTagRevision: 0, Version: "1.0.0", Notes: "initial", UpdateLatest: true})
	if err != nil || published.Tags["latest"] != "1.0.0" {
		t.Fatalf("Publish()=%#v,%v", published, err)
	}
	if _, err = repository.MoveTag(t.Context(), MoveTagRequest{WorkspaceID: workspaceID, Name: "postgres-flow", Tag: "stable", Version: "1.0.0", ExpectedTagRevision: 0}); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("stale tag=%v", err)
	}

}

func TestPostgresSavedFlowSurvivesReloadAndDelete(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	if err = workflowschema.Migrate(t.Context(), pool); err != nil {
		t.Fatal(err)
	}
	repository, err := NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	checkSavedFlow(t, repository)
	checkPublicFlowVisibility(t, repository)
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
	if err = workflowschema.Migrate(t.Context(), repository.pool); err != nil {
		t.Fatal(err)
	}
	if err = workflowschema.Migrate(t.Context(), repository.pool); err != nil {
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
	old, err := repository.SaveDraft(t.Context(), SaveDraftRequest{WorkspaceID: "audit-space", Name: "migrated", SaveCurrent: true, Spec: validSpec()})
	if err != nil {
		t.Fatal(err)
	}
	// 复原升级前的表结构，保留原有草稿、Release 与标签，再重放迁移。
	if _, err = repository.pool.Exec(t.Context(), `ALTER TABLE workflow_flow_definitions DROP COLUMN created_by, DROP COLUMN updated_by, DROP COLUMN created_at, DROP COLUMN updated_at`); err != nil {
		t.Fatal(err)
	}
	if err := workflowschema.Migrate(t.Context(), repository.pool); err != nil {
		t.Fatal(err)
	}
	ctx := identity.WithPrincipal(t.Context(), auditPrincipal("editor", identity.WorkspaceMember))
	saved, err := repository.SaveDraft(ctx, SaveDraftRequest{WorkspaceID: "audit-space", Name: "migrated", ExpectedRevision: old.Draft.Revision, Spec: validSpec()})
	if err != nil {
		t.Fatal(err)
	}
	if saved.CreatedBy != "" || saved.CreatedAt != "" || saved.UpdatedBy != "editor" || saved.UpdatedAt == "" {
		t.Fatalf("migration claimed old resource: %#v", saved)
	}
	if len(saved.Releases) != len(old.Releases) || saved.Releases[0].Digest != old.Releases[0].Digest || saved.Tags["latest"] != old.Tags["latest"] {
		t.Fatalf("migration lost release/tag content: %#v", saved)
	}
	if err = repository.Delete(ctx, DeleteRequest{WorkspaceID: "audit-space", Name: "migrated", ExpectedDraftRev: saved.Draft.Revision, ExpectedTagRev: old.TagRevision}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unknown creator delete: %v", err)
	}
}

func TestPostgresDeleteAuthorCheckedAfterRowLock(t *testing.T) {
	repository := auditPostgres(t)
	owner := identity.WithPrincipal(t.Context(), auditPrincipal("creator", identity.WorkspaceMember))
	if _, err := repository.SaveDraft(owner, SaveDraftRequest{WorkspaceID: "audit-space", Name: "locked", Spec: validSpec()}); err != nil {
		t.Fatal(err)
	}
	tx, err := repository.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(t.Context()) }()
	if _, err = tx.Exec(t.Context(), `UPDATE workflow_flow_definitions SET created_by='replacement' WHERE workspace_id='audit-space' AND name='locked'`); err != nil {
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
