package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func TestSandboxWakeMemoryIntakeHandoffColdReadsAndEventsBridge(t *testing.T) {
	const ws, user = "ws-wake", "user-wake"
	store := newMemoryWakeStore()
	repo := newColdAwareMemoryRepo()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-wake", SHA256: snapshotSHA256}})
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

	// 先在在线状态写入一条历史会话并拉取一次以热化目录缓存。
	coord.setReady(true)
	repo.setOnline(true)
	_, err = turns.StartTurn(ctx, workspaceagent.StartTurnRequest{
		WorkspaceID: ws, UserID: user, ProjectID: "proj-1", ProjectRole: "main",
		Text: "历史项目会话", IdempotencyKey: "seed-h", ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID: "pi", PersonalMemorySnapshotID: "snap-h", PersonalMemorySnapshotSHA256: snapshotSHA256,
		Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	onlineList, err := app.ListPersonalConversations(ctx, principals.principal, ws, workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(onlineList) != 1 {
		t.Fatalf("online list = (%#v, %v)", onlineList, err)
	}
	histID := onlineList[0].ID
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.list", WorkspaceID: ws}); err != nil {
		t.Fatal(err)
	}

	// 沙箱休眠后，冷态目录查询命中缓存且不报错；只读历史会话详情不触发唤醒。
	coord.setColdStopped()
	repo.setOnline(false)
	coldList, err := app.ListPersonalConversations(ctx, principals.principal, ws, workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(coldList) != 1 || coldList[0].ID != histID {
		t.Fatalf("cold list = (%#v, %v)", coldList, err)
	}
	if _, err := app.GetConversation(ctx, principals.principal, ws, histID); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("expected ErrAgentServerUnavailable on stopped history read, got %v", err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("expected zero EnsurePersonalSandbox calls on stopped history read, got %d", coord.ensureCalls)
	}
	coord.setWaking()
	if _, err := app.GetConversation(ctx, principals.principal, ws, histID); !errors.Is(err, workspaceagent.ErrSandboxWaking) {
		t.Fatalf("expected ErrSandboxWaking on waking history read, got %v", err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("expected zero EnsurePersonalSandbox calls on waking history read, got %d", coord.ensureCalls)
	}
	coord.setColdStopped()

	// 新建对话直接返回 202 排队回执，重放返回同 ID，不同内容返回冲突。
	accepted, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "分析唤醒流程", IdempotencyKey: "wake-k1", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil || !strings.HasPrefix(accepted.Conversation.ID, "chat-") || accepted.Turn.Status != workspaceagent.TurnQueued {
		t.Fatalf("cold SubmitTurn = (%#v, %v)", accepted, err)
	}
	replay, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "分析唤醒流程", IdempotencyKey: "wake-k1", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil || replay.Conversation.ID != accepted.Conversation.ID || replay.Message.ID != accepted.Message.ID {
		t.Fatalf("replay mismatch: %#v", replay)
	}
	if _, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "改了正文", IdempotencyKey: "wake-k1", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	}); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}

	// 新建暂存会话可读取详情、授权 RoleAgent、读取问题清单且不报错。
	detail, err := app.GetConversation(ctx, principals.principal, ws, accepted.Conversation.ID)
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].ID != accepted.Message.ID {
		t.Fatalf("intake detail = (%#v, %v)", detail, err)
	}
	if err := app.AuthorizeRoleAgentConversation(ctx, principals.principal, ws, accepted.Conversation.ID); err != nil {
		t.Fatalf("AuthorizeRoleAgentConversation = %v", err)
	}
	if qs, err := app.ListUserQuestions(ctx, principals.principal, ws, accepted.Conversation.ID); err != nil || len(qs) != 0 {
		t.Fatalf("ListUserQuestions = (%#v, %v)", qs, err)
	}

	// 建立 SSE 订阅桥；沙箱就绪并投递后收到真实后续事件。
	subCtx, subCancel := context.WithTimeout(ctx, 5*time.Second)
	defer subCancel()
	sub, err := app.SubscribeEvents(subCtx, user, ws, accepted.Conversation.ID, 0)
	if err != nil || len(sub.Backlog) != 1 || sub.Backlog[0].Type != workspaceagent.EventTurnAccepted {
		t.Fatalf("SubscribeEvents = (%#v, %v)", sub, err)
	}

	coord.setReady(true)
	repo.setOnline(true)
	if processed, err := worker.ProcessNextForTest(t.Context()); err != nil || !processed {
		t.Fatalf("worker processNext = (%v, %v)", processed, err)
	}
	intakesAfter, _ := store.ListConversationIntakes(t.Context(), user, ws, accepted.Conversation.ID)
	if len(intakesAfter) == 0 || intakesAfter[0].Status != workspaceagent.WakeIntakeHandedOff {
		t.Fatalf("expected handed_off after worker processNext, got %#v", intakesAfter)
	}
	// 追加一条实时事件，验证流无缝桥接且不重复推送 turn.accepted。
	_ = repo.appendLiveEvent(accepted.Conversation.ID, workspaceagent.Event{TurnID: accepted.Turn.ID, Sequence: 2, Type: workspaceagent.EventTurnSucceeded, Data: json.RawMessage(`{"status":"succeeded"}`)})

	var got workspaceagent.Event
	select {
	case got = <-sub.Events:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for bridged live event")
	}
	if got.Type != workspaceagent.EventTurnSucceeded {
		t.Fatalf("got event %#v, want turn.succeeded", got)
	}
	finalDetail, err := app.GetConversation(ctx, principals.principal, ws, accepted.Conversation.ID)
	if err != nil || len(finalDetail.Turns) != 1 || finalDetail.Turns[0].MessageID != accepted.Message.ID || finalDetail.Turns[0].ID != accepted.Turn.ID || finalDetail.Turns[0].RequestSHA256 != accepted.Turn.RequestSHA256 {
		t.Fatalf("post-handoff mismatch: %#v", finalDetail)
	}

	// 非冷态故障离线时必须诚实返回 ErrAgentServerUnavailable。
	coord.setFaulted()
	repo.setOnline(false)
	if _, err := app.ListPersonalConversations(ctx, principals.principal, ws, workspaceagent.ConversationTypeAgentSession); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("expected ErrAgentServerUnavailable when faulted offline, got %v", err)
	}
}

func TestSandboxWakeCancelMainInputSidecarAndRecoveryGuards(t *testing.T) {
	const ws, user = "ws-wake-2", "user-wake-2"
	store := newMemoryWakeStore()
	repo := newColdAwareMemoryRepo()
	turns, _ := workspaceagent.New(repo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-wake-2", SHA256: snapshotSHA256}})
	app, _ := workspaceagent.NewApplication(turns, contexts, wakeStubModelResolver{}, nil)
	_ = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	_ = app.SetConversationWorkspace(wakeStubConversationWorkspace{})
	coord := &wakeStubCoordinator{}
	coord.setColdStopped()
	principals := wakeStubPrincipalResolver{principal: identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}}
	worker := workspaceagent.NewSandboxWakeWorkerForTest(app, store, principals, coord)
	(*app.SandboxCoordinatorPtrForTest()) = coord
	(*app.WakeStorePtrForTest()) = store
	(*app.WakeTriggerPtrForTest()) = worker.Trigger
	_ = app.SetSidecar(workspaceagent.SidecarConfig{Runtime: wakeStubSidecarRuntime{}, RuntimeBudget: agentruntime.RuntimeBudget{Timeout: 5 * time.Second, MaxModelCalls: 1}})

	ctx := identity.WithPrincipal(t.Context(), principals.principal)
	now := time.Now().UTC()

	// 1. 冷态取消 pending intake，并确认 worker 不再投递。
	accepted, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "待取消", IdempotencyKey: "k-cancel", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil {
		t.Fatal(err)
	}
	canceledTurn, canceledEv, err := app.CancelTurn(ctx, principals.principal, workspaceagent.CancelTurnRequest{
		WorkspaceID: ws, ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, ExpectedRevision: 1,
	})
	if err != nil || canceledTurn.Status != workspaceagent.TurnCanceled || canceledEv.Type != workspaceagent.EventTurnCanceled {
		t.Fatalf("CancelTurn = (%#v, %#v, %v)", canceledTurn, canceledEv, err)
	}
	canceledDetail, err := app.GetConversation(ctx, principals.principal, ws, accepted.Conversation.ID)
	if err != nil || len(canceledDetail.Messages) != 1 || canceledDetail.Messages[0].DeliveredAt != nil {
		t.Fatalf("canceled intake detail = (%#v, %v)", canceledDetail, err)
	}
	coord.setReady(true)
	repo.setOnline(true)
	if processed, _ := worker.ProcessNextForTest(t.Context()); processed {
		t.Fatal("expected canceled intake not to be processed by worker")
	}

	// 2. 冷态 SubmitMainInput（含后续第 2 条排队消息）保留缓存会话元数据并仅首条活跃消息设置 DeliveredAt，与只读 Sidecar 降级。
	coord.setColdStopped()
	repo.setOnline(false)
	_ = store.SaveCachedConversations(t.Context(), user, ws, []workspaceagent.Conversation{{ID: "chat-main", UserID: user, WorkspaceID: ws, ProjectID: "proj-1", ProjectRole: "main", Title: "主项目对话", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi", ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1, AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, CreatedAt: now.Add(-time.Hour), UpdatedAt: now}}, now)
	_ = store.SaveCachedProjects(t.Context(), user, ws, json.RawMessage(`[{"id":"proj-1","userId":"`+user+`","workspaceId":"`+ws+`","mainConversationId":"chat-main","archived":false}]`), now)

	mainAcc, err := app.SubmitMainInput(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: "chat-main", ProjectID: "proj-1", ProjectRole: "main",
		Text: "冷态主输入", IdempotencyKey: "k-main", ConversationType: workspaceagent.ConversationTypeAgentSession,
	})
	if err != nil || mainAcc.Conversation.ID != "chat-main" {
		t.Fatalf("cold SubmitMainInput = (%#v, %v)", mainAcc, err)
	}
	secondAcc, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: "chat-main", ProjectID: "proj-1",
		Text: "第二条排队输入", IdempotencyKey: "k-main-2", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil || secondAcc.Conversation.ID != "chat-main" {
		t.Fatalf("cold second SubmitTurn = (%#v, %v)", secondAcc, err)
	}
	for _, getter := range []func() (workspaceagent.ConversationDetail, error){
		func() (workspaceagent.ConversationDetail, error) {
			return app.GetConversation(ctx, principals.principal, ws, "chat-main")
		},
		func() (workspaceagent.ConversationDetail, error) {
			return app.GetConversationPage(ctx, principals.principal, ws, "chat-main", api.HistoryQuery{Limit: 50})
		},
	} {
		coldDetail, getErr := getter()
		if getErr != nil {
			t.Fatalf("cold detail = %v", getErr)
		}
		if coldDetail.Conversation.Title != "主项目对话" || coldDetail.Conversation.ProjectID != "proj-1" || coldDetail.Conversation.ProjectRole != "main" || coldDetail.Conversation.RuntimeID != "pi" {
			t.Fatalf("cold conversation metadata lost: %#v", coldDetail.Conversation)
		}
		if len(coldDetail.Messages) != 2 || coldDetail.Messages[0].DeliveredAt == nil || coldDetail.Messages[1].DeliveredAt != nil {
			t.Fatalf("expected first active message DeliveredAt!=nil and second queued DeliveredAt==nil, got %#v", coldDetail.Messages)
		}
	}
	sidecarRes, err := app.SendSidecar(ctx, principals.principal, workspaceagent.SidecarSendRequest{
		WorkspaceID: ws, ParentConversationID: "chat-main", ParentMessageID: "chat-message-p",
		Messages: []workspaceagent.SidecarMessage{{Role: "user", Text: "上文"}}, Text: "侧边解释",
	})
	if err != nil || sidecarRes.Text != "sidecar-cold-ok" {
		t.Fatalf("cold SendSidecar = (%#v, %v)", sidecarRes, err)
	}

	// 3. RecoveryRequired 硬拒绝。
	coord.setRecoveryRequired()
	if _, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "阻塞", IdempotencyKey: "k-rec", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	}); !errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired) {
		t.Fatalf("expected ErrSandboxRecoveryRequired, got %v", err)
	}
}

func TestColdSandboxSubmissionHandlesOfflineFindAcceptance(t *testing.T) {
	const ws, user = "ws-wake-offline-find", "user-wake-offline-find"
	store := newMemoryWakeStore()
	repo := newColdAwareMemoryRepo()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-offline-find", SHA256: snapshotSHA256}})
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
	now := time.Now().UTC()

	// 1. 沙箱未创建/停止时 FindAcceptance 返回 ErrAgentServerUnavailable，仍应正常入冷唤醒队列并支持幂等重放/冲突检测。
	coord.setColdStopped()
	repo.setOnline(false)
	accepted, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "离线首条", IdempotencyKey: "k-offline-1", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil || !strings.HasPrefix(accepted.Conversation.ID, "chat-") || accepted.Turn.Status != workspaceagent.TurnQueued {
		t.Fatalf("offline SubmitTurn = (%#v, %v)", accepted, err)
	}
	if coord.ensureCalls != 1 {
		t.Fatalf("expected EnsurePersonalSandbox called once, got %d", coord.ensureCalls)
	}
	replay, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "离线首条", IdempotencyKey: "k-offline-1", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil || replay.Turn.ID != accepted.Turn.ID {
		t.Fatalf("offline replay = (%#v, %v)", replay, err)
	}
	if _, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "改写内容", IdempotencyKey: "k-offline-1", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	}); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}

	// 2. RecoveryRequired 时遇到离线 FindAcceptance，应直接返回 ErrSandboxRecoveryRequired，不再二次调用 EnsurePersonalSandbox。
	coord.setRecoveryRequired()
	if _, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "需要恢复", IdempotencyKey: "k-offline-rec", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	}); !errors.Is(err, workspaceagent.ErrSandboxRecoveryRequired) {
		t.Fatalf("expected ErrSandboxRecoveryRequired, got %v", err)
	}
	if coord.ensureCalls != 1 {
		t.Fatalf("expected no EnsurePersonalSandbox on RecoveryRequired, got %d", coord.ensureCalls)
	}

	// 3. 非冷态故障（faulted）遇到离线 FindAcceptance 时，必须诚实返回 ErrAgentServerUnavailable 且不建 intake。
	coord.setFaulted()
	if _, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "故障拒绝", IdempotencyKey: "k-offline-fault", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	}); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("expected ErrAgentServerUnavailable when faulted, got %v", err)
	}
	if _, lookupErr := store.FindIntakeByIdempotency(t.Context(), user, ws, "k-offline-fault"); !errors.Is(lookupErr, workspaceagent.ErrNotFound) {
		t.Fatalf("expected no intake for faulted sandbox, got %v", lookupErr)
	}

	// 4. 冷态 SubmitMainInput 遇到离线 FindAcceptance 时，同样进入冷唤醒队列并支持重放。
	coord.setColdStopped()
	_ = store.SaveCachedConversations(t.Context(), user, ws, []workspaceagent.Conversation{{ID: "chat-main-offline", UserID: user, WorkspaceID: ws, ProjectID: "proj-1", ProjectRole: "main", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi", UpdatedAt: now}}, now)
	_ = store.SaveCachedProjects(t.Context(), user, ws, json.RawMessage(`[{"id":"proj-1","userId":"`+user+`","workspaceId":"`+ws+`","mainConversationId":"chat-main-offline","archived":false}]`), now)

	mainAcc, err := app.SubmitMainInput(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: "chat-main-offline", ProjectID: "proj-1", ProjectRole: "main",
		Text: "离线主输入", IdempotencyKey: "k-offline-main", ConversationType: workspaceagent.ConversationTypeAgentSession,
	})
	if err != nil || mainAcc.Conversation.ID != "chat-main-offline" || mainAcc.Turn.Status != workspaceagent.TurnQueued {
		t.Fatalf("offline SubmitMainInput = (%#v, %v)", mainAcc, err)
	}
	mainReplay, err := app.SubmitMainInput(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: "chat-main-offline", ProjectID: "proj-1", ProjectRole: "main",
		Text: "离线主输入", IdempotencyKey: "k-offline-main", ConversationType: workspaceagent.ConversationTypeAgentSession,
	})
	if err != nil || mainReplay.Turn.ID != mainAcc.Turn.ID {
		t.Fatalf("offline SubmitMainInput replay = (%#v, %v)", mainReplay, err)
	}
}

func TestSandboxWakeSecondHibernationIgnoresHandedOffIntakes(t *testing.T) {
	const ws, user = "ws-wake-second", "user-wake-second"
	store := newMemoryWakeStore()
	repo := newColdAwareMemoryRepo()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-wake-2nd", SHA256: snapshotSHA256}})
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
	coord.setReady(true)
	repo.setOnline(true)
	started, err := turns.StartTurn(ctx, workspaceagent.StartTurnRequest{
		WorkspaceID: ws, UserID: user, ProjectID: "proj-1", ProjectRole: "main",
		Text: "首轮主会话消息", IdempotencyKey: "k-2nd-seed", ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID: "pi", PersonalMemorySnapshotID: "snap-wake-2nd", PersonalMemorySnapshotSHA256: snapshotSHA256,
		Model: testModelLock,
	})
	if err != nil {
		t.Fatal(err)
	}
	mainID := started.Conversation.ID
	repo.Mu.Lock()
	seedTurn := repo.Turns[started.Turn.ID]
	seedTurn.Status = workspaceagent.TurnSucceeded
	repo.Turns[started.Turn.ID] = seedTurn
	repo.Mu.Unlock()
	if _, err := app.ListPersonalConversations(ctx, principals.principal, ws, workspaceagent.ConversationTypeAgentSession); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	projectJSON := `{"id":"proj-1","userId":"` + user + `","workspaceId":"` + ws + `","mainConversationId":"` + mainID + `","archived":false}`
	repo.projectGetJSON = json.RawMessage(projectJSON)
	_ = store.SaveCachedProjects(t.Context(), user, ws, json.RawMessage(`[`+projectJSON+`]`), now)

	// 1. 第一次休眠并发送第 1 条冷态消息。
	coord.setColdStopped()
	repo.setOnline(false)
	firstWake, err := app.SubmitMainInput(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: mainID, ProjectID: "proj-1", ProjectRole: "main",
		Text: "第一次休眠提问", IdempotencyKey: "k-2nd-wake-1", ConversationType: workspaceagent.ConversationTypeAgentSession,
	})
	if err != nil || firstWake.Turn.Status != workspaceagent.TurnQueued {
		t.Fatalf("first cold SubmitMainInput = (%#v, %v)", firstWake, err)
	}
	firstDetail, err := app.GetConversationPage(ctx, principals.principal, ws, mainID, api.HistoryQuery{Limit: 50})
	if err != nil || len(firstDetail.Messages) != 1 || firstDetail.Messages[0].ID != firstWake.Message.ID {
		t.Fatalf("first cold page detail = (%#v, %v)", firstDetail, err)
	}

	// 2. 唤醒并完成投递，使第 1 条暂存记录变为 handed_off。
	coord.setReady(true)
	repo.setOnline(true)
	worker.DrainReadyForTest(t.Context())
	intakesAfterFirst, err := store.ListConversationIntakes(t.Context(), user, ws, mainID)
	if err != nil || len(intakesAfterFirst) != 1 || intakesAfterFirst[0].Status != workspaceagent.WakeIntakeHandedOff {
		t.Fatalf("expected handed_off intake after first wake, got (%#v, %v)", intakesAfterFirst, err)
	}

	// 3. 第二次休眠：仅有 handed_off 历史记录时，GetConversation / GetConversationPage 必须返回不可用或唤醒中，不得返回旧用户消息残片。
	coord.setColdStopped()
	repo.setOnline(false)
	if _, err := app.GetConversation(ctx, principals.principal, ws, mainID); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("second hibernation stopped GetConversation err = %v, want ErrAgentServerUnavailable", err)
	}
	if _, err := app.GetConversationPage(ctx, principals.principal, ws, mainID, api.HistoryQuery{Limit: 50}); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("second hibernation stopped GetConversationPage err = %v, want ErrAgentServerUnavailable", err)
	}
	coord.setWaking()
	if _, err := app.GetConversation(ctx, principals.principal, ws, mainID); !errors.Is(err, workspaceagent.ErrSandboxWaking) {
		t.Fatalf("second hibernation waking GetConversation err = %v, want ErrSandboxWaking", err)
	}
	if _, err := app.GetConversationPage(ctx, principals.principal, ws, mainID, api.HistoryQuery{Limit: 50}); !errors.Is(err, workspaceagent.ErrSandboxWaking) {
		t.Fatalf("second hibernation waking GetConversationPage err = %v, want ErrSandboxWaking", err)
	}

	// 4. 第二次休眠下再次追问：只应包含新的待投递消息，不能把上次已 handed_off 的消息重新注入。
	coord.setColdStopped()
	secondWake, err := app.SubmitMainInput(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: mainID, ProjectID: "proj-1", ProjectRole: "main",
		Text: "第二次休眠追问", IdempotencyKey: "k-2nd-wake-2", ConversationType: workspaceagent.ConversationTypeAgentSession,
	})
	if err != nil || secondWake.Turn.Status != workspaceagent.TurnQueued {
		t.Fatalf("second cold SubmitMainInput = (%#v, %v)", secondWake, err)
	}
	for _, getter := range []func() (workspaceagent.ConversationDetail, error){
		func() (workspaceagent.ConversationDetail, error) {
			return app.GetConversation(ctx, principals.principal, ws, mainID)
		},
		func() (workspaceagent.ConversationDetail, error) {
			return app.GetConversationPage(ctx, principals.principal, ws, mainID, api.HistoryQuery{Limit: 50})
		},
	} {
		coldDetail, getErr := getter()
		if getErr != nil {
			t.Fatalf("second cold getter err = %v", getErr)
		}
		if len(coldDetail.Messages) != 1 || coldDetail.Messages[0].ID != secondWake.Message.ID || coldDetail.Messages[0].DeliveredAt == nil {
			t.Fatalf("expected only new pending intake message with DeliveredAt, got %#v", coldDetail.Messages)
		}
		if len(coldDetail.Turns) != 1 || coldDetail.Turns[0].ID != secondWake.Turn.ID {
			t.Fatalf("expected only new pending turn, got %#v", coldDetail.Turns)
		}
		if coldDetail.Conversation.ProjectID != "proj-1" || coldDetail.Conversation.ProjectRole != "main" {
			t.Fatalf("expected cached conversation metadata preserved, got %#v", coldDetail.Conversation)
		}
	}
}

func TestSandboxWakeFailedIntakeOverlayAndRetryLifecycle(t *testing.T) {
	const ws, user = "ws-wake-failed", "user-wake-failed"
	store := newMemoryWakeStore()
	repo := newColdAwareMemoryRepo()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-wf", SHA256: snapshotSHA256}})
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

	// 场景 A：新会话冷态提交后因沙箱停止失败，用户恢复在线并直接发新会话（同幂等或后续在线 Turn）后，旧 failed intake 不再污染在线会话详情与历史翻页。
	coord.setColdStopped()
	repo.setOnline(false)
	failedNew, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, Text: "冷态提问失败", IdempotencyKey: "k-wf-new", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	for i := range store.intakes {
		if store.intakes[i].TurnID != failedNew.Turn.ID {
			continue
		}
		store.intakes[i].Status = workspaceagent.WakeIntakeFailed
		store.intakes[i].FailureCode = "chat.sandbox_stopped"
		store.intakes[i].FailureMessage = "stopped"
		store.intakes[i].CreatedAt = time.Now().UTC().Add(-time.Minute)
	}
	store.mu.Unlock()

	// 用户直接重试该 failed intake：此时沙箱恢复在线，应成功复用原 ConversationID 与 MessageID 创建真实会话，且无重复消息气泡并将旧 intake 标为 handed_off。
	coord.setReady(true)
	repo.setOnline(true)
	retried, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: failedNew.Conversation.ID, Text: "冷态提问失败",
		RetryTurnID: failedNew.Turn.ID, IdempotencyKey: "k-wf-retry", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil {
		t.Fatalf("retry failed wake intake err = %v", err)
	}
	if retried.Conversation.ID != failedNew.Conversation.ID || retried.Message.ID != failedNew.Message.ID {
		t.Fatalf("retry lost identity: got (%s, %s), want (%s, %s)", retried.Conversation.ID, retried.Message.ID, failedNew.Conversation.ID, failedNew.Message.ID)
	}
	// 同幂等键网络重放应识别已转为真实 Runner Turn 的 failed intake。
	replayed, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: failedNew.Conversation.ID, Text: "冷态提问失败",
		RetryTurnID: failedNew.Turn.ID, IdempotencyKey: "k-wf-retry", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil || replayed.Turn.ID != retried.Turn.ID {
		t.Fatalf("replay after wake retry = (%#v, %v)", replayed, err)
	}
	intakesAfter, _ := store.ListConversationIntakes(t.Context(), user, ws, failedNew.Conversation.ID)
	if len(intakesAfter) != 1 || intakesAfter[0].Status != workspaceagent.WakeIntakeHandedOff {
		t.Fatalf("expected original failed intake marked handed_off, got %#v", intakesAfter)
	}

	// 场景 B：已有在线会话在沙箱冷态期间产生了 wakeIntakeFailed，之后用户继续发了真实在线 Turn；在线查询绝不能把旧 failed intake 挂到末尾造成 24h chat.conflict。
	followUp, err := app.SubmitTurn(ctx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID: ws, ConversationID: failedNew.Conversation.ID, Text: "后续正常消息",
		IdempotencyKey: "k-wf-online-next", ConversationType: workspaceagent.ConversationTypeAgentSession, RuntimeID: "pi",
	})
	if err != nil {
		t.Fatal(err)
	}
	staleRec := newTestWakeRecord("wake-stale-fail", user, ws, failedNew.Conversation.ID, "msg-stale", "k-wf-stale", false, time.Now().UTC().Add(-30*time.Second))
	staleRec.Status = workspaceagent.WakeIntakeFailed
	staleRec.FailureCode = "chat.sandbox_stopped"
	if _, err := store.InsertIntake(t.Context(), staleRec); err != nil {
		t.Fatal(err)
	}
	detail, err := app.GetConversation(ctx, principals.principal, ws, failedNew.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) == 0 || detail.Turns[len(detail.Turns)-1].ID != followUp.Turn.ID {
		t.Fatalf("stale failed intake poisoned latest turn: %#v", detail.Turns)
	}
	// 旧历史分页（Before != nil）也不叠加尾部的 pending intake。
	pendingTail := newTestWakeRecord("wake-pending-tail", user, ws, failedNew.Conversation.ID, "msg-tail", "k-wf-tail", false, time.Now().UTC())
	if _, err := store.InsertIntake(t.Context(), pendingTail); err != nil {
		t.Fatal(err)
	}
	olderPage, err := app.GetConversationPage(ctx, principals.principal, ws, failedNew.Conversation.ID, api.HistoryQuery{Before: &api.MessageCursor{Ordinal: 1, ID: "m-x"}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range olderPage.Messages {
		if m.ID == pendingTail.MessageID {
			t.Fatalf("older history page should not overlay tail pending intake: %#v", olderPage.Messages)
		}
	}
}

type memoryWakeStore struct {
	mu       sync.Mutex
	intakes  []workspaceagent.WakeIntakeRecord
	convs    map[string][]workspaceagent.Conversation
	projects map[string]json.RawMessage
	threads  map[string]json.RawMessage
}

func newMemoryWakeStore() *memoryWakeStore {
	return &memoryWakeStore{
		convs:    map[string][]workspaceagent.Conversation{},
		projects: map[string]json.RawMessage{},
		threads:  map[string]json.RawMessage{},
	}
}

func cacheKey(u, ws string) string { return u + "\x00" + ws }

func (s *memoryWakeStore) InsertIntake(_ context.Context, record workspaceagent.WakeIntakeRecord) (workspaceagent.WakeIntakeRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.intakes {
		if existing.UserID == record.UserID && existing.WorkspaceID == record.WorkspaceID && existing.IdempotencyKey == record.IdempotencyKey {
			if existing.RequestSHA256 != record.RequestSHA256 {
				return workspaceagent.WakeIntakeRecord{}, workspaceagent.ErrIdempotencyConflict
			}
			return existing, nil
		}
	}
	s.intakes = append(s.intakes, record)
	return record, nil
}
func (s *memoryWakeStore) FindIntakeByIdempotency(_ context.Context, u, ws, key string) (workspaceagent.WakeIntakeRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.intakes {
		if rec.UserID == u && rec.WorkspaceID == ws && rec.IdempotencyKey == key {
			return rec, nil
		}
	}
	return workspaceagent.WakeIntakeRecord{}, workspaceagent.ErrNotFound
}
func (s *memoryWakeStore) ListConversationIntakes(_ context.Context, u, ws, conv string) ([]workspaceagent.WakeIntakeRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []workspaceagent.WakeIntakeRecord
	for _, rec := range s.intakes {
		if rec.UserID == u && rec.WorkspaceID == ws && rec.ConversationID == conv {
			out = append(out, rec)
		}
	}
	return out, nil
}
func (s *memoryWakeStore) ListPendingNewConversations(_ context.Context, u, ws string) ([]workspaceagent.Conversation, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]struct{}{}
	var out []workspaceagent.Conversation
	for _, rec := range s.intakes {
		if rec.UserID != u || rec.WorkspaceID != ws || !rec.IsNewConversation {
			continue
		}
		if rec.Status != workspaceagent.WakeIntakePending && rec.Status != workspaceagent.WakeIntakeHandingOff && rec.Status != workspaceagent.WakeIntakeFailed {
			continue
		}
		if _, ok := seen[rec.ConversationID]; ok {
			continue
		}
		seen[rec.ConversationID] = struct{}{}
		out = append(out, rec.Acceptance.Conversation)
	}
	return out, nil
}
func (s *memoryWakeStore) HasCachedOrIntakeConversation(_ context.Context, u, ws, conv string) (workspaceagent.Conversation, bool, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rec := range s.intakes {
		if rec.UserID == u && rec.WorkspaceID == ws && rec.ConversationID == conv {
			return rec.Acceptance.Conversation, true, true, nil
		}
	}
	items, ok := s.convs[cacheKey(u, ws)]
	if !ok {
		return workspaceagent.Conversation{}, false, false, nil
	}
	for _, item := range items {
		if item.ID == conv {
			return item, true, true, nil
		}
	}
	return workspaceagent.Conversation{}, false, true, nil
}
func (s *memoryWakeStore) CancelPendingTurn(_ context.Context, u, ws, conv, turn string, rev uint64, now time.Time) (workspaceagent.Turn, workspaceagent.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.intakes {
		rec := &s.intakes[i]
		if rec.UserID != u || rec.WorkspaceID != ws || rec.ConversationID != conv || rec.TurnID != turn || rec.Status != workspaceagent.WakeIntakePending {
			continue
		}
		if rev != 0 && rec.Revision != rev {
			continue
		}
		rec.Status = workspaceagent.WakeIntakeCanceled
		rec.Revision++
		rec.UpdatedAt = now
		return workspaceagent.CanceledWakeResult(*rec, now)
	}
	return workspaceagent.Turn{}, workspaceagent.Event{}, workspaceagent.ErrNotFound
}
func (s *memoryWakeStore) RecoverStaleHandingOff(context.Context, time.Time, time.Time) error {
	return nil
}
func (s *memoryWakeStore) ClaimNextPending(_ context.Context, now time.Time) (workspaceagent.WakeIntakeRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.intakes {
		if s.intakes[i].Status != workspaceagent.WakeIntakePending || s.intakes[i].NextAttemptAt.After(now) {
			continue
		}
		s.intakes[i].Status = workspaceagent.WakeIntakeHandingOff
		s.intakes[i].Revision++
		s.intakes[i].UpdatedAt = now
		return s.intakes[i], true, nil
	}
	return workspaceagent.WakeIntakeRecord{}, false, nil
}
func (s *memoryWakeStore) MarkHandedOff(_ context.Context, id string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.intakes {
		if s.intakes[i].ID != id {
			continue
		}
		s.intakes[i].Status = workspaceagent.WakeIntakeHandedOff
		s.intakes[i].Revision++
		s.intakes[i].UpdatedAt = now
	}
	return nil
}
func (s *memoryWakeStore) ReschedulePending(_ context.Context, id string, next time.Time, attempts int, msg string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.intakes {
		if s.intakes[i].ID != id {
			continue
		}
		s.intakes[i].Status = workspaceagent.WakeIntakePending
		s.intakes[i].NextAttemptAt = next
		s.intakes[i].AttemptCount = attempts
		s.intakes[i].FailureMessage = msg
		s.intakes[i].UpdatedAt = now
	}
	return nil
}
func (s *memoryWakeStore) MarkFailed(_ context.Context, id, code, msg string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.intakes {
		if s.intakes[i].ID != id {
			continue
		}
		s.intakes[i].Status = workspaceagent.WakeIntakeFailed
		s.intakes[i].Revision++
		s.intakes[i].FailureCode = code
		s.intakes[i].FailureMessage = msg
		s.intakes[i].UpdatedAt = now
	}
	return nil
}
func (s *memoryWakeStore) FailConversationPending(_ context.Context, u, ws, conv, code, msg string, now time.Time) error {
	return nil
}
func (s *memoryWakeStore) CleanupTerminal(context.Context, time.Time) error { return nil }
func (s *memoryWakeStore) SaveCachedConversations(_ context.Context, u, ws string, items []workspaceagent.Conversation, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.convs[cacheKey(u, ws)] = workspaceagent.SlimCachedConversations(items)
	return nil
}
func (s *memoryWakeStore) UpsertCachedConversations(_ context.Context, u, ws string, items []workspaceagent.Conversation, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := cacheKey(u, ws)
	s.convs[k] = workspaceagent.MergeSlimCachedConversations(s.convs[k], workspaceagent.SlimCachedConversations(items))
	return nil
}
func (s *memoryWakeStore) RemoveCachedConversations(_ context.Context, u, ws string, ids []string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := cacheKey(u, ws)
	if cur, ok := s.convs[k]; ok {
		s.convs[k] = workspaceagent.FilterOutConversationIDs(cur, ids)
	}
	return nil
}
func (s *memoryWakeStore) LoadCachedConversations(_ context.Context, u, ws string) ([]workspaceagent.Conversation, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, ok := s.convs[cacheKey(u, ws)]
	return append([]workspaceagent.Conversation(nil), items...), ok, nil
}
func (s *memoryWakeStore) SaveCachedProjects(_ context.Context, u, ws string, raw json.RawMessage, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[cacheKey(u, ws)] = append(json.RawMessage(nil), raw...)
	return nil
}
func (s *memoryWakeStore) LoadCachedProjects(_ context.Context, u, ws string) (json.RawMessage, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.projects[cacheKey(u, ws)]
	return raw, ok, nil
}
func (s *memoryWakeStore) UpsertCachedProject(_ context.Context, u, ws string, projectJSON json.RawMessage, _ time.Time) error {
	projectID := workspaceagent.ExtractJSONObjectID(projectJSON)
	if projectID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := cacheKey(u, ws)
	var items []json.RawMessage
	if cur, ok := s.projects[k]; ok && len(cur) > 0 && string(cur) != "null" {
		if err := json.Unmarshal(cur, &items); err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(workspaceagent.UpsertRawProjectSlice(items, projectID, projectJSON))
	if err != nil {
		return err
	}
	s.projects[k] = encoded
	return nil
}
func (s *memoryWakeStore) RemoveCachedProject(_ context.Context, u, ws, proj string, _ time.Time) error {
	if proj == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := cacheKey(u, ws)
	cur, ok := s.projects[k]
	if !ok || len(cur) == 0 || string(cur) == "null" {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(cur, &items); err != nil {
		return err
	}
	encoded, err := json.Marshal(workspaceagent.RemoveRawProjectFromSlice(items, proj))
	if err != nil {
		return err
	}
	s.projects[k] = encoded
	return nil
}
func (s *memoryWakeStore) SaveCachedProjectThreads(_ context.Context, u, ws, proj string, raw json.RawMessage, _ time.Time) error {
	slim, err := workspaceagent.SlimCachedProjectThreadsJSON(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.threads[cacheKey(u, ws)+"\x00"+proj] = slim
	return nil
}
func (s *memoryWakeStore) UpsertCachedProjectThread(_ context.Context, u, ws, proj string, threadJSON json.RawMessage, _ time.Time) error {
	if proj == "" {
		return nil
	}
	incoming, err := workspaceagent.SingleSlimCachedThread(threadJSON)
	if err != nil || incoming.ID == "" {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := cacheKey(u, ws) + "\x00" + proj
	var items []workspaceagent.SlimCachedThread
	if cur, ok := s.threads[k]; ok && len(cur) > 0 && string(cur) != "null" {
		if err = json.Unmarshal(cur, &items); err != nil {
			return err
		}
	}
	encoded, err := json.Marshal(workspaceagent.UpsertSlimThreadSlice(items, incoming))
	if err != nil {
		return err
	}
	s.threads[k] = encoded
	return nil
}
func (s *memoryWakeStore) RenameCachedProjectThread(_ context.Context, u, ws, proj, threadID, title string, now time.Time) error {
	if proj == "" || threadID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := cacheKey(u, ws) + "\x00" + proj
	cur, ok := s.threads[k]
	if !ok || len(cur) == 0 || string(cur) == "null" {
		return nil
	}
	var items []workspaceagent.SlimCachedThread
	if err := json.Unmarshal(cur, &items); err != nil {
		return err
	}
	if !workspaceagent.RenameSlimThreadInSlice(items, threadID, title, now) {
		return nil
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return err
	}
	s.threads[k] = encoded
	return nil
}
func (s *memoryWakeStore) LoadCachedProjectThreads(_ context.Context, u, ws, proj string) (json.RawMessage, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, ok := s.threads[cacheKey(u, ws)+"\x00"+proj]
	return append(json.RawMessage(nil), raw...), ok, nil
}
func (s *memoryWakeStore) RemoveCachedProjectThreads(_ context.Context, u, ws, proj string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.threads, cacheKey(u, ws)+"\x00"+proj)
	return nil
}

type coldAwareMemoryRepo struct {
	*chattest.MemoryRepository
	stateMu        sync.Mutex
	online         bool
	projectGetJSON json.RawMessage
}

func newColdAwareMemoryRepo() *coldAwareMemoryRepo {
	return &coldAwareMemoryRepo{MemoryRepository: chattest.NewMemoryRepository()}
}
func (r *coldAwareMemoryRepo) setOnline(v bool) { r.stateMu.Lock(); r.online = v; r.stateMu.Unlock() }
func (r *coldAwareMemoryRepo) isOnline() bool {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	return r.online
}
func (r *coldAwareMemoryRepo) appendLiveEvent(_ string, ev workspaceagent.Event) error {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	event := r.AssignCursorLocked(ev)
	r.Events[event.TurnID] = append(r.Events[event.TurnID], event)
	r.PublishLocked(event)
	return nil
}
func (r *coldAwareMemoryRepo) FindAcceptance(ctx context.Context, ws, user, key string, kind workspaceagent.ConversationType) (workspaceagent.Acceptance, error) {
	if !r.isOnline() && kind != workspaceagent.ConversationTypeAssistantChat {
		return workspaceagent.Acceptance{}, workspaceagent.ErrAgentServerUnavailable
	}
	return r.MemoryRepository.FindAcceptance(ctx, ws, user, key, kind)
}
func (r *coldAwareMemoryRepo) ListConversations(ctx context.Context, u, ws string, kind workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	if !r.isOnline() && kind != workspaceagent.ConversationTypeAssistantChat {
		return nil, workspaceagent.ErrAgentServerUnavailable
	}
	return r.MemoryRepository.ListConversations(ctx, u, ws, kind)
}
func (r *coldAwareMemoryRepo) ListPersonalConversations(ctx context.Context, u, ws string, kind workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	if !r.isOnline() && kind != workspaceagent.ConversationTypeAssistantChat {
		return nil, workspaceagent.ErrAgentServerUnavailable
	}
	items, err := r.MemoryRepository.ListConversations(ctx, u, ws, kind)
	sort.Slice(items, func(i, j int) bool { return items[i].UpdatedAt.After(items[j].UpdatedAt) })
	return items, err
}
func (r *coldAwareMemoryRepo) GetConversation(ctx context.Context, u, ws, id string) (workspaceagent.ConversationDetail, error) {
	if !r.isOnline() {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrAgentServerUnavailable
	}
	return r.MemoryRepository.GetConversation(ctx, u, ws, id)
}
func (r *coldAwareMemoryRepo) GetConversationBinding(ctx context.Context, u, id string) (workspaceagent.Conversation, error) {
	if !r.isOnline() {
		return workspaceagent.Conversation{}, workspaceagent.ErrAgentServerUnavailable
	}
	return r.MemoryRepository.GetConversationBinding(ctx, u, id)
}
func (r *coldAwareMemoryRepo) SubscribeEvents(ctx context.Context, u, ws, id string, after uint64) (workspaceagent.EventSubscription, error) {
	if !r.isOnline() {
		return workspaceagent.EventSubscription{}, workspaceagent.ErrAgentServerUnavailable
	}
	return r.MemoryRepository.SubscribeEvents(ctx, u, ws, id, after)
}
func (r *coldAwareMemoryRepo) ListUserQuestions(context.Context, string, string, string) ([]userquestionv1.Question, error) {
	if !r.isOnline() {
		return nil, workspaceagent.ErrAgentServerUnavailable
	}
	return []userquestionv1.Question{}, nil
}
func (r *coldAwareMemoryRepo) GetUserQuestion(context.Context, string, string, string, string) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, workspaceagent.ErrNotFound
}
func (r *coldAwareMemoryRepo) RespondUserQuestion(context.Context, string, string, string, userquestionv1.RespondRequest) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, workspaceagent.ErrNotFound
}
func (r *coldAwareMemoryRepo) DeliverUserQuestion(context.Context, string, string, string, userquestionv1.DeliverRequest) (userquestionv1.Question, error) {
	return userquestionv1.Question{}, workspaceagent.ErrNotFound
}
func (r *coldAwareMemoryRepo) CallProject(_ context.Context, _ string, q api.Request) (json.RawMessage, error) {
	if !r.isOnline() {
		return nil, workspaceagent.ErrAgentServerUnavailable
	}
	if q.Operation == "project.list" {
		return json.RawMessage(`[{"id":"proj-1","name":"WakeProject"}]`), nil
	}
	if q.Operation == "project.get" && len(r.projectGetJSON) > 0 {
		return r.projectGetJSON, nil
	}
	if q.Operation == "project.thread.list" {
		return json.RawMessage(`[{"id":"thread-1","workspaceId":"ws-wake","projectId":"proj-1","parentConversationId":"chat-main","kind":"discussion","name":"disc","title":"子讨论 1","objective":"secret-objective","state":"active","repositories":[],"revision":1}]`), nil
	}
	if q.Operation == "project.create" || q.Operation == "project.update" {
		return q.Value, nil
	}
	if q.Operation == "project.thread.archive" {
		var req struct {
			Archived bool `json:"archived"`
		}
		_ = json.Unmarshal(q.Value, &req)
		return json.Marshal(api.Thread{
			ID: q.ConversationID, WorkspaceID: q.WorkspaceID, ProjectID: q.ProjectID,
			ParentConversationID: "chat-main", Kind: "discussion", Name: "disc", Title: "重命名子讨论",
			State: api.ThreadActive, Archived: req.Archived, Revision: 2,
		})
	}
	return json.RawMessage(`{}`), nil
}

type wakeStubCoordinator struct {
	mu          sync.Mutex
	snap        workspaceagent.PersonalSandboxSnapshot
	ensureCalls int
}

func (c *wakeStubCoordinator) PersonalSandboxState(context.Context, identity.Principal) (workspaceagent.PersonalSandboxSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.snap.RecoveryRequired {
		return c.snap, workspaceagent.ErrSandboxRecoveryRequired
	}
	return c.snap, nil
}
func (c *wakeStubCoordinator) EnsurePersonalSandbox(context.Context, identity.Principal, string) (workspaceagent.PersonalSandboxSnapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureCalls++
	if c.snap.RecoveryRequired {
		return c.snap, workspaceagent.ErrSandboxRecoveryRequired
	}
	return c.snap, nil
}
func (c *wakeStubCoordinator) setReady(v bool) {
	c.mu.Lock()
	c.snap = workspaceagent.PersonalSandboxSnapshot{Exists: true, Ready: v, Healthy: v, ColdOrWaking: !v, Waking: !v}
	c.mu.Unlock()
}
func (c *wakeStubCoordinator) setColdStopped() {
	c.mu.Lock()
	c.snap = workspaceagent.PersonalSandboxSnapshot{Exists: true, ColdOrWaking: true, Stopped: true}
	c.mu.Unlock()
}
func (c *wakeStubCoordinator) setWaking() {
	c.mu.Lock()
	c.snap = workspaceagent.PersonalSandboxSnapshot{Exists: true, ColdOrWaking: true, Waking: true}
	c.mu.Unlock()
}
func (c *wakeStubCoordinator) setFaulted() {
	c.mu.Lock()
	c.snap = workspaceagent.PersonalSandboxSnapshot{Exists: true}
	c.mu.Unlock()
}
func (c *wakeStubCoordinator) setRecoveryRequired() {
	c.mu.Lock()
	c.snap = workspaceagent.PersonalSandboxSnapshot{Exists: true, RecoveryRequired: true}
	c.mu.Unlock()
}

type wakeStubPrincipalResolver struct{ principal identity.Principal }

func (r wakeStubPrincipalResolver) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return r.principal, nil
}

type wakeStubModelResolver struct{}

func (wakeStubModelResolver) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return testModelLock, nil
}
func (wakeStubModelResolver) LockDefaultForRuntime(context.Context, string) (workspaceagent.ModelLock, error) {
	return testModelLock, nil
}
func (wakeStubModelResolver) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return modelconfig.FrozenModel{Protocol: testModelLock.Protocol, BaseURL: testModelLock.BaseURL, Model: testModelLock.ModelID, Capabilities: modelv1.Capabilities{ContextWindowTokens: 32000}}, nil
}

type wakeStubSidecarRuntime struct{}

func (wakeStubSidecarRuntime) Run(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	return agentruntime.RuntimeResult{Text: "sidecar-cold-ok"}, nil
}

type wakeStubConversationWorkspace struct{}

func (wakeStubConversationWorkspace) Prepare(_ context.Context, _ identity.Principal, _, _ string) (conversationworkspace.Binding, error) {
	return conversationworkspace.Binding{Path: "/workspace", EnvironmentGeneration: 1}, nil
}
func (wakeStubConversationWorkspace) PrepareProject(_ context.Context, _ identity.Principal, _, _, _ string) (conversationworkspace.Binding, error) {
	return conversationworkspace.Binding{Path: "/workspace", EnvironmentGeneration: 1}, nil
}
func (wakeStubConversationWorkspace) ListFiles(context.Context, identity.Principal, string, string, conversationworkspace.Scope) (conversationworkspace.FileList, error) {
	return conversationworkspace.FileList{}, nil
}
func (wakeStubConversationWorkspace) ReadFile(context.Context, identity.Principal, string, string, conversationworkspace.Scope, string, int64, int) (conversationworkspace.FileChunk, error) {
	return conversationworkspace.FileChunk{}, nil
}
func (wakeStubConversationWorkspace) CloneRepository(context.Context, identity.Principal, conversationworkspace.RepositoryCloneRequest, conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositoryCloneResult, error) {
	return conversationworkspace.RepositoryCloneResult{}, nil
}

func newTestWakeRecord(id, user, ws, conv, msg, key string, isNew bool, now time.Time) workspaceagent.WakeIntakeRecord {
	turnID := workspaceagent.StableTurnID(user, ws, key, workspaceagent.ConversationTypeAgentSession)
	return workspaceagent.WakeIntakeRecord{
		ID: id, UserID: user, WorkspaceID: ws, ConversationID: conv, MessageID: msg, TurnID: turnID,
		IdempotencyKey: key, RequestSHA256: "sha256:" + key, IsNewConversation: isNew, Status: workspaceagent.WakeIntakePending,
		Revision: 1, NextAttemptAt: now, Request: workspaceagent.SubmitTurnRequest{WorkspaceID: ws, ConversationID: conv, Text: "hi", IdempotencyKey: key, ConversationType: workspaceagent.ConversationTypeAgentSession},
		Acceptance: workspaceagent.Acceptance{
			Conversation: workspaceagent.Conversation{ID: conv, UserID: user, WorkspaceID: ws, Type: workspaceagent.ConversationTypeAgentSession, Title: "hi", CreatedAt: now, UpdatedAt: now},
			Message:      workspaceagent.Message{ID: msg, ConversationID: conv, Role: "user", Text: "hi", TurnID: turnID, CreatedAt: now},
			Turn:         workspaceagent.Turn{ID: turnID, ConversationID: conv, WorkspaceID: ws, UserID: user, MessageID: msg, Status: workspaceagent.TurnQueued, Revision: 1, NextEventSequence: 1, CreatedAt: now, UpdatedAt: now},
		},
		CreatedAt: now, UpdatedAt: now,
	}
}

func TestSandboxWakeDirectoryCacheSyncAcrossProjectAndThreadMutations(t *testing.T) {
	const ws, user = "ws-wake-sync", "user-wake-sync"
	store := newMemoryWakeStore()
	repo := newColdAwareMemoryRepo()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-sync", SHA256: snapshotSHA256}})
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
	(*app.SandboxCoordinatorPtrForTest()) = coord
	(*app.WakeStorePtrForTest()) = store
	ctx := identity.WithPrincipal(t.Context(), principals.principal)

	coord.setReady(true)
	repo.setOnline(true)
	// 先热化已有项目与子讨论缓存，并创建一条子讨论会话以便验证重命名同步。
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.list", WorkspaceID: ws}); err != nil {
		t.Fatal(err)
	}
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.thread.list", WorkspaceID: ws, ProjectID: "proj-1"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := repo.PrepareConversation(ctx, workspaceagent.Conversation{
		ID: "thread-1", UserID: user, WorkspaceID: ws, ProjectID: "proj-1", ProjectRole: "discussion",
		ParentConversationID: "chat-main", ThreadID: "thread-1", Type: workspaceagent.ConversationTypeAgentSession,
		Title: "子讨论 1", RuntimeID: "pi", ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1,
		AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1,
		CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. project.create 增量写入 projects_json，project.update 归档与恢复同步更新缓存。
	createdRaw, _ := json.Marshal(api.Project{ID: "proj-2", UserID: user, WorkspaceID: ws, Name: "新建冷态项目", Revision: 1, Archived: false})
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.create", WorkspaceID: ws, ProjectID: "proj-2", IdempotencyKey: "k-create-p2", Value: createdRaw}); err != nil {
		t.Fatal(err)
	}
	archivedRaw, _ := json.Marshal(api.Project{ID: "proj-2", UserID: user, WorkspaceID: ws, Name: "新建冷态项目", Revision: 2, Archived: true})
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.update", WorkspaceID: ws, ProjectID: "proj-2", ExpectedRevision: 1, Value: archivedRaw}); err != nil {
		t.Fatal(err)
	}
	// 2. RenameConversation 与 project.thread.archive 同步更新线程和会话缓存。
	if _, err := app.RenameConversation(ctx, principals.principal, workspaceagent.RenameConversationRequest{WorkspaceID: ws, ConversationID: "thread-1", Title: "重命名子讨论"}); err != nil {
		t.Fatal(err)
	}
	threadsAfterRename, ok, err := store.LoadCachedProjectThreads(ctx, user, ws, "proj-1")
	if err != nil || !ok || !strings.Contains(string(threadsAfterRename), "重命名子讨论") {
		t.Fatalf("cached threads after rename = (%s, %v, %v)", string(threadsAfterRename), ok, err)
	}
	archiveReq, _ := json.Marshal(map[string]any{"archived": true})
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.thread.archive", WorkspaceID: ws, ProjectID: "proj-1", ConversationID: "thread-1", ExpectedRevision: 1, Value: archiveReq}); err != nil {
		t.Fatal(err)
	}
	threadsAfterArchive, ok, err := store.LoadCachedProjectThreads(ctx, user, ws, "proj-1")
	if err != nil || !ok || !strings.Contains(string(threadsAfterArchive), `"archived":true`) {
		t.Fatalf("cached threads after archive = (%s, %v, %v)", string(threadsAfterArchive), ok, err)
	}
	// 3. project.delete 移除已缓存项目。
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.delete", WorkspaceID: ws, ProjectID: "proj-1"}); err != nil {
		t.Fatal(err)
	}

	// 切换到 Stopped 冷态并确认冷读返回最新状态，且零次调用 EnsurePersonalSandbox。
	coord.setColdStopped()
	repo.setOnline(false)
	listedProjectsRaw, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.list", WorkspaceID: ws})
	if err != nil {
		t.Fatal(err)
	}
	var listedProjects []api.Project
	if err := json.Unmarshal(listedProjectsRaw, &listedProjects); err != nil || len(listedProjects) != 1 || listedProjects[0].ID != "proj-2" || !listedProjects[0].Archived {
		t.Fatalf("cold projects after mutations = %s (err=%v)", string(listedProjectsRaw), err)
	}
	if _, err := app.ProjectOperation(ctx, principals.principal, api.Request{Operation: "project.update", WorkspaceID: ws, ProjectID: "proj-2", ExpectedRevision: 2, Value: createdRaw}); !errors.Is(err, workspaceagent.ErrAgentServerUnavailable) {
		t.Fatalf("expected offline project.update to return ErrAgentServerUnavailable, got %v", err)
	}
	if coord.ensureCalls != 0 {
		t.Fatalf("expected 0 EnsurePersonalSandbox calls, got %d", coord.ensureCalls)
	}
	convs, err := app.ListPersonalConversations(ctx, principals.principal, ws, workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(convs) != 1 || convs[0].Title != "重命名子讨论" {
		t.Fatalf("cold conversations after rename = (%#v, %v)", convs, err)
	}
}

func TestWakeOverlayAssignsMonotonicPositiveOrdinal(t *testing.T) {
	now := time.Now().UTC()
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "conv-wake-ord", UserID: "user-1", WorkspaceID: "ws-1", Type: workspaceagent.ConversationTypeAgentSession},
		History:      &api.HistoryMetadata{Version: 1, PageMessageIDs: []string{"m-old"}},
		Messages: []workspaceagent.Message{
			{ID: "m-old", ConversationID: "conv-wake-ord", Role: "assistant", Text: "old", Ordinal: 8, CreatedAt: now.Add(-time.Minute)},
		},
		Turns: []workspaceagent.Turn{},
	}
	req := workspaceagent.SubmitTurnRequest{
		WorkspaceID: "ws-1", ConversationID: "conv-wake-ord", ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text: "wake input", IdempotencyKey: "k-wake",
	}
	acc, err := workspaceagent.SynthesizeWakeAcceptance("user-1", "conv-wake-ord", "m-wake", "t-wake", snapshotSHA256, req, testModelLock, workspaceagent.AgentSessionSelection{}, false, now)
	if err != nil {
		t.Fatal(err)
	}
	rec := workspaceagent.WakeIntakeRecord{
		ID: "intake-1", UserID: "user-1", WorkspaceID: "ws-1", ConversationID: "conv-wake-ord",
		MessageID: "m-wake", TurnID: "t-wake", Request: req, Acceptance: acc,
		Status: workspaceagent.WakeIntakePending, CreatedAt: now, UpdatedAt: now,
	}
	out := workspaceagent.OverlayLoadedConversation(detail, []workspaceagent.WakeIntakeRecord{rec}, nil)
	if len(out.Messages) != 2 || out.Messages[1].ID != "m-wake" || out.Messages[1].Ordinal != 10 {
		t.Fatalf("wake overlay ordinal=%+v", out.Messages)
	}
	var payload struct {
		MessageID string                 `json:"messageId"`
		Message   workspaceagent.Message `json:"message"`
	}
	if err := json.Unmarshal(out.Events[0].Data, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MessageID != "m-wake" || payload.Message.Ordinal != 10 {
		t.Fatalf("wake turn.accepted missing ordinal message: %+v", payload)
	}
}
