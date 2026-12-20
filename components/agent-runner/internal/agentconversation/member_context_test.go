package agentconversation

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// 同步执行生产 runContext，供上下文断言在该轮完成后读取执行器。
func runTurnForTest(s *Server, request native.RunRequest) {
	ctx, cancel := context.WithCancel(s.ctx)
	defer cancel()
	s.mu.Lock()
	s.running[request.TurnID] = cancel
	s.wg.Add(1)
	s.mu.Unlock()
	s.runContext(ctx, request)
}

type memberContextExecutor struct{ request native.RunRequest }

func (e *memberContextExecutor) Run(_ context.Context, request native.RunRequest, emit func(native.Event) error) error {
	e.request = request
	return emit(native.Event{Sequence: 1, Kind: "completed", Text: "received"})
}
func (*memberContextExecutor) Permission(context.Context, native.PermissionResponse) error {
	return nil
}

func TestFollowingMainTurnReceivesDirectMemberResultAtExecution(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()
	executor := &memberContextExecutor{}
	server, err := NewServer(context.Background(), s, 7, executor)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	q := fixture("member-context")
	q.Conversation.EnvironmentGeneration = 7
	if _, err := s.Prepare(ctx, q.Conversation); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "reviewer", "workspaceId": "workspace", "conversationId": q.Conversation.ID, "userId": "owner", "status": "ready", "revision": 1, "agent": map[string]string{"displayName": "审查员", "assetId": "review-asset", "releaseVersion": "1.0", "executionKind": "fusion_managed_role"}, "executionBinding": map[string]string{"runtimeId": "claude", "gatewayId": "gateway", "model": "model"}}
	if _, err := s.db.Exec(`INSERT INTO collaboration(id,conversation,kind,revision,document) VALUES(?,?,'member',1,?)`, "reviewer", q.Conversation.ID, encode(member)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DirectDispatch(ctx, "workspace", q.Conversation.ID, "review", api.DirectDispatch{SessionID: "reviewer", AgentAssetID: "review-asset", ReleaseVersion: "1.0", DisplayName: "审查员", Instruction: "审查代码", MessageID: "review-message", TurnID: "review-turn", RequestSHA256: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	// 在排队接受之后才交付，执行时必须读取最新 SQLite 结果，而非接受时历史快照。
	q.CreateConversation = false
	q.Message.Text = "根据审查结论修复"
	q.Turn.Text = q.Message.Text
	if _, _, err := s.Accept(ctx, q, "follow-up"); err != nil {
		t.Fatal(err)
	}
	member["status"] = "ready"
	member["revision"] = 2
	member["lastOutput"] = "REVIEW_EVIDENCE_连接资源泄漏"
	member["_invocationTurnId"] = "review-turn"
	if _, err := s.Collaboration(ctx, "workspace", q.Conversation.ID, "members.update", api.Collaboration{ID: "reviewer", Revision: 1, Value: encode(member), Event: encode(map[string]string{"id": "review-done", "conversationId": q.Conversation.ID, "actorUserId": "owner"})}); err != nil {
		t.Fatal(err)
	}
	runTurnForTest(server, native.RunRequest{WorkspaceID: "workspace", ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, Context: "current-platform-context", Prompt: q.Message.Text, ActionMode: "automatic", TimeoutSeconds: 10})
	if !strings.Contains(executor.request.Context, "REVIEW_EVIDENCE_连接资源泄漏") || !strings.Contains(executor.request.Context, "审查员") || !strings.Contains(executor.request.Context, "review-turn") || !strings.Contains(executor.request.Context, `"prompt":"审查代码"`) {
		t.Fatalf("后续主 Agent 的每轮 Context 缺少已交付成员结果、用户原提问或其身份: %s", executor.request.Context)
	}
	if executor.request.Prompt != q.Message.Text {
		t.Fatal("成员结果不得覆盖本轮用户指令")
	}
}

func TestMemberResultContextHonorsScopeBoundaryStatusAndBudget(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	boundary := now.Add(-time.Minute)
	member := &api.MessageAgent{Kind: "role_agent", DisplayName: "审查员", SessionID: "reviewer"}
	message := func(id, conv, status, text string, at time.Time) (api.Message, api.Turn) {
		return api.Message{ID: id, ConversationID: conv, TurnID: id, Role: "assistant", Action: "role_agent_result", Sender: member, Text: text, CreatedAt: at}, api.Turn{ID: id, Status: status}
	}
	detail := api.Detail{Conversation: api.Conversation{ID: "current", ContextStartAt: &boundary}}
	for _, row := range []struct {
		id, conv, status, text string
		at                     time.Time
	}{{"old", "current", "succeeded", "OLD_RESULT", boundary.Add(-time.Second)}, {"foreign", "another", "succeeded", "FOREIGN_RESULT", now}, {"working", "current", "running", "UNFINISHED", now}, {"failed", "current", "failed", "FAILED_EVIDENCE", now}, {"new", "current", "succeeded", "连接证据", now}} {
		m, t := message(row.id, row.conv, row.status, row.text, row.at)
		detail.Messages = append(detail.Messages, m)
		detail.Turns = append(detail.Turns, t)
	}
	got := memberResultContext(detail)
	for _, excluded := range []string{"OLD_RESULT", "FOREIGN_RESULT", "UNFINISHED"} {
		if strings.Contains(got, excluded) {
			t.Fatalf("泄露了排除范围: %s", excluded)
		}
	}
	for _, expected := range []string{"FAILED_EVIDENCE", `"status":"failed"`, "连接证据", "审查员"} {
		if !strings.Contains(got, expected) {
			t.Fatalf("缺少身份、状态或结果: %s", expected)
		}
	}
	detail.Messages[len(detail.Messages)-1].Text = strings.Repeat("报告\"\n", memberContextBudget)
	got = memberResultContext(detail)
	if !strings.Contains(got, "报告") || len(got) > memberContextBudget+1024 || !utf8.ValidString(got) || !strings.Contains(got, `"truncated":true`) || !strings.Contains(got, `"omitted":1`) {
		t.Fatalf("结果边界未保持: bytes=%d", len(got))
	}
	payload := got[strings.Index(got, "\n")+1:]
	if !json.Valid([]byte(payload)) {
		t.Fatal("截断破坏了 JSON")
	}
	if len(detail.Messages[len(detail.Messages)-1].Text) <= memberContextBudget {
		t.Fatal("投影修改了原始报告")
	}
}

func TestMemberResultContextFallsBackToTurnMessageIDWhenUserTurnIDEmpty(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	boundary := now.Add(-time.Minute)
	member := &api.MessageAgent{Kind: "role_agent", DisplayName: "审查员", SessionID: "reviewer"}
	detail := api.Detail{
		Conversation: api.Conversation{ID: "current", ContextStartAt: &boundary},
		Turns: []api.Turn{
			{ID: "legacy-turn", MessageID: "legacy-user-msg", Status: "succeeded"},
			{ID: "before-boundary-turn", MessageID: "old-user-msg", Status: "succeeded"},
		},
		Messages: []api.Message{
			{ID: "legacy-user-msg", ConversationID: "current", Role: "user", Text: "请帮我检查历史迁移数据的连接池泄漏", CreatedAt: now},
			{ID: "legacy-result", ConversationID: "current", TurnID: "legacy-turn", Role: "assistant", Action: "role_agent_result", Sender: member, Text: "已定位泄漏点", CreatedAt: now},
			{ID: "old-user-msg", ConversationID: "current", Role: "user", Text: "清理边界之前的旧提问", CreatedAt: boundary.Add(-time.Second)},
			{ID: "after-boundary-result", ConversationID: "current", TurnID: "before-boundary-turn", Role: "assistant", Action: "role_agent_result", Sender: member, Text: "新结果", CreatedAt: now},
		},
	}
	got := memberResultContext(detail)
	if !strings.Contains(got, `"prompt":"请帮我检查历史迁移数据的连接池泄漏"`) {
		t.Fatalf("message.TurnID 为空时未按 turn.MessageID 兜底回填用户原提问: %s", got)
	}
	if strings.Contains(got, "清理边界之前的旧提问") {
		t.Fatalf("turn.MessageID 兜底泄露了清理边界之前的用户消息: %s", got)
	}
}
