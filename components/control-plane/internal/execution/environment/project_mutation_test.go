package executionenvironment

import (
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/pgtest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestProjectBindingPurgeFencePreservesOtherScopes(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), pgtest.Isolated(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := &PostgresStore{Pool: pool}
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `CREATE TABLE workspace_agent_project_purges(user_id text,workspace_id text,project_id text,conversation_ids text[] NOT NULL DEFAULT '{}')`); err != nil {
		t.Fatal(err)
	}
	if err = store.Bind(t.Context(), "owner", "project", "p", Binding{WorkspaceID: "ws"}); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `INSERT INTO workspace_agent_project_purges(user_id,workspace_id,project_id,conversation_ids) VALUES('owner','ws','p',ARRAY['c'])`); err != nil {
		t.Fatal(err)
	}
	if err = store.Bind(t.Context(), "owner", "project", "p", Binding{WorkspaceID: "ws"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("blocked project=%v", err)
	}
	if err = store.Bind(t.Context(), "owner", "conversation", "c", Binding{WorkspaceID: "ws"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("conversation tombstone ignored %v", err)
	}
	if err = store.Bind(t.Context(), "other", "conversation", "c", Binding{WorkspaceID: "ws"}); err != nil {
		t.Fatalf("other owner blocked %v", err)
	}
	if err = store.Bind(t.Context(), "owner", "project", "other", Binding{WorkspaceID: "ws"}); err != nil {
		t.Fatalf("other project=%v", err)
	}
}
