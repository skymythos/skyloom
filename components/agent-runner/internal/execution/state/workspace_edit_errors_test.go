package state

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestWorkspaceEditDatabaseErrorsRemainVisible(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	if err := store.InvalidateWorkspaceGrants(context.Background()); err != nil {
		t.Fatalf("empty owner startup invalidation failed: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.QueryWorkspaceControl(context.Background(), "missing", time.Now()); err == nil || errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("closed database failure was hidden as an empty result: %v", err)
	}

}

func TestWorkspaceCorruptResourceDocumentsPropagateDatabaseErrors(t *testing.T) {
	store, _ := openWorkspaceEditStore(t)
	resource := registerEditResource(t, store, "resource-a")
	if _, err := store.db.Exec(`UPDATE workspace_edit_resources SET document=? WHERE id=?`, []byte("not-json"), resource.ID); err != nil {
		t.Fatal(err)
	}
	for name, call := range map[string]func() error{
		"query": func() error {
			_, err := store.QueryWorkspaceControl(context.Background(), resource.ID, time.Now())
			return err
		},
		"invalidation": func() error { return store.InvalidateWorkspaceGrants(context.Background()) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s hid corrupt resource document", name)
		}
	}
}

func TestWorkspaceEditErrorExposesStableCode(t *testing.T) {
	if got := editFailure("grant_stale").Error(); got != "grant_stale" {
		t.Fatalf("WorkspaceEditError.Error() = %q", got)
	}
}
