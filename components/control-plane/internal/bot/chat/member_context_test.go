package workspaceagent_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

func TestMemberResultContextProjectsSideTurnsAndRespectsBoundary(t *testing.T) {
	t.Parallel()
	base := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	boundary := base.Add(2 * time.Minute)
	member := &workspaceagent.MessageAgent{
		Kind:         "role_agent",
		AgentAssetID: "asset-designer",
		SessionID:    "sess-1",
		DisplayName:  "前端专家",
	}
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{
			ID:             "conv-1",
			ContextStartAt: &boundary,
		},
		Turns: []workspaceagent.Turn{
			{ID: "turn-old", Status: workspaceagent.TurnSucceeded},
			{ID: "turn-done", Status: workspaceagent.TurnSucceeded},
			{ID: "turn-running", Status: workspaceagent.TurnRunning},
			{ID: "turn-failed", Status: workspaceagent.TurnFailed},
		},
		Messages: []workspaceagent.Message{
			{ID: "m-old-u", ConversationID: "conv-1", TurnID: "turn-old", Role: "user", Action: "role_agent_dispatch", Text: "旧问题", CreatedAt: base},
			{ID: "m-old-a", ConversationID: "conv-1", TurnID: "turn-old", Role: "assistant", Action: "role_agent_result", Sender: member, Text: "旧回答", CreatedAt: base.Add(time.Minute)},
			{ID: "m-done-u", ConversationID: "conv-1", TurnID: "turn-done", Role: "user", Action: "role_agent_dispatch", Text: "@前端专家 排查首页白屏原因", CreatedAt: boundary},
			{ID: "m-done-a", ConversationID: "conv-1", TurnID: "turn-done", Role: "assistant", Action: "role_agent_result", Sender: member, Text: "原因是路由懒加载 chunk 404", CreatedAt: boundary.Add(10 * time.Second)},
			{ID: "m-run-u", ConversationID: "conv-1", TurnID: "turn-running", Role: "user", Action: "role_agent_dispatch", Text: "@前端专家 继续检查", CreatedAt: boundary.Add(20 * time.Second)},
			{ID: "m-run-a", ConversationID: "conv-1", TurnID: "turn-running", Role: "assistant", Action: "role_agent_result", Sender: member, Text: "未完成输出", CreatedAt: boundary.Add(25 * time.Second)},
			{ID: "m-fail-u", ConversationID: "conv-1", TurnID: "turn-failed", Role: "user", Action: "role_agent_dispatch", Text: "@前端专家 重试构建", CreatedAt: boundary.Add(30 * time.Second)},
			{ID: "m-fail-a", ConversationID: "conv-1", TurnID: "turn-failed", Role: "assistant", Action: "role_agent_result", Sender: member, Text: "构建失败：缺少依赖", CreatedAt: boundary.Add(35 * time.Second)},
		},
	}

	got := workspaceagent.MemberResultContext(detail)
	if !strings.Contains(got, "当前会话的成员交付记录") {
		t.Fatalf("unexpected header: %q", got)
	}
	idx := strings.Index(got, "\n")
	if idx < 0 {
		t.Fatalf("missing JSON payload: %q", got)
	}
	var payload struct {
		Results []struct {
			MessageID string                       `json:"messageId"`
			TurnID    string                       `json:"turnId"`
			Member    *workspaceagent.MessageAgent `json:"member"`
			Status    string                       `json:"status"`
			Prompt    string                       `json:"prompt"`
			Text      string                       `json:"text"`
		} `json:"results"`
		Omitted int `json:"omitted"`
	}
	if err := json.Unmarshal([]byte(got[idx+1:]), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if len(payload.Results) != 2 || payload.Omitted != 0 {
		t.Fatalf("results=%+v omitted=%d", payload.Results, payload.Omitted)
	}
	if payload.Results[0].TurnID != "turn-done" || payload.Results[0].Prompt != "@前端专家 排查首页白屏原因" || payload.Results[0].Text != "原因是路由懒加载 chunk 404" || payload.Results[0].Status != "succeeded" {
		t.Fatalf("first result = %+v", payload.Results[0])
	}
	if payload.Results[1].TurnID != "turn-failed" || payload.Results[1].Status != "failed" || payload.Results[1].Text != "构建失败：缺少依赖" {
		t.Fatalf("second result = %+v", payload.Results[1])
	}
}
