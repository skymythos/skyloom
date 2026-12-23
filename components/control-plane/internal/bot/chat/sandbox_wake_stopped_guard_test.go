package workspaceagent_test

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

type stoppedGuardWorkbenchRepo struct {
	workspaceagent.ProjectDispatchRepository
	target     workspaceagent.WorkbenchTarget
	staleCalls int
}

func (r *stoppedGuardWorkbenchRepo) RegisterWorkbench(context.Context, workspaceagent.WorkbenchTarget) error {
	return nil
}

func (r *stoppedGuardWorkbenchRepo) NextWorkbench(context.Context) (workspaceagent.WorkbenchTarget, error) {
	return r.target, nil
}

func (r *stoppedGuardWorkbenchRepo) ReadWorkbench(context.Context, workspaceagent.WorkbenchTarget, uint64, int) (workspaceagent.WorkbenchRecord, api.ProjectWorkbenchEvents, error) {
	return workspaceagent.WorkbenchRecord{Target: r.target}, api.ProjectWorkbenchEvents{}, nil
}

func (r *stoppedGuardWorkbenchRepo) CommitWorkbench(context.Context, workspaceagent.WorkbenchRecord, api.ProjectWorkbenchSnapshot, []api.ProjectSourceEvent, uint64) (api.ProjectWorkbenchSnapshot, error) {
	return api.ProjectWorkbenchSnapshot{}, nil
}

func (r *stoppedGuardWorkbenchRepo) WorkbenchDispatchEvents(context.Context, workspaceagent.WorkbenchTarget, uint64) ([]api.ProjectSourceEvent, uint64, error) {
	return nil, 0, nil
}

func (r *stoppedGuardWorkbenchRepo) WorkbenchCycleEvents(context.Context, workspaceagent.WorkbenchTarget) ([]workspaceagent.WorkbenchCycleEvent, error) {
	return nil, nil
}

func (r *stoppedGuardWorkbenchRepo) MarkWorkbenchStale(context.Context, workspaceagent.WorkbenchRecord, string) error {
	r.staleCalls++
	return nil
}

func TestSandboxWakeStoppedGuardsReadWorkbenchAndWorker(t *testing.T) {
	const ws, user = "ws-guard", "user-guard"
	store := newMemoryWakeStore()
	repo := newColdAwareMemoryRepo()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-g", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, wakeStubModelResolver{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	_ = app.SetConversationWorkspace(wakeStubConversationWorkspace{})
	coord := &wakeStubCoordinator{}
	principals := wakeStubPrincipalResolver{principal: identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}}
	worker := workspaceagent.NewSandboxWakeWorkerForTest(app, store, principals, coord)
	(*app.SandboxCoordinatorPtrForTest()) = coord
	(*app.WakeStorePtrForTest()) = store
	(*app.WakeTriggerPtrForTest()) = worker.Trigger

	ctx := identity.WithPrincipal(t.Context(), principals.principal)

	// 先热化历史目录缓存，再切换到 stopped 状态。
	coord.setReady(true)
	repo.setOnline(true)
	started, err := turns.StartTurn(ctx, workspaceagent.StartTurnRequest{
		WorkspaceID: ws, UserID: user, ProjectID: "proj-1", ProjectRole: "main",
		Text: "离线历史会话", IdempotencyKey: "guard-seed", ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID: "pi", PersonalMemorySnapshotID: "snap-g", PersonalMemorySnapshotSHA256: snapshotSHA256,
		Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.ListPersonalConversations(ctx, principals.principal, ws, workspaceagent.ConversationTypeAgentSession); err != nil {
		t.Fatal(err)
	}

	coord.setColdStopped()
	repo.setOnline(false)

	// 1. stopped 状态下 GetConversation / GetConversationEvidence / GetConversationPage 均不触发唤醒。
	if _, err := app.GetConversation(ctx, principals.principal, ws, started.Conversation.ID); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("GetConversation err = %v, want ErrAgentServerUnavailable", err)
	}
	if _, err := app.GetConversationEvidence(ctx, principals.principal, ws, started.Conversation.ID); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("GetConversationEvidence err = %v, want ErrAgentServerUnavailable", err)
	}
	if _, err := app.GetConversationPage(ctx, principals.principal, ws, started.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("GetConversationPage err = %v, want ErrAgentServerUnavailable", err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("stopped history reads triggered EnsurePersonalSandbox %d times", coord.ensureCalls)
	}

	// waking 状态下只读返回 ErrSandboxWaking，但同样不调用 EnsurePersonalSandbox。
	coord.setWaking()
	if _, err := app.GetConversation(ctx, principals.principal, ws, started.Conversation.ID); !errors.Is(err, workspaceagent.ErrSandboxWaking) {
		t.Fatalf("waking GetConversation err = %v, want ErrSandboxWaking", err)
	}
	if _, err := app.GetConversationPage(ctx, principals.principal, ws, started.Conversation.ID, api.HistoryQuery{}); !errors.Is(err, workspaceagent.ErrSandboxWaking) {
		t.Fatalf("waking GetConversationPage err = %v, want ErrSandboxWaking", err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("waking history reads triggered EnsurePersonalSandbox %d times", coord.ensureCalls)
	}

	// 2. stopped 状态下 ReconcileProjectWorkbenches 直接跳过且不标记 stale。
	coord.setColdStopped()
	wbRepo := &stoppedGuardWorkbenchRepo{
		ProjectDispatchRepository: chattest.NewMemoryProjectDispatchRepository(),
		target: workspaceagent.WorkbenchTarget{
			ID:     "wb-1",
			UserID: user,
			Scope:  api.ProjectWorkbenchScope{WorkspaceID: ws, ProjectID: "proj-1", ParentConversationID: started.Conversation.ID, Key: "k1"},
		},
	}
	(*app.DispatchesPtrForTest()) = wbRepo
	(*app.DispatchPrincipalsPtrForTest()) = principals
	if err := app.ReconcileProjectWorkbenches(t.Context()); err != nil {
		t.Fatalf("ReconcileProjectWorkbenches stopped err = %v, want nil", err)
	}
	if app.SupportsProjectWorkbenchClaims() {
		t.Fatal("legacy repository reported claim support")
	}
	if worked, err := app.ObserveProjectWorkbench(t.Context()); !worked || err != nil {
		t.Fatalf("legacy stopped workbench: worked=%t, error=%v", worked, err)
	}
	if wbRepo.staleCalls != 0 || coord.ensureCalls != 0 {
		t.Fatalf("unexpected staleCalls=%d ensureCalls=%d on stopped workbench reconcile", wbRepo.staleCalls, coord.ensureCalls)
	}

	// 3. waking 状态下的排队记录只 reschedule，不重复调用 EnsurePersonalSandbox。
	now := time.Now().UTC()
	wakingRec := newTestWakeRecord("wake-waking", user, ws, "chat-waking", "msg-w", "k-w", true, now)
	if _, err := store.InsertIntake(t.Context(), wakingRec); err != nil {
		t.Fatal(err)
	}
	coord.setWaking()
	if processed, err := worker.ProcessNextForTest(t.Context()); err != nil || !processed {
		t.Fatalf("worker waking processNext = (%v, %v)", processed, err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("waking worker triggered EnsurePersonalSandbox %d times", coord.ensureCalls)
	}
	wakingAfter, _ := store.ListConversationIntakes(t.Context(), user, ws, "chat-waking")
	if len(wakingAfter) != 1 || wakingAfter[0].Status != workspaceagent.WakeIntakePending || wakingAfter[0].AttemptCount != 1 {
		t.Fatalf("expected rescheduled pending intake while waking, got %#v", wakingAfter)
	}

	// 4. 用户主动停止沙箱后，Worker 终止待投递记录并标记 chat.sandbox_stopped，绝不重新拉起沙箱。
	stoppedRec := newTestWakeRecord("wake-stopped", user, ws, "chat-stopped", "msg-s", "k-s", true, now.Add(-time.Second))
	if _, err := store.InsertIntake(t.Context(), stoppedRec); err != nil {
		t.Fatal(err)
	}
	coord.setColdStopped()
	if processed, err := worker.ProcessNextForTest(t.Context()); err != nil || !processed {
		t.Fatalf("worker stopped processNext = (%v, %v)", processed, err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("stopped worker triggered EnsurePersonalSandbox %d times", coord.ensureCalls)
	}
	stoppedAfter, _ := store.ListConversationIntakes(t.Context(), user, ws, "chat-stopped")
	if len(stoppedAfter) != 1 || stoppedAfter[0].Status != workspaceagent.WakeIntakeFailed || stoppedAfter[0].FailureCode != "chat.sandbox_stopped" {
		t.Fatalf("expected failed chat.sandbox_stopped intake, got %#v", stoppedAfter)
	}

	// 5. 分页读取第 1 页不得覆盖既有历史会话或 prepared 主会话，且 project.thread.list 冷态返回缓存且零唤醒。
	repo.setOnline(true)
	coord.setReady(true)
	_, err = turns.StartTurn(ctx, workspaceagent.StartTurnRequest{
		WorkspaceID: ws, UserID: user, Text: "第一页新会话", IdempotencyKey: "guard-page-1",
		ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
		PersonalMemorySnapshotID: "snap-g", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.ListPersonalConversationsPage(ctx, principals.principal, ws, workspaceagent.ConversationTypeAgentSession, 1, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.thread.list", WorkspaceID: ws, ProjectID: "proj-1"}); err != nil {
		t.Fatal(err)
	}
	coord.setColdStopped()
	repo.setOnline(false)
	rawThreads, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.thread.list", WorkspaceID: ws, ProjectID: "proj-1"})
	if err != nil || !containsJSONToken(rawThreads, "thread-1") {
		t.Fatalf("cold project.thread.list = (%s, %v)", string(rawThreads), err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("cold project.thread.list triggered EnsurePersonalSandbox %d times", coord.ensureCalls)
	}
	// 原第 2 页历史会话在冷态下仍存在且可直接续聊，不会被 page=1 覆盖成 ErrNotFound。
	if accepted, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: started.Conversation.ID, Text: "冷态续聊历史会话",
		IdempotencyKey: "cold-old-page-2", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	}); err != nil || accepted.Turn.Status != workspaceagent.TurnQueued {
		t.Fatalf("cold SubmitTurn on page-2 conversation = (%#v, %v)", accepted, err)
	}
}

func containsJSONToken(raw []byte, token string) bool {
	return len(raw) > 0 && string(raw) != "[]" && len(token) > 0 && (func() bool {
		for i := 0; i+len(token) <= len(raw); i++ {
			if string(raw[i:i+len(token)]) == token {
				return true
			}
		}
		return false
	})()
}

func TestClassifyWakeFailureMapsMemoryUnavailable(t *testing.T) {
	code, msg := workspaceagent.ClassifyWakeFailure(errors.Join(personalmemory.ErrUnavailable, store.ErrUnavailable))
	if code != "chat.memory_unavailable" || msg == "" {
		t.Fatalf("classifyWakeFailure=(%q, %q), want chat.memory_unavailable", code, msg)
	}
}
