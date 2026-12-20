package interaction

import (
	"testing"
	"time"
)

func TestItemViewVersionFollowsCommittedSemanticChanges(t *testing.T) {
	ctx, ops := operationStore(t)
	store, err := NewPostgresItemStore(ops.pool)
	if err != nil {
		t.Fatal(err)
	}
	version := func(ws string) string {
		t.Helper()
		value, err := store.itemViewVersion(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if _, err = ops.pool.Exec(ctx, itemsMigration); err != nil {
		t.Fatal(err)
	}
	if version("one") != "" {
		t.Fatal("legacy store issued a version")
	}
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	before, other := version("one"), version("other")
	item := Item{ItemID: "one", WorkspaceID: "one", SourceKind: "task_completion_approval", State: "pending", ObservedAt: time.Now().UTC()}
	upsert := func() {
		t.Helper()
		if err := store.UpsertItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	upsert()
	inserted := version("one")
	if before == "" || inserted == "" || before == inserted || other != version("other") {
		t.Fatal("insert did not invalidate just the affected workspace")
	}
	item.ObservedAt = item.ObservedAt.Add(time.Second)
	upsert()
	if version("one") != inserted {
		t.Fatal("observation heartbeat invalidated a stable view")
	}
	item.Title = "revised"
	upsert()
	edited := version("one")
	if edited == inserted {
		t.Fatal("changed payload retained its previous version")
	}
	tx, err := ops.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM interaction_items WHERE workspace_id='one'`); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tx.Rollback(ctx); err != nil || version("one") != edited {
		t.Fatalf("aborted delete advanced revision: %v", err)
	}
	if _, err = ops.pool.Exec(ctx, `UPDATE interaction_items SET workspace_id='other' WHERE workspace_id='one'`); err != nil {
		t.Fatal(err)
	}
	moved := version("other")
	if version("one") == edited || moved == other {
		t.Fatal("workspace move did not invalidate both views")
	}
	if _, err = ops.pool.Exec(ctx, `DELETE FROM interaction_items WHERE workspace_id='other'`); err != nil || version("other") == moved {
		t.Fatalf("delete did not invalidate view: %v", err)
	}
	previous := version("other")
	if _, err = ops.pool.Exec(ctx, `ALTER TABLE interaction_items DISABLE TRIGGER interaction_item_view_changed`); err != nil || version("other") != "" {
		t.Fatalf("disabled trigger issued version: %v", err)
	}
	if err = store.Migrate(ctx); err != nil || version("other") == previous || version("other") == "" {
		t.Fatalf("reinstall should invalidate old proofs: %v", err)
	}
}
