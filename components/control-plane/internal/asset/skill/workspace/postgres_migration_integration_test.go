package skillworkspace

import (
	"errors"
	"testing"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresMigrationUpgradesLegacyDraftScope(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	_, err = pool.Exec(t.Context(), `CREATE TABLE skill_workspace_drafts (
		id text PRIMARY KEY,
		scope text NOT NULL CHECK (scope IN ('self', 'public', 'workspace_private')),
		workspace_id text NULL,
		name text NOT NULL,
		draft jsonb NOT NULL,
		revision bigint NOT NULL CHECK (revision > 0),
		updated_at timestamptz NOT NULL,
		CONSTRAINT skill_workspace_scope_workspace CHECK (
			(scope IN ('self','public') AND workspace_id IS NULL) OR
			(scope = 'workspace_private' AND workspace_id IS NOT NULL))
	);
	CREATE UNIQUE INDEX skill_workspace_identity ON skill_workspace_drafts(scope, COALESCE(workspace_id, ''), name);
	INSERT INTO skill_workspace_drafts(id, scope, name, draft, revision, updated_at)
	VALUES ('legacy', 'public', 'legacy', '{"id":"legacy","scope":"public","name":"legacy"}', 1, now()),
		('personal', 'self', 'review', '{"id":"personal","scope":"self"}', 1, now()),
		('self:alice:skill:previous', 'public', 'previous', '{"scope":"public"}', 1, now())`)
	if err != nil {
		t.Fatal(err)
	}
	repository := NewPostgresRepository(pool)
	for range 2 {
		if err := repository.Migrate(t.Context()); err != nil {
			t.Fatalf("upgrade legacy Skill drafts: %v", err)
		}
	}
	legacy, err := repository.Load(t.Context(), "legacy")
	if err != nil || legacy.Scope != capabilityregistry.ScopePublic || legacy.Revision != 1 {
		t.Fatalf("legacy Skill draft after upgrade = %#v, %v", legacy, err)
	}
	for _, id := range []string{"personal", "self:alice:skill:previous"} {
		if _, err = repository.Load(t.Context(), id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("retired draft %s persisted: %v", id, err)
		}
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO skill_workspace_drafts (id, scope, name, draft, revision, updated_at)
		VALUES ('personal', 'self', 'review', '{"id":"personal","scope":"self"}', 1, now())`); err == nil {
		t.Fatal("database accepted retired draft scope")
	}
}
