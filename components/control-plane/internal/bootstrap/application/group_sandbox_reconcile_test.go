package application

import (
	"context"
	"errors"
	"testing"

	bot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
)

type retryGroupPurgeStore struct {
	groupChannelPurgeStore
	deleteErr   error
	completeErr error
	pendingErr  error
}

func (s *retryGroupPurgeStore) DeleteGroupChat(ctx context.Context, provider, tenant, chat string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	return s.groupChannelPurgeStore.DeleteGroupChat(ctx, provider, tenant, chat)
}

func (s *retryGroupPurgeStore) CompleteGroupPurge(ctx context.Context, request bot.GroupPurge) error {
	if s.completeErr != nil {
		return s.completeErr
	}
	return s.groupChannelPurgeStore.CompleteGroupPurge(ctx, request)
}

func (s *retryGroupPurgeStore) PendingGroupPurges(ctx context.Context, limit int) ([]bot.GroupPurge, error) {
	if s.pendingErr != nil {
		return nil, s.pendingErr
	}
	return s.groupChannelPurgeStore.PendingGroupPurges(ctx, limit)
}

func TestGroupChannelPurgeReconciliationRecoversAfterRuntimeAndQueueCheckpoints(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	channel := groups.Channel{NamespaceID: "namespace", Provider: "lark", InstallationID: "installation", ExternalGroupID: "shared-chat"}
	g, err := f.service.EnsureVerifiedChannel(t.Context(), f.p, channel, "workspace")
	if err != nil {
		t.Fatal(err)
	}
	f.g = g
	service, repo := newRoutedGroupService(t, f)
	access, err := service.Acquire(t.Context(), g.ID, f.p.SubjectID)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Release(t.Context(), g.ID, access.LeaseID); err != nil {
		t.Fatal(err)
	}
	store := bot.NewPostgresStore(f.x.receipts.(postgresGroupExecutions).pool)
	if err = store.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	request := bot.GroupPurge{Provider: "lark", TenantID: "tenant", ChatID: channel.ExternalGroupID, NamespaceID: channel.NamespaceID, InstallationID: channel.InstallationID}
	if err = store.Dissolve(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	pendingFailure := errors.New("queue unavailable")
	retrying := &retryGroupPurgeStore{groupChannelPurgeStore: store, deleteErr: pendingFailure}
	if err = reconcileGroupChannelPurges(t.Context(), service, f.service, retrying); !errors.Is(err, pendingFailure) {
		t.Fatalf("queue cleanup failure hidden: %v", err)
	}
	record, err := repo.Read(t.Context(), g.ID)
	if err != nil || !record.RuntimeDeleted || !record.WorkspaceDeleted || !record.DataDeleted {
		t.Fatalf("runtime cleanup was not checkpointed before queue retry: %+v %v", record, err)
	}
	assertGroupPurgePending(t, store, 1)
	retrying.deleteErr, retrying.completeErr = nil, pendingFailure
	if err = reconcileGroupChannelPurges(t.Context(), service, f.service, retrying); !errors.Is(err, pendingFailure) {
		t.Fatalf("completion failure hidden: %v", err)
	}
	assertGroupPurgePending(t, store, 1)
	retrying.completeErr = nil
	if err = reconcileGroupChannelPurges(t.Context(), service, f.service, retrying); err != nil {
		t.Fatal(err)
	}
	assertGroupPurgePending(t, store, 0)
	if err = f.service.RequireDissolved(t.Context(), g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Acquire(t.Context(), g.ID, f.p.SubjectID); err == nil {
		t.Fatal("reconciliation removed permanent fence")
	}
}

func assertGroupPurgePending(t *testing.T, store groupChannelPurgeStore, count int) {
	t.Helper()
	pending, err := store.PendingGroupPurges(t.Context(), 100)
	if err != nil || len(pending) != count {
		t.Fatalf("pending=%+v err=%v want=%d", pending, err, count)
	}
}

func TestGroupSandboxReconciliationDrainsConfirmedDissolutionWithoutRuntime(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	service, _ := newRoutedGroupService(t, f)
	store := f.x.receipts.(postgresGroupExecutions)
	if _, err := store.pool.Exec(t.Context(), `INSERT INTO fusion_group_dissolutions(group_id) VALUES($1)`, f.g.ID); err != nil {
		t.Fatal(err)
	}
	if err := reconcileGroupSandboxes(t.Context(), service, f.service); err != nil {
		t.Fatal(err)
	}
	pending, err := f.service.PendingDissolutions(t.Context())
	if err != nil || len(pending) != 0 {
		t.Fatalf("dissolution not drained: %v %v", pending, err)
	}
	if err = reconcileGroupSandboxes(t.Context(), service, f.service); err != nil {
		t.Fatal(err)
	}
	if err = reconcileGroupChannelPurges(t.Context(), service, f.service, nil); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("queue unavailable")
	if err = reconcileGroupChannelPurges(t.Context(), service, f.service, &retryGroupPurgeStore{pendingErr: failure}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	runGroupSandboxLifecycle(ctx, service, f.service, nil)
	store.pool.Close()
	if err = reconcileGroupSandboxes(t.Context(), service, f.service); err == nil {
		t.Fatal("closed database reported successful reconciliation")
	}
}
