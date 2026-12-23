package projectmemory

import (
	"errors"
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestStoreBackendDisabledItemsVisibleAndRestorable(t *testing.T) {
	backend, err := newTestBackend(t, testConfig{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	scope := Scope{UserID: "alice", WorkspaceID: "ws", ProjectID: "proj"}

	v1, err := backend.ApplyProjectMemory(ctx, Command{
		Operation:      "project.memory.upsert",
		Scope:          scope,
		IdempotencyKey: "create-1",
		Memory: api.ProjectMemory{
			ID:        "mem-alpha",
			ProjectID: scope.ProjectID,
			Title:     "发布策略",
			Content:   "先跑冒烟再发布。",
		},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	v2, err := backend.ApplyProjectMemory(ctx, Command{
		Operation:        "project.memory.upsert",
		Scope:            scope,
		ExpectedRevision: v1.Revision,
		IdempotencyKey:   "edit-2",
		Memory: api.ProjectMemory{
			ID:        "mem-alpha",
			ProjectID: scope.ProjectID,
			Title:     "发布策略 v2",
			Content:   "先跑冒烟与全量回归再发布。",
		},
	})
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	v3, err := backend.ApplyProjectMemory(ctx, Command{
		Operation:        "project.memory.upsert",
		Scope:            scope,
		ExpectedRevision: v2.Revision,
		IdempotencyKey:   "disable-3",
		Memory: api.ProjectMemory{
			ID:        "mem-alpha",
			ProjectID: scope.ProjectID,
			Title:     v2.Title,
			Content:   v2.Content,
			Disabled:  true,
		},
	})
	if err != nil || !v3.Disabled {
		t.Fatalf("disable: %+v err=%v", v3, err)
	}

	// Default state ("") and "all" must include disabled entries; "enabled" must exclude them; "disabled" must include them.
	for _, state := range []string{"", "all", "disabled"} {
		page, err := backend.PageProjectMemories(ctx, scope, PageQuery{State: state})
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != "mem-alpha" || !page.Items[0].Disabled {
			t.Fatalf("PageProjectMemories(state=%q) = %+v, err=%v", state, page, err)
		}
	}
	enabledPage, err := backend.PageProjectMemories(ctx, scope, PageQuery{State: "enabled"})
	if err != nil || len(enabledPage.Items) != 0 {
		t.Fatalf("PageProjectMemories(state=enabled) = %+v, err=%v", enabledPage, err)
	}
	allList, err := backend.ListProjectMemories(ctx, scope, true)
	if err != nil || len(allList) != 1 || !allList[0].Disabled {
		t.Fatalf("ListProjectMemories(true) = %+v, err=%v", allList, err)
	}

	// History must be readable even while disabled, and restoring preserves disabled=true.
	hist, err := backend.HistoryProjectMemory(ctx, scope, "mem-alpha", "", 20)
	if err != nil || len(hist.Items) != 3 {
		t.Fatalf("HistoryProjectMemory = %+v, err=%v", hist, err)
	}
	if hist.Items[0].Title != "发布策略" || hist.Items[0].Content != "先跑冒烟再发布。" {
		t.Fatalf("unexpected v1 history entry: %+v", hist.Items[0])
	}

	// Stale expectedRevision returns ErrConflict.
	if _, err := backend.RestoreProjectMemory(ctx, scope, "mem-alpha", v1.Revision, v2.Revision, "restore-stale"); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale expectedRevision, got %v", err)
	}

	// Valid restore creates v4 with v1 title/content while keeping disabled=true.
	restored, err := backend.RestoreProjectMemory(ctx, scope, "mem-alpha", v1.Revision, v3.Revision, "restore-v1")
	if err != nil {
		t.Fatalf("RestoreProjectMemory: %v", err)
	}
	if restored.Title != "发布策略" || restored.Content != "先跑冒烟再发布。" || !restored.Disabled || restored.Revision <= v3.Revision {
		t.Fatalf("unexpected restored entry: %+v", restored)
	}

	// Idempotent replay with same key returns the same restored entry.
	replayed, err := backend.RestoreProjectMemory(ctx, scope, "mem-alpha", v1.Revision, v3.Revision, "restore-v1")
	if err != nil || replayed.Revision != restored.Revision || replayed.Content != restored.Content {
		t.Fatalf("expected idempotent replay, got %+v err=%v", replayed, err)
	}

	// Re-enable disabled item after finding it via disabled listing.
	reenabled, err := backend.ApplyProjectMemory(ctx, Command{
		Operation:        "project.memory.upsert",
		Scope:            scope,
		ExpectedRevision: restored.Revision,
		IdempotencyKey:   "reenable-5",
		Memory: api.ProjectMemory{
			ID:        restored.ID,
			ProjectID: scope.ProjectID,
			Title:     restored.Title,
			Content:   restored.Content,
			Disabled:  false,
		},
	})
	if err != nil || reenabled.Disabled {
		t.Fatalf("re-enable failed: %+v err=%v", reenabled, err)
	}
}
