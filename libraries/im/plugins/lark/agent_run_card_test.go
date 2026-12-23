package lark

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
)

func agentRunReply(view imgateway.AgentRunView) imgateway.Reply {
	return imgateway.Reply{ID: "agent-run:1", View: &imgateway.ConversationView{AgentRun: &view}}
}

func renderAgentRunJSON(t *testing.T, view imgateway.AgentRunView) map[string]any {
	t.Helper()
	raw, err := renderPlatformReply(agentRunReply(view))
	if err != nil {
		t.Fatalf("renderPlatformReply() = %v", err)
	}
	var card map[string]any
	if err := json.Unmarshal([]byte(raw), &card); err != nil {
		t.Fatal(err)
	}
	return card
}

func cardText(t *testing.T, card map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(card)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestRenderAgentRunCardShowsProgressAndRefresh(t *testing.T) {
	card := renderAgentRunJSON(t, imgateway.AgentRunView{
		Version: 12, RunID: "run-1", Flow: "日报", Revision: 3, Status: "running", StatusText: "执行中", CreatedAt: "2026-10-08 17:30（UTC+08:00）", Trial: true,
		Nodes:   []imgateway.AgentRunNodeView{{ID: "collect", StatusText: "已成功", Duration: "12s"}, {ID: "write", StatusText: "执行中"}},
		Outputs: []imgateway.AgentRunOutputView{{NodeID: "collect", Text: `{"count": 2}`}},
		Failure: "", Notice: "已批准节点 review",
	})
	header := card["header"].(map[string]any)
	if header["template"] != "wathet" || header["title"].(map[string]any)["content"] != "Automations运行" || !strings.Contains(header["subtitle"].(map[string]any)["content"].(string), "执行中 · 日报（修订 3）") {
		t.Fatalf("header = %#v", header)
	}
	text := cardText(t, card)
	for _, want := range []string{"collect：已成功（12s）", "write：执行中", "试运行", `\"count\": 2`, "提示：已批准节点 review", `"action":"agent_run_refresh"`, `"value":"run-1"`, `"viewVersion":12`} {
		if !strings.Contains(text, want) {
			t.Fatalf("card misses %q: %s", want, text)
		}
	}
}

func TestRenderAgentRunCardWaitingApproval(t *testing.T) {
	card := renderAgentRunJSON(t, imgateway.AgentRunView{
		Version: 3, RunID: "run-1", Status: "waiting", StatusText: "等待审批",
		Waits: []imgateway.AgentRunWaitView{{ID: "run-1:review", NodeID: "review", CanDecide: true}, {ID: "run-1:legal", NodeID: "legal"}},
	})
	if card["header"].(map[string]any)["template"] != "orange" {
		t.Fatalf("header = %#v", card["header"])
	}
	text := cardText(t, card)
	for _, want := range []string{"节点 review 等待审批", `"action":"agent_run_approve"`, `"action":"agent_run_reject"`, `"value":"run-1:review"`, "拒绝并取消运行？", "节点 legal 等待审批", "你不是该节点的审批人"} {
		if !strings.Contains(text, want) {
			t.Fatalf("card misses %q: %s", want, text)
		}
	}
	if strings.Contains(text, `"value":"run-1:legal"`) {
		t.Fatalf("undecidable wait has buttons: %s", text)
	}
}

func TestRenderAgentRunCardTerminalStatesAndLimits(t *testing.T) {
	for status, template := range map[string]string{"succeeded": "green", "failed": "red", "canceled": "grey", "queued": "wathet"} {
		card := renderAgentRunJSON(t, imgateway.AgentRunView{Version: 1, RunID: "run-1", Status: status, Failure: "超时"})
		if card["header"].(map[string]any)["template"] != template {
			t.Fatalf("%s template = %#v", status, card["header"])
		}
	}
	huge := strings.Repeat("长", 12000)
	raw, err := renderPlatformReply(agentRunReply(imgateway.AgentRunView{Version: 1, RunID: "run-1", Status: "succeeded", Outputs: []imgateway.AgentRunOutputView{{NodeID: "a", Text: huge}, {NodeID: "b", Text: huge}}}))
	if err != nil || len(raw) > platformCardLimitBytes || !strings.Contains(raw, "agent_run_refresh") {
		t.Fatalf("limited card = %d bytes, %v", len(raw), err)
	}
	if _, err := renderPlatformReply(agentRunReply(imgateway.AgentRunView{RunID: "run-1"})); !errors.Is(err, imgateway.ErrInvalid) {
		t.Fatalf("card without version = %v", err)
	}
}

func TestDecodeAgentRunCardActions(t *testing.T) {
	payload := func(action string, control map[string]any) channeltypes.CardActionPayload {
		return channeltypes.CardActionPayload{Value: map[string]any{"action": action, "replyId": "agent-run:1", "control": control}}
	}
	approve, ok := decodeCardAction(payload("agent_run_approve", map[string]any{"value": "run-1:review", "viewVersion": float64(7)}))
	if !ok || approve.Control == nil || !reflect.DeepEqual(*approve.Control, imgateway.ControlAction{Value: "run-1:review", ViewVersion: 7}) {
		t.Fatalf("approve = %#v, %v", approve, ok)
	}
	for name, invalid := range map[string]channeltypes.CardActionPayload{
		"draft key":       payload("agent_run_refresh", map[string]any{"value": "run-1", "viewVersion": float64(7), "draftId": "d"}),
		"field key":       payload("agent_run_refresh", map[string]any{"value": "run-1", "viewVersion": float64(7), "field": "x"}),
		"missing version": payload("agent_run_refresh", map[string]any{"value": "run-1"}),
	} {
		if _, ok := decodeCardAction(invalid); ok {
			t.Fatalf("%s accepted", name)
		}
	}
	withForm := payload("agent_run_approve", map[string]any{"value": "run-1:review", "viewVersion": float64(7)})
	withForm.FormValue = map[string]any{"x": "y"}
	if _, ok := decodeCardAction(withForm); ok {
		t.Fatal("form value accepted on run card button")
	}
}

func TestConversationCardCountAllowsOneCardPerReply(t *testing.T) {
	if conversationCardCount(nil) != 0 {
		t.Fatal("nil view counted")
	}
	run := &imgateway.AgentRunView{RunID: "run-1"}
	if got := conversationCardCount(&imgateway.ConversationView{AgentRun: run, Control: &imgateway.SessionControlView{}}); got != 2 {
		t.Fatalf("count = %d", got)
	}
	if !mutableConversationCard(agentRunReply(*run)) {
		t.Fatal("run card must be mutable")
	}
	if !stateCardControlKey("agent_run_refresh", "viewVersion") || stateCardControlKey("agent_run_refresh", "draftId") || !stateCardControlKey("task_draft_run", "draftId") || stateCardControlKey("control_refresh", "viewVersion") {
		t.Fatal("state card control keys")
	}
}
