package application

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type queueStoreFixture struct {
	owner string
	calls int
	err   error
}

func (f *queueStoreFixture) List(_ context.Context, owner string, _ taskqueue.Query) (taskqueue.Page, error) {
	f.owner = owner
	f.calls++
	return taskqueue.Page{Items: []taskqueue.Item{}, Total: 0}, f.err
}

func TestTaskQueueRechecksLiveOwnerBeforeReading(t *testing.T) {
	t.Parallel()
	authority, resolver, _, _, _ := autoAuthorityFixture()
	principal := resolver.principal
	store := &queueStoreFixture{}
	service := newTaskQueueService(authority, store)
	q := taskqueue.Query{WorkspaceID: "ws", Page: 1, Size: 20}
	page, err := service.ListTaskQueue(t.Context(), principal, q)
	if err != nil || store.owner != principal.SubjectID || page.Total != 0 {
		t.Fatalf("owner=%q page=%+v err=%v", store.owner, page, err)
	}
	store.err = errors.New("database failed")
	if _, err = service.ListTaskQueue(t.Context(), principal, q); !errors.Is(err, store.err) {
		t.Fatalf("lost read failure: %v", err)
	}
}

func TestTaskQueueDeniesInvalidRevokedOrUnavailableAuthority(t *testing.T) {
	t.Parallel()
	authority, resolver, _, _, _ := autoAuthorityFixture()
	principal := resolver.principal
	q := taskqueue.Query{WorkspaceID: "ws", Page: 1, Size: 20}
	for _, tc := range []struct {
		name      string
		principal identity.Principal
		query     taskqueue.Query
		auth      roleAutoAuthority
		want      error
	}{
		{"invalid", principal, taskqueue.Query{}, authority, taskqueue.ErrInvalid},
		{"service", identity.Principal{SubjectID: principal.SubjectID, Kind: identity.UserKindService}, q, authority, collaborationrun.ErrForbidden},
		{"other-owner", identity.Principal{SubjectID: "other"}, q, authority, collaborationrun.ErrForbidden},
		{"other-workspace", principal, taskqueue.Query{WorkspaceID: "other", Page: 1, Size: 20}, authority, collaborationrun.ErrForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &queueStoreFixture{}
			_, err := newTaskQueueService(tc.auth, store).ListTaskQueue(t.Context(), tc.principal, tc.query)
			if !errors.Is(err, tc.want) || store.calls != 0 {
				t.Fatalf("calls=%d err=%v want=%v", store.calls, err, tc.want)
			}
		})
	}
}

func TestTaskQueueAuthorityDependencyDoesNotReadStore(t *testing.T) {
	t.Parallel()
	authority, resolver, _, _, _ := autoAuthorityFixture()
	resolver.err = errors.New("identity database unavailable")
	store := &queueStoreFixture{}
	_, err := newTaskQueueService(authority, store).ListTaskQueue(t.Context(), resolver.principal, taskqueue.Query{WorkspaceID: "ws", Page: 1, Size: 20})
	if !errors.Is(err, collaborationrun.ErrAuthorityDependency) || store.calls != 0 {
		t.Fatalf("calls=%d err=%v", store.calls, err)
	}
}

func (f *queueStoreFixture) ListFollowups(_ context.Context, owner string, _ taskqueue.FollowupQuery) ([]taskqueue.FollowupStatus, error) {
	f.owner = owner
	f.calls++
	return nil, f.err
}

func TestTaskFollowupsRequireLiveOwner(t *testing.T) {
	t.Parallel()
	authority, resolver, _, _, _ := autoAuthorityFixture()
	store := &queueStoreFixture{}
	service := newTaskQueueService(authority, store)
	q := taskqueue.FollowupQuery{WorkspaceID: "ws", Items: []taskqueue.FollowupRef{{TaskID: "task"}}}
	principal := resolver.principal
	for _, p := range []identity.Principal{{SubjectID: "other"}, {SubjectID: principal.SubjectID, Kind: identity.UserKindService}} {
		if _, err := service.ListTaskFollowups(t.Context(), p, q); !errors.Is(err, collaborationrun.ErrForbidden) || store.calls != 0 {
			t.Fatalf("unauthorized followups reached store: %v calls=%d", err, store.calls)
		}
	}
	if _, err := service.ListTaskFollowups(t.Context(), principal, q); err != nil || store.calls != 1 || store.owner != principal.SubjectID {
		t.Fatalf("read owner=%q calls=%d err=%v", store.owner, store.calls, err)
	}
	resolver.err = errors.New("authority unavailable")
	if _, err := service.ListTaskFollowups(t.Context(), principal, q); !errors.Is(err, collaborationrun.ErrAuthorityDependency) || store.calls != 1 {
		t.Fatalf("unverified followups reached store: %v calls=%d", err, store.calls)
	}
}
