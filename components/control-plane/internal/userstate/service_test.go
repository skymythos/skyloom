package userstate

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestResourceStateLifecycleIsScopedAndRevisionChecked(t *testing.T) {
	repository := newMemoryRepository()
	service, err := New(repository)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	member := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	created, err := service.SaveResourceState(t.Context(), member, SaveResourceStateRequest{WorkspaceID: "workspace-a", Kind: "knowledge", ResourceID: "base-a", Favorite: true, MarkOpened: true})
	if err != nil {
		t.Fatal(err)
	}
	if created.Revision != 1 || !created.Favorite || created.LastOpenedAt == nil || !created.LastOpenedAt.Equal(now) {
		t.Fatalf("unexpected created state: %#v", created)
	}

	now = now.Add(time.Minute)
	updated, err := service.SaveResourceState(t.Context(), member, SaveResourceStateRequest{WorkspaceID: "workspace-a", Kind: "knowledge", ResourceID: "base-a", Installed: true, ExpectedRevision: created.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Revision != 2 || updated.Favorite || !updated.Installed || updated.LastOpenedAt == nil || !updated.LastOpenedAt.Equal(created.LastOpenedAt.UTC()) {
		t.Fatalf("unexpected updated state: %#v", updated)
	}

	_, err = service.SaveResourceState(t.Context(), member, SaveResourceStateRequest{WorkspaceID: "workspace-a", Kind: "knowledge", ResourceID: "base-a", ExpectedRevision: created.Revision})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if _, err := service.ListResourceStates(t.Context(), member, "workspace-b", "knowledge"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
}

func TestNotificationLifecycleOnlyMutatesCurrentUser(t *testing.T) {
	repository := newMemoryRepository()
	service, _ := New(repository)
	now := time.Date(2026, 8, 22, 10, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	member := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	created, err := service.CreateNotification(t.Context(), CreateNotificationRequest{UserID: "user-a", WorkspaceID: "workspace-a", Kind: "task-completed", Title: "Task finished", Detail: "backend-tdd", Link: "/w/workspace-a/tasks/task-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateNotification(t.Context(), CreateNotificationRequest{UserID: "user-b", WorkspaceID: "workspace-a", Kind: "approval", Title: "Approval needed"}); err != nil {
		t.Fatal(err)
	}

	values, err := service.ListNotifications(t.Context(), member, "workspace-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(values) != 1 || values[0].ID != created.ID || values[0].ReadAt != nil {
		t.Fatalf("unexpected notifications: %#v", values)
	}
	now = now.Add(time.Minute)
	if err := service.MarkNotificationsRead(t.Context(), member, "workspace-a", []string{created.ID}); err != nil {
		t.Fatal(err)
	}
	values, _ = service.ListNotifications(t.Context(), member, "workspace-a")
	if values[0].ReadAt == nil || !values[0].ReadAt.Equal(now) {
		t.Fatalf("notification was not marked read: %#v", values[0])
	}
}

func TestNotificationSourceKeyPreservesReadStateAndLegacyDuplicates(t *testing.T) {
	repository := newMemoryRepository()
	service, _ := New(repository)
	now := time.Date(2026, 9, 29, 10, 0, 0, 0, time.UTC)
	service.now = func() time.Time { return now }
	member := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := CreateNotificationRequest{UserID: "user-a", WorkspaceID: "workspace-a", SourceKey: "delivery-1", Target: &NotificationTarget{Kind: "item", ID: "item-1", WorkspaceID: "workspace-a"}, Kind: "approval", Title: "请处理", Detail: "初始"}
	first, err := service.CreateNotification(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := service.MarkNotificationsRead(t.Context(), member, "workspace-a", []string{first.ID}); err != nil {
		t.Fatal(err)
	}
	request.Title, request.Detail = "已更新", "再次投递"
	second, err := service.CreateNotification(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != first.ID || !second.CreatedAt.Equal(first.CreatedAt) || second.ReadAt == nil || !second.ReadAt.Equal(now) || second.Title != "已更新" || second.Target == nil || second.Target.ID != "item-1" {
		t.Fatalf("重复投递改变身份或已读状态: first=%#v second=%#v", first, second)
	}
	request.SourceKey = ""
	legacyA, err := service.CreateNotification(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	legacyB, err := service.CreateNotification(t.Context(), request)
	if err != nil || legacyA.ID == legacyB.ID {
		t.Fatalf("无 sourceKey 的旧通知被合并: %#v %#v %v", legacyA, legacyB, err)
	}
	request.Target.WorkspaceID = "workspace-b"
	if _, err := service.CreateNotification(t.Context(), request); !errors.Is(err, ErrInvalid) {
		t.Fatalf("跨工作区 target 应被拒绝: %v", err)
	}
}

type memoryRepository struct {
	states        map[string]ResourceState
	notifications map[string]Notification
}

func newMemoryRepository() *memoryRepository {
	return &memoryRepository{states: map[string]ResourceState{}, notifications: map[string]Notification{}}
}
func stateKey(userID, workspaceID, kind, resourceID string) string {
	return userID + "\x00" + workspaceID + "\x00" + kind + "\x00" + resourceID
}
func (r *memoryRepository) ListResourceStates(_ context.Context, userID, workspaceID, kind string) ([]ResourceState, error) {
	values := []ResourceState{}
	for _, value := range r.states {
		if value.UserID == userID && value.WorkspaceID == workspaceID && value.Kind == kind {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].UpdatedAt.After(values[j].UpdatedAt) })
	return values, nil
}

func (r *memoryRepository) GetResourceState(_ context.Context, userID, workspaceID, kind, resourceID string) (ResourceState, error) {
	value, ok := r.states[stateKey(userID, workspaceID, kind, resourceID)]
	if !ok {
		return ResourceState{}, ErrNotFound
	}
	return value, nil
}

func (r *memoryRepository) SaveResourceState(_ context.Context, value ResourceState, expected uint64) (ResourceState, error) {
	key := stateKey(value.UserID, value.WorkspaceID, value.Kind, value.ResourceID)
	current, exists := r.states[key]
	if expected == 0 {
		if exists {
			return ResourceState{}, ErrConflict
		}
		value.Revision = 1
	} else {
		if !exists || current.Revision != expected {
			return ResourceState{}, ErrConflict
		}
		value.Revision = expected + 1
	}
	r.states[key] = value
	return value, nil
}

func (r *memoryRepository) ListNotifications(_ context.Context, userID, workspaceID string) ([]Notification, error) {
	values := []Notification{}
	for _, value := range r.notifications {
		if value.UserID == userID && value.WorkspaceID == workspaceID {
			values = append(values, value)
		}
	}
	sort.Slice(values, func(i, j int) bool { return values[i].CreatedAt.After(values[j].CreatedAt) })
	return values, nil
}

func (r *memoryRepository) SaveNotification(_ context.Context, value Notification) error {
	r.notifications[value.ID] = value
	return nil
}

func (r *memoryRepository) UpsertNotification(_ context.Context, value Notification) (Notification, error) {
	if value.SourceKey != "" {
		for id, current := range r.notifications {
			if current.UserID == value.UserID && current.WorkspaceID == value.WorkspaceID && current.SourceKey == value.SourceKey {
				value.ID, value.CreatedAt, value.ReadAt = current.ID, current.CreatedAt, current.ReadAt
				r.notifications[id] = value
				return value, nil
			}
		}
	}
	r.notifications[value.ID] = value
	return value, nil
}

func (r *memoryRepository) MarkNotificationsRead(_ context.Context, userID, workspaceID string, ids []string, at time.Time) error {
	selected := map[string]bool{}
	for _, id := range ids {
		selected[id] = true
	}
	for id, value := range r.notifications {
		if value.UserID == userID && value.WorkspaceID == workspaceID && value.ReadAt == nil && (len(selected) == 0 || selected[id]) {
			value.ReadAt = &at
			r.notifications[id] = value
		}
	}
	return nil
}
