package interaction

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

type itemTestSource struct{ unavailable, forbidden, resolved bool }

func (s *itemTestSource) AuthorizeItem(context.Context, Scope, Item) error {
	if s.forbidden {
		return ErrForbidden
	}
	return nil
}
func (s *itemTestSource) RefreshItem(_ context.Context, item Item) (Item, error) {
	if s.unavailable {
		return Item{}, ErrUnavailable
	}
	if s.resolved {
		item.State = "resolved"
		item.Actions = []Action{}
	}
	item.ObservedAt = time.Now().UTC()
	return item, nil
}
func TestPostgresItemsPaginationStaleAndDurableResolved(t *testing.T) {
	ctx, operations := operationStore(t)
	store, _ := NewPostgresItemStore(operations.pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	source := &itemTestSource{}
	service := &ItemService{store: store, sources: map[string]ItemSource{"task": source}, authorize: func(context.Context, Scope) error { return nil }}
	for n := range 205 {
		item := Item{ItemID: fmt.Sprintf("item-%03d", n), WorkspaceID: "workspace", SourceKind: "task", SourceRef: SourceRef{ResourceID: "task-1"}, State: "pending", ObservedAt: time.Now().UTC(), Freshness: "fresh", Actions: []Action{{ActionID: "approve"}}}
		if err := store.UpsertItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	scope := Scope{"workspace", "actor"}
	cursor := ""
	total := 0
	for {
		page, err := service.List(ctx, scope, ListOptions{Limit: 40, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if page.Count != nil || page.Coverage != "partial" || page.KnownCount != len(page.Items) {
			t.Fatalf("exaggerated coverage: %+v", page)
		}
		total += len(page.Items)
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	if total != 205 {
		t.Fatalf("only enumerated %d", total)
	}
	page, _ := service.List(ctx, scope, ListOptions{Limit: 2})
	if _, err := service.List(ctx, Scope{"other", "actor"}, ListOptions{Limit: 2, Cursor: page.NextCursor}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cross workspace cursor: %v", err)
	}
	source.unavailable = true
	stale, err := service.GetItem(ctx, scope, "item-000")
	if err != nil || stale.Freshness != "stale" || len(stale.Actions) != 0 {
		t.Fatalf("stale enabled: %+v %v", stale, err)
	}
	source.unavailable = false
	source.resolved = true
	resolved, err := service.GetItem(ctx, scope, "item-000")
	if err != nil || resolved.State != "resolved" {
		t.Fatalf("unresolved: %+v %v", resolved, err)
	}
	source.unavailable = true
	restored, _ := NewPostgresItemStore(operations.pool)
	service.store = restored
	resolved, err = service.GetItem(ctx, scope, "item-000")
	if err != nil || resolved.State != "resolved" {
		t.Fatalf("lost terminal: %+v %v", resolved, err)
	}
	stored, _, _ := restored.ListStoredItems(ctx, "workspace", ListOptions{Limit: 100})
	for _, item := range stored {
		if item.ItemID == "item-000" {
			t.Fatal("resolved remains pending")
		}
	}
	source.forbidden = true
	if _, err = service.GetItem(ctx, scope, "item-000"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revocation bypassed: %v", err)
	}
}
func TestPostgresItemEventActivationIsPersistentAndAtomic(t *testing.T) {
	ctx, operations := operationStore(t)
	store, _ := NewPostgresItemStore(operations.pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var activation time.Time
	if err := operations.pool.QueryRow(ctx, `SELECT activated_at FROM interaction_activation WHERE source_kind='task_completion_approval'`).Scan(&activation); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		id        string
		requested time.Time
	}{{"historical", activation.Add(-time.Hour)}, {"live", activation.Add(time.Second)}} {
		item := Item{ItemID: test.id, WorkspaceID: "ws", SourceKind: "task_completion_approval", RecipientUserID: "owner", RequestedAt: test.requested, ObservedAt: time.Now().UTC(), State: "pending"}
		for range 2 {
			if err := store.UpsertItem(ctx, item); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var activationAgain time.Time
	_ = operations.pool.QueryRow(ctx, `SELECT activated_at FROM interaction_activation WHERE source_kind='task_completion_approval'`).Scan(&activationAgain)
	if !activation.Equal(activationAgain) {
		t.Fatal("activation moved on restart")
	}
	events, err := store.PendingItemEvents(ctx, 10)
	if err != nil || len(events) != 1 || events[0].ItemID != "live" || events[0].RecipientUserID != "owner" {
		t.Fatalf("events=%+v %v", events, err)
	}
	if err = store.CompleteItemEvent(ctx, events[0].EventID); err != nil {
		t.Fatal(err)
	}
	events, err = store.PendingItemEvents(ctx, 10)
	if err != nil || len(events) != 0 {
		t.Fatalf("completed events=%+v %v", events, err)
	}
	// 原子回滚：事件写入失败时不能留下已经被认为投影成功的首次事项。
	if _, err = operations.pool.Exec(ctx, `ALTER TABLE interaction_item_events ADD CONSTRAINT reject_owner CHECK(recipient_user_id<>'reject')`); err != nil {
		t.Fatal(err)
	}
	err = store.UpsertItem(ctx, Item{ItemID: "rollback", WorkspaceID: "ws", SourceKind: "task_completion_approval", RecipientUserID: "reject", RequestedAt: activation.Add(time.Second), ObservedAt: time.Now().UTC(), State: "pending"})
	if err == nil {
		t.Fatal("expected event constraint failure")
	}
	if _, err = store.GetStoredItem(ctx, "ws", "rollback"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("partial item committed: %v", err)
	}
}

type notFoundItemSource struct{}

func (notFoundItemSource) AuthorizeItem(context.Context, Scope, Item) error { return ErrNotFound }
func (notFoundItemSource) RefreshItem(_ context.Context, item Item) (Item, error) {
	return item, nil
}

func TestPostgresInvalidateResourceAndSelfHealNotFound(t *testing.T) {
	ctx, operations := operationStore(t)
	store, _ := NewPostgresItemStore(operations.pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(-time.Minute).UTC()
	if _, err := operations.pool.Exec(ctx, `UPDATE interaction_activation SET activated_at=$1 WHERE source_kind='task_completion_approval'`, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, item := range []Item{
		{ItemID: "deleted-task-item", WorkspaceID: "ws", SourceKind: "task_completion_approval", SourceRef: SourceRef{ResourceID: "task-deleted"}, RecipientUserID: "owner", RequestedAt: now, ObservedAt: now, State: "pending", Actions: []Action{{ActionID: "approve"}}},
		{ItemID: "self-heal-item", WorkspaceID: "ws", SourceKind: "task_completion_approval", SourceRef: SourceRef{ResourceID: "task-missing"}, RecipientUserID: "owner", RequestedAt: now, ObservedAt: now, State: "pending", Actions: []Action{{ActionID: "approve"}}},
	} {
		if err := store.UpsertItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.InvalidateResource(ctx, "ws", "task_completion_approval", "task-deleted", now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.InvalidateResource(ctx, "ws", "task_completion_approval", "task-deleted", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	invalidated, err := store.GetStoredItem(ctx, "ws", "deleted-task-item")
	if err != nil || invalidated.State != "invalidated" || len(invalidated.Actions) != 0 {
		t.Fatalf("InvalidateResource failed: %+v %v", invalidated, err)
	}
	events, err := store.PendingItemEvents(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var gotRev2 bool
	for _, ev := range events {
		if ev.SourceKey == "deleted-task-item" && ev.Revision == 2 {
			gotRev2 = true
		}
	}
	if !gotRev2 {
		t.Fatalf("missing revision=2 event after InvalidateResource: %+v", events)
	}
	service := &ItemService{store: store, sources: map[string]ItemSource{"task_completion_approval": notFoundItemSource{}}, authorize: func(context.Context, Scope) error { return nil }}
	page, err := service.List(ctx, Scope{"ws", "owner"}, ListOptions{Limit: 10})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("not-found item leaked into list: %+v %v", page, err)
	}
	healed, err := store.GetStoredItem(ctx, "ws", "self-heal-item")
	if err != nil || healed.State != "invalidated" || len(healed.Actions) != 0 {
		t.Fatalf("List did not self-heal deleted resource: %+v %v", healed, err)
	}
}

func TestPostgresItemEventsDeferDoesNotBlockOtherEventsAndResultsAreVersioned(t *testing.T) {
	ctx, operations := operationStore(t)
	store, _ := NewPostgresItemStore(operations.pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	requested := time.Now().Add(time.Second).UTC()
	first := Item{ItemID: "first", WorkspaceID: "ws", SourceKind: "task_completion_approval", RecipientUserID: "owner", RequestedAt: requested, ObservedAt: time.Now().UTC(), State: "pending"}
	second := first
	second.ItemID = "second"
	for _, item := range []Item{first, second} {
		if err := store.UpsertItem(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	firstPage, err := store.PendingItemEvents(ctx, 1)
	if err != nil || len(firstPage) != 1 {
		t.Fatalf("first page %+v %v", firstPage, err)
	}
	if err = store.DeferItemEvent(ctx, firstPage[0].EventID); err != nil {
		t.Fatal(err)
	}
	// 新 store模拟重启，退避水位必须继续生效。
	reopened, _ := NewPostgresItemStore(operations.pool)
	ready, err := reopened.PendingItemEvents(ctx, 1)
	if err != nil || len(ready) != 1 || ready[0].EventID == firstPage[0].EventID {
		t.Fatalf("failed event starved queue: %+v %v", ready, err)
	}
	first.State = "resolved"
	first.ObservedAt = time.Now().UTC()
	first.RecipientUserID = "new-owner-must-not-retarget"
	for range 2 {
		if err = store.UpsertItem(ctx, first); err != nil {
			t.Fatal(err)
		}
	}
	events, err := store.PendingItemEvents(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Revision == 2 {
			count++
			if event.RecipientUserID != "owner" || event.SourceKey != "first" || event.EventID != "first:2" {
				t.Fatalf("result retargeted: %+v", event)
			}
		}
	}
	if count != 1 {
		t.Fatalf("result revision duplicated/missing %+v", events)
	}
	historical := first
	historical.ItemID = "historical-resolved"
	historical.RequestedAt = time.Now().Add(-time.Hour)
	if err = store.UpsertItem(ctx, historical); err != nil {
		t.Fatal(err)
	}
	var historicalEvents int
	if err = operations.pool.QueryRow(ctx, `SELECT count(*) FROM interaction_item_events WHERE item_id='historical-resolved'`).Scan(&historicalEvents); err != nil || historicalEvents != 0 {
		t.Fatalf("historical result broadcast %d %v", historicalEvents, err)
	}
}

func TestPostgresRejectedObservationCannotCreateNotificationEvent(t *testing.T) {
	ctx, operations := operationStore(t)
	store, _ := NewPostgresItemStore(operations.pool)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	resolved := Item{ItemID: "already-resolved", WorkspaceID: "ws", SourceKind: "task_completion_approval", RecipientUserID: "owner", RequestedAt: now.Add(time.Second), ObservedAt: now.Add(time.Minute), State: "resolved"}
	if err := store.UpsertItem(ctx, resolved); err != nil {
		t.Fatal(err)
	}
	for _, observedAt := range []time.Time{now, now.Add(2 * time.Minute)} {
		pending := resolved
		pending.State = "pending"
		pending.ObservedAt = observedAt
		if err := store.UpsertItem(ctx, pending); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := store.GetStoredItem(ctx, "ws", resolved.ItemID)
	if err != nil || stored.State != "resolved" {
		t.Fatalf("resolved projection reopened %+v %v", stored, err)
	}
	events, err := store.PendingItemEvents(ctx, 10)
	if err != nil || len(events) != 0 {
		t.Fatalf("rejected pending observation produced event %+v %v", events, err)
	}
	// 较旧pending被水位拒绝时同样不能为已经保存的历史请求补发。
	historical := resolved
	historical.ItemID = "historical-pending"
	historical.State = "pending"
	historical.RequestedAt = now.Add(-time.Hour)
	if err = store.UpsertItem(ctx, historical); err != nil {
		t.Fatal(err)
	}
	stale := historical
	stale.RequestedAt = now.Add(time.Second)
	stale.ObservedAt = now
	if err = store.UpsertItem(ctx, stale); err != nil {
		t.Fatal(err)
	}
	events, err = store.PendingItemEvents(ctx, 10)
	if err != nil || len(events) != 0 {
		t.Fatalf("old observation created historical broadcast %+v %v", events, err)
	}
}
