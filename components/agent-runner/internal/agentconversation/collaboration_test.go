package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestDirectDispatchSQLiteIdempotencyScopeAndResultProjection(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "direct", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "新会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := s.Prepare(ctx, conversation); err != nil {
		t.Fatal(err)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": "direct", "actorUserId": "owner"})
	}
	rec := map[string]any{"id": "direct-rec", "workspaceId": "workspace", "conversationId": "direct", "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "member-key"}
	if _, err := s.Collaboration(ctx, "workspace", "direct", "members.recommend", api.Collaboration{Key: "member-key", Value: encode(rec), Event: event("rec-event")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "direct-member", "workspaceId": "workspace", "conversationId": "direct", "userId": "owner", "recommendationId": "direct-rec", "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.2.3", "displayName": "小林"}, "executionBinding": map[string]string{"runtimeId": "codex", "gatewayId": "gateway", "model": "model"}}
	if _, err := s.Collaboration(ctx, "workspace", "direct", "members.decide", api.Collaboration{ID: "direct-rec", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("confirmed-event")}); err != nil {
		t.Fatal(err)
	}
	dispatch := api.DirectDispatch{SessionID: "direct-member", AgentAssetID: "agent-a", ReleaseVersion: "1.2.3", DisplayName: "小林", Instruction: "检查实现", MessageID: "direct-message", TurnID: "direct-turn", RequestSHA256: strings.Repeat("a", 64)}
	first, err := s.DirectDispatch(ctx, "workspace", "direct", "dispatch-key", dispatch)
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.DirectDispatch(ctx, "workspace", "direct", "dispatch-key", dispatch)
	if err != nil || again.Acceptance.Turn.ID != first.Acceptance.Turn.ID || !first.Fresh || again.Fresh {
		t.Fatalf("idempotent dispatch=%+v err=%v", again, err)
	}
	progress := agentbotv1.Event{Sequence: 1, Kind: "thought", Text: "正在检查调用链"}
	if err = s.AppendMemberProgress(ctx, "workspace", "direct", "direct-turn", "direct-member", progress); err != nil {
		t.Fatalf("append member progress: %v", err)
	}
	if err = s.AppendMemberProgress(ctx, "workspace", "direct", "direct-turn", "direct-member", progress); err != nil {
		t.Fatalf("duplicate member progress: %v", err)
	}
	if err = s.AppendMemberProgress(ctx, "workspace", "direct", "direct-turn", "foreign-member", agentbotv1.Event{Sequence: 2, Kind: "message", Text: "越权"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross-member progress=%v", err)
	}
	if err = s.AppendMemberProgress(ctx, "workspace", "direct", "direct-turn", "direct-member", agentbotv1.Event{Sequence: 2, Kind: "completed", Text: "不能抢占终态"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("member terminal progress=%v", err)
	}
	dispatch.RequestSHA256 = strings.Repeat("b", 64)
	if _, err = s.DirectDispatch(ctx, "workspace", "direct", "dispatch-key", dispatch); !errors.Is(err, ErrConflict) {
		t.Fatalf("key conflict=%v", err)
	}
	dispatch.RequestSHA256 = strings.Repeat("c", 64)
	dispatch.TurnID = "other-turn"
	dispatch.MessageID = "other-message"
	if _, err = s.DirectDispatch(ctx, "other", "direct", "other-key", dispatch); !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrForbidden) {
		t.Fatalf("cross workspace=%v", err)
	}
	member["status"] = "ready"
	member["revision"] = 2
	member["lastOutput"] = "已完成检查"
	member["_invocationTurnId"] = "direct-turn"
	if _, err = s.Collaboration(ctx, "workspace", "direct", "members.update", api.Collaboration{ID: "direct-member", Revision: 1, Value: encode(member), Event: event("done-event")}); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(ctx, "workspace", "direct")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 2 || detail.Messages[0].Recipient == nil || detail.Messages[1].Sender == nil || detail.Messages[1].Sender.SessionID != "direct-member" || detail.Messages[1].Text != "已完成检查" || detail.Turns[0].Status != "succeeded" || len(detail.Events) != 4 || detail.Events[1].Type != "agent.acp" {
		t.Fatalf("projection=%+v", detail)
	}
	if detail.Conversation.Title != "检查实现" {
		t.Fatalf("first direct dispatch title = %q, want 检查实现", detail.Conversation.Title)
	}
	dispatch.RequestSHA256 = strings.Repeat("a", 64)
	replayed, err := s.DirectDispatch(ctx, "workspace", "direct", "dispatch-key", dispatch)
	if err != nil || replayed.Fresh || replayed.Status != "ready" || replayed.Text != "已完成检查" {
		t.Fatalf("terminal receipt=%+v err=%v", replayed, err)
	}
	secondDispatch := dispatch
	secondDispatch.MessageID = "direct-message-b"
	secondDispatch.TurnID = "direct-turn-b"
	secondDispatch.Instruction = "第二项"
	secondDispatch.RequestSHA256 = strings.Repeat("e", 64)
	if _, err = s.DirectDispatch(ctx, "workspace", "direct", "dispatch-key-b", secondDispatch); err != nil {
		t.Fatal(err)
	}
	member["revision"] = 3
	member["lastOutput"] = "第二项完成"
	member["_invocationTurnId"] = "direct-turn-b"
	if _, err = s.Collaboration(ctx, "workspace", "direct", "members.update", api.Collaboration{ID: "direct-member", Revision: 2, Value: encode(member), Event: event("done-event-b")}); err != nil {
		t.Fatal(err)
	}
	replayed, err = s.DirectDispatch(ctx, "workspace", "direct", "dispatch-key", dispatch)
	if err != nil || replayed.Status != "ready" || replayed.Text != "已完成检查" {
		t.Fatalf("A/B/A receipt=%+v err=%v", replayed, err)
	}
	var batches int
	if err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM collaboration_receipts WHERE conversation='direct'`).Scan(&batches); err != nil || batches != 0 {
		t.Fatalf("unexpected main-agent receipt count=%d err=%v", batches, err)
	}
}

func TestDirectDispatchRecoveryProjectsAttributedFailure(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC()
	conversation := api.Conversation{ID: "recover-direct", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "新会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := s.Prepare(ctx, conversation); err != nil {
		t.Fatal(err)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": "recover-direct", "actorUserId": "owner"})
	}
	rec := map[string]any{"id": "recover-rec", "workspaceId": "workspace", "conversationId": "recover-direct", "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "recover-member"}
	if _, err := s.Collaboration(ctx, "workspace", "recover-direct", "members.recommend", api.Collaboration{Key: "recover-member", Value: encode(rec), Event: event("recover-rec-event")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "recover-member", "workspaceId": "workspace", "conversationId": "recover-direct", "userId": "owner", "recommendationId": "recover-rec", "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.2.3", "displayName": "旧名称"}}
	if _, err := s.Collaboration(ctx, "workspace", "recover-direct", "members.decide", api.Collaboration{ID: "recover-rec", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("recover-confirmed")}); err != nil {
		t.Fatal(err)
	}
	d := api.DirectDispatch{SessionID: "recover-member", AgentAssetID: "agent-a", ReleaseVersion: "1.2.3", DisplayName: "发送时名称", Instruction: "继续工作", MessageID: "recover-message", TurnID: "recover-turn", RequestSHA256: strings.Repeat("d", 64)}
	if _, err := s.DirectDispatch(ctx, "workspace", "recover-direct", "recover-key", d); err != nil {
		t.Fatal(err)
	}
	if err := s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(ctx, "workspace", "recover-direct")
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Messages) != 2 || detail.Messages[1].Sender == nil || detail.Messages[1].Sender.DisplayName != "发送时名称" || detail.Turns[0].Status != "failed" || detail.Turns[0].FailureCode != "agent_server_interrupted" {
		t.Fatalf("recovered=%+v", detail)
	}
}

type completedMember struct {
	memories  int
	appendErr error
}

func (m *completedMember) Get(context.Context, managedrole.GetRequest) (managedrole.Execution, error) {
	return managedrole.Execution{State: managedrole.StateCompleted, Text: "审查完成"}, nil
}
func (m *completedMember) AppendMemory(context.Context, json.RawMessage, managedrole.Execution) error {
	m.memories++
	return m.appendErr
}

func TestLocalManagedCompletionDoesNotWriteLegacyMemoryAndReportsNotCollected(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	q := fixture("append-failure")
	if _, _, err := s.Accept(ctx, q, "start"); err != nil {
		t.Fatal(err)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": "append-failure", "actorUserId": "owner"})
	}
	recommendation := map[string]any{"id": "recommendation", "workspaceId": "workspace", "conversationId": "append-failure", "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "append-failure-key"}
	if _, err := s.Collaboration(ctx, "workspace", "append-failure", "members.recommend", api.Collaboration{Key: "append-failure-key", Value: encode(recommendation), Event: event("recommended")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "reviewer", "workspaceId": "workspace", "conversationId": "append-failure", "userId": "owner", "recommendationId": "recommendation", "status": "working", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "hub-reviewer"}, "executionBinding": map[string]string{"runtimeId": "claude"}, "executionId": "execution", "lastInvocationId": "invocation"}
	if _, err := s.Collaboration(ctx, "workspace", "append-failure", "members.decide", api.Collaboration{ID: "recommendation", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("confirmed")}); err != nil {
		t.Fatal(err)
	}
	reader := &completedMember{appendErr: errors.New("private memory storage error")}
	if err := s.reconcileMembers(ctx, reader); err != nil {
		t.Fatal(err)
	}
	if reader.memories != 0 {
		t.Fatalf("legacy memory append was called %d times", reader.memories)
	}
	value, err := s.Collaboration(ctx, "workspace", "append-failure", "members.get", api.Collaboration{Kind: "member", ID: "reviewer"})
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Status, LastOutput, LastFailureCode, MemoryStatus string }
	if err = json.Unmarshal(encode(value), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "ready" || got.LastOutput != "审查完成" || got.LastFailureCode != "" || got.MemoryStatus != "not_collected" {
		t.Fatalf("member=%+v", got)
	}
	listed, err := s.Collaboration(ctx, "workspace", "append-failure", "members.list", api.Collaboration{})
	if err != nil {
		t.Fatal(err)
	}
	events := listed.(map[string][]json.RawMessage)["events"]
	found := false
	for _, event := range events {
		var value struct {
			Data json.RawMessage `json:"data"`
		}
		var data map[string]string
		if json.Unmarshal(event, &value) == nil && json.Unmarshal(value.Data, &data) == nil && data["memoryStatus"] == "not_collected" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("completion event lacks not_collected marker: %s", events)
	}
}

func TestMemberConfirmationCASAndLocalCompletion(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	q := fixture("team")
	if _, _, e := s.Accept(ctx, q, "start"); e != nil {
		t.Fatal(e)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": "team", "actorUserId": "owner"})
	}
	rec := map[string]any{"id": "recommendation", "workspaceId": "workspace", "conversationId": "team", "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "recommend-key"}
	request := api.Collaboration{Key: "recommend-key", Value: encode(rec), Event: event("recommended")}
	if _, e := s.Collaboration(ctx, "workspace", "team", "members.recommend", request); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Collaboration(ctx, "workspace", "team", "members.recommend", request); !errors.Is(e, ErrConflict) {
		t.Fatalf("duplicate: %v", e)
	}
	member := map[string]any{"id": "reviewer", "workspaceId": "workspace", "conversationId": "team", "userId": "owner", "recommendationId": "recommendation", "status": "working", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "hub-reviewer"}, "executionBinding": map[string]string{"runtimeId": "claude"}, "executionId": "execution", "lastInvocationId": "invocation"}
	decide := api.Collaboration{ID: "recommendation", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("confirmed")}
	if _, e := s.Collaboration(ctx, "other", "team", "members.decide", decide); !errors.Is(e, ErrForbidden) {
		t.Fatalf("scope: %v", e)
	}
	if _, e := s.Collaboration(ctx, "workspace", "team", "members.decide", decide); e != nil {
		t.Fatal(e)
	}
	member["revision"] = 2
	member["executionBinding"] = map[string]string{"runtimeId": "codex"}
	if _, e := s.Collaboration(ctx, "workspace", "team", "members.update", api.Collaboration{ID: "reviewer", Revision: 1, Value: encode(member), Event: event("bad-update")}); !errors.Is(e, ErrConflict) {
		t.Fatalf("binding switched: %v", e)
	}
	reader := &completedMember{}
	if e := s.reconcileMembers(ctx, reader); e != nil {
		t.Fatal(e)
	}
	if e := s.reconcileMembers(ctx, reader); e != nil {
		t.Fatal(e)
	}
	value, e := s.Collaboration(ctx, "workspace", "team", "members.get", api.Collaboration{Kind: "member", ID: "reviewer"})
	if e != nil {
		t.Fatal(e)
	}
	var got struct {
		Status, LastOutput string
		Revision           uint64
	}
	if e = json.Unmarshal(encode(value), &got); e != nil {
		t.Fatal(e)
	}
	if got.Status != "ready" || got.LastOutput != "审查完成" || got.Revision != 2 || reader.memories != 0 {
		t.Fatalf("completion: %+v memory=%d", got, reader.memories)
	}
}

func TestProposalTransactionAndContextRecovery(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	q := fixture("approval")
	a, _, e := s.Accept(ctx, q, "start")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.CleanContext(ctx, "workspace", "approval", "clean"); !errors.Is(e, ErrActive) {
		t.Fatalf("active clean: %v", e)
	}
	edited, e := s.EditQueued(ctx, "workspace", "approval", a.Turn.ID, "修改后的请求", 1)
	if e != nil || edited.Revision != 2 {
		t.Fatalf("edit: %+v %v", edited, e)
	}
	if e = s.Start(ctx, "workspace", "approval", a.Turn.ID); e != nil {
		t.Fatal(e)
	}
	p := map[string]any{"id": "proposal", "workspaceId": "workspace", "conversationId": "approval", "userId": "owner", "turnId": a.Turn.ID, "status": "pending", "revision": 1}
	if _, e = s.Proposal(ctx, api.Request{Operation: "proposal.create", WorkspaceID: "workspace", ConversationID: "approval", Value: encode(p)}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Proposal(ctx, api.Request{Operation: "proposal.complete", WorkspaceID: "workspace", TurnID: "proposal", IdempotencyKey: "decision", Value: encode(map[string]bool{"ok": true})}); !errors.Is(e, ErrConflict) {
		t.Fatalf("unapproved: %v", e)
	}
	decision := api.Request{Operation: "proposal.decide", WorkspaceID: "workspace", TurnID: "proposal", ExpectedRevision: 1, IdempotencyKey: "decision", Status: "approve"}
	if _, e = s.Proposal(ctx, decision); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Proposal(ctx, decision); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Proposal(ctx, api.Request{Operation: "proposal.complete", WorkspaceID: "workspace", TurnID: "proposal", IdempotencyKey: "decision", Value: encode(map[string]bool{"ok": true})}); e != nil {
		t.Fatal(e)
	}
	if e = s.FailInterrupted(ctx, "workspace", "approval", a.Turn.ID); e != nil {
		t.Fatal(e)
	}
	if e = s.CleanContext(ctx, "workspace", "approval", "clean"); e != nil {
		t.Fatal(e)
	}
	before, e := s.Detail(ctx, "workspace", "approval")
	if e != nil {
		t.Fatal(e)
	}
	if len(before.Proposals) != 1 || before.Conversation.ContextStartAt == nil || before.Messages[0].Text != "修改后的请求" {
		t.Fatalf("detail: %+v", before)
	}
	if e = s.CleanContext(ctx, "workspace", "approval", "clean"); e != nil {
		t.Fatal(e)
	}
	after, _ := s.Detail(ctx, "workspace", "approval")
	if !before.Conversation.ContextStartAt.Equal(*after.Conversation.ContextStartAt) {
		t.Fatal("repeated clear reset context")
	}
	child := before.Conversation
	child.ID = "fork"
	child.ParentConversationID = "approval"
	message := before.Messages[0]
	message.ID = "fork-history-message"
	message.ConversationID = "fork"
	message.TurnID = ""
	if _, e = s.Fork(ctx, "workspace", encode(map[string]any{"child": child, "messages": []api.Message{message}})); e != nil {
		t.Fatal(e)
	}
	q = fixture("fork")
	q.CreateConversation = false
	if _, _, e = s.Accept(ctx, q, "fork-turn"); e != nil {
		t.Fatal(e)
	}
	copied, e := s.Detail(ctx, "workspace", "fork")
	if e != nil || len(copied.Messages) != 2 || copied.Messages[0].Text != "修改后的请求" {
		t.Fatalf("fork: %+v %v", copied, e)
	}
}

func TestDirectDispatchPersistsRequestedActionModeAndEmitsTurnActionMode(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC()
	conversation := api.Conversation{
		ID:                    "direct-action-mode",
		UserID:                "owner",
		WorkspaceID:           "workspace",
		Type:                  "agent_session",
		Title:                 "新会话",
		RuntimeID:             "claude",
		AgentBotID:            "assistant",
		AgentBotRevision:      1,
		EnvironmentGeneration: 1,
		ActionMode:            "smart_approval",
		ActionModeRevision:    1,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	if _, err := s.Prepare(ctx, conversation); err != nil {
		t.Fatal(err)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": conversation.ID, "actorUserId": "owner"})
	}
	rec := map[string]any{"id": "rec-mode", "workspaceId": "workspace", "conversationId": conversation.ID, "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "member-mode"}
	if _, err := s.Collaboration(ctx, "workspace", conversation.ID, "members.recommend", api.Collaboration{Key: "member-mode", Value: encode(rec), Event: event("rec-mode-ev")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "member-mode", "workspaceId": "workspace", "conversationId": conversation.ID, "userId": "owner", "recommendationId": "rec-mode", "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.0.0", "displayName": "运营查询助手"}}
	if _, err := s.Collaboration(ctx, "workspace", conversation.ID, "members.decide", api.Collaboration{ID: "rec-mode", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("decide-mode-ev")}); err != nil {
		t.Fatal(err)
	}
	dispatch := api.DirectDispatch{
		SessionID:      "member-mode",
		AgentAssetID:   "agent-a",
		ReleaseVersion: "1.0.0",
		DisplayName:    "运营查询助手",
		Instruction:    "现在有几个用户？",
		MessageID:      "msg-mode-1",
		TurnID:         "turn-mode-1",
		ActionMode:     "automatic",
		RequestSHA256:  strings.Repeat("e", 64),
	}
	if _, err := s.DirectDispatch(ctx, "workspace", conversation.ID, "key-mode-1", dispatch); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(ctx, "workspace", conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Conversation.ActionMode != "automatic" || detail.Conversation.ActionModeRevision != 2 {
		t.Fatalf("conversation action mode = %q rev=%d, want automatic rev=2", detail.Conversation.ActionMode, detail.Conversation.ActionModeRevision)
	}
	turnMode, err := s.TurnActionMode(ctx, "workspace", conversation.ID, dispatch.TurnID)
	if err != nil || turnMode != "automatic" {
		t.Fatalf("TurnActionMode = %q, err=%v, want automatic", turnMode, err)
	}
}

func TestDirectDispatchFirstMessageAutoTitlesAndStripsMention(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := context.Background()
	now := time.Now().UTC()
	conversation := api.Conversation{
		ID: "direct-title", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session",
		Title: "新会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1,
		EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now,
	}
	if _, err := s.Prepare(ctx, conversation); err != nil {
		t.Fatal(err)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": conversation.ID, "actorUserId": "owner"})
	}
	rec := map[string]any{"id": "rec-title", "workspaceId": "workspace", "conversationId": conversation.ID, "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "member-title"}
	if _, err := s.Collaboration(ctx, "workspace", conversation.ID, "members.recommend", api.Collaboration{Key: "member-title", Value: encode(rec), Event: event("rec-title-ev")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "member-title", "workspaceId": "workspace", "conversationId": conversation.ID, "userId": "owner", "recommendationId": "rec-title", "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.0.0", "displayName": "氛围组员工"}}
	if _, err := s.Collaboration(ctx, "workspace", conversation.ID, "members.decide", api.Collaboration{ID: "rec-title", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("decide-title-ev")}); err != nil {
		t.Fatal(err)
	}
	dispatch := api.DirectDispatch{
		SessionID:      "member-title",
		AgentAssetID:   "agent-a",
		ReleaseVersion: "1.0.0",
		DisplayName:    "氛围组员工",
		Instruction:    "@氛围组员工 帮我查一下 Grafana 延迟",
		MessageID:      "msg-title-1",
		TurnID:         "turn-title-1",
		RequestSHA256:  strings.Repeat("f", 64),
	}
	if _, err := s.DirectDispatch(ctx, "workspace", conversation.ID, "key-title-1", dispatch); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(ctx, "workspace", conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Conversation.Title != "帮我查一下 Grafana 延迟" {
		t.Fatalf("title = %q, want %q", detail.Conversation.Title, "帮我查一下 Grafana 延迟")
	}
}
