package conversation_test

import (
	"context"
	"encoding/json"
	conversation "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	conversationtest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/conversationtest"
	"testing"
	"time"
)

func planFrame(entries ...[2]string) json.RawMessage {
	type entry struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	}
	frame := map[string]any{"kind": "plan", "data": map[string]any{"entries": []entry{}}}
	list := make([]entry, 0, len(entries))
	for _, item := range entries {
		list = append(list, entry{Content: item[0], Status: item[1]})
	}
	frame["data"] = map[string]any{"entries": list}
	raw, _ := json.Marshal(frame)
	return raw
}

func toolFrame(toolID, title, status string) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"kind": "tool", "toolId": toolID, "title": title, "status": status})
	return raw
}

func progressCandidate() conversation.ProgressCandidate {
	started := time.Date(2026, 9, 13, 10, 0, 0, 0, time.UTC)
	return conversation.ProgressCandidate{
		Locator:        conversation.ThreadLocator{Provider: "lark", TenantID: "tenant-a", ExternalChatID: "chat-1", ExternalThreadID: "thread-1"},
		ConversationID: "conversation-user-a",
		TurnID:         "turn-1",
		TurnStatus:     "running",
		StartedAt:      started,
		PlanEvent:      planFrame([2]string{"读取需求", conversation.ChecklistCompleted}, [2]string{"写补丁", conversation.ChecklistInProgress}, [2]string{"跑测试", conversation.ChecklistPending}),
		ToolEvents:     []json.RawMessage{toolFrame("tool-9", "读取 README", "in_progress")},
		Sequence:       12,
	}
}

func TestProgressSnapshotRendersChecklistCurrentToolAndElapsed(t *testing.T) {
	candidate := progressCandidate()
	snapshot, ok := candidate.Snapshot(candidate.StartedAt.Add(80 * time.Second))
	if !ok {
		t.Fatal("a Turn with a plan must produce a card")
	}
	if len(snapshot.Card.Items) != 3 || snapshot.Card.Items[0].Status != conversation.ChecklistCompleted || snapshot.Card.Items[2].Text != "跑测试" {
		t.Fatalf("items=%#v", snapshot.Card.Items)
	}
	if snapshot.Card.CurrentTool != "读取 README" || snapshot.Card.ElapsedSeconds != 80 || snapshot.Card.AssistantName != "" {
		t.Fatalf("card=%#v", snapshot.Card)
	}
	if snapshot.Card.Terminal() || snapshot.Sequence != 12 {
		t.Fatalf("card=%#v sequence=%d", snapshot.Card, snapshot.Sequence)
	}
	// A terminal Turn freezes the elapsed time at completion and drops the
	// current tool, and its failure line is the sanitized one.
	completed := candidate.StartedAt.Add(120 * time.Second)
	candidate.TurnStatus, candidate.CompletedAt, candidate.FailureMessage = "failed", &completed, "runner unavailable"
	snapshot, ok = candidate.Snapshot(candidate.StartedAt.Add(10 * time.Minute))
	if !ok || snapshot.Card.ElapsedSeconds != 120 || snapshot.Card.CurrentTool != "" || !snapshot.Card.Terminal() {
		t.Fatalf("terminal card=%#v ok=%v", snapshot.Card, ok)
	}
	if snapshot.Card.FailureText != "任务执行失败：runner unavailable" {
		t.Fatalf("failure=%q", snapshot.Card.FailureText)
	}
	// A failure code never replaces the sanitized failure line.
	candidate.FailureCode = "agent_cowork_quota_exceeded"
	snapshot, ok = candidate.Snapshot(candidate.StartedAt.Add(10 * time.Minute))
	if !ok || snapshot.Card.FailureText != "任务执行失败：runner unavailable" {
		t.Fatalf("coded failure=%q ok=%v", snapshot.Card.FailureText, ok)
	}
}

// Every channel Turn gets an immediate card, even before the runtime emits a
// plan or tool frame, and the same card receives its terminal patch.
func TestProgressSnapshotCreatesInitialCardWithoutRuntimeActivity(t *testing.T) {
	candidate := progressCandidate()
	candidate.PlanEvent, candidate.ToolEvents = nil, nil
	if snapshot, ok := candidate.Snapshot(candidate.StartedAt.Add(time.Second)); !ok || snapshot.Card.TurnStatus != candidate.TurnStatus {
		t.Fatalf("initial snapshot=%#v ok=%v", snapshot, ok)
	}
	candidate.CardMessageID = "om-1"
	candidate.TurnStatus = "succeeded"
	if _, ok := candidate.Snapshot(candidate.StartedAt.Add(time.Second)); !ok {
		t.Fatal("an existing card must receive its terminal patch")
	}
}

// The deferred-MCP startup teardown Codex 0.147 reports as a failed tool call
// is not a member-visible failure: it must not become the card's current tool
// and it must not appear in a failure reply either (design §12.y).
func TestMCPStartupNoiseNeverReachesCardOrReply(t *testing.T) {
	candidate := progressCandidate()
	candidate.ToolEvents = []json.RawMessage{
		toolFrame("mcp_startup.deepwiki", "mcp__deepwiki__startup", "failed"),
		toolFrame("tool-3", "执行 go test", "in_progress"),
	}
	snapshot, ok := candidate.Snapshot(candidate.StartedAt.Add(time.Second))
	if !ok || snapshot.Card.CurrentTool != "执行 go test" {
		t.Fatalf("current tool=%q ok=%v", snapshot.Card.CurrentTool, ok)
	}
	for _, test := range []struct {
		toolID, title string
		want          bool
	}{
		{toolID: "mcp_startup.deepwiki", title: "mcp__deepwiki__startup", want: true},
		{toolID: "", title: "mcp__deepwiki__startup", want: true},
		{toolID: "mcp_startup.a-b_c", title: "", want: true},
		{toolID: "tool-1", title: "mcp__deepwiki__read_wiki_structure"},
		{toolID: "startup", title: "startup"},
	} {
		if got := conversation.IsMCPStartupNoise(test.toolID, test.title); got != test.want {
			t.Fatalf("IsMCPStartupNoise(%q,%q)=%v want %v", test.toolID, test.title, got, test.want)
		}
	}
	if got := conversation.FailureReplyText("failed", "MCP server `deepwiki` startup was cancelled."); got != "任务执行失败。" {
		t.Fatalf("failure reply = %q, want the generic line", got)
	}
	if got := conversation.FailureReplyText("failed", "编译失败：missing import"); got != "任务执行失败：编译失败：missing import" {
		t.Fatalf("real failure was sanitized away: %q", got)
	}
	if got := conversation.SanitizeFailureMessage("服务 startup was cancelled 之后重启"); got == "" {
		t.Fatalf("only MCP startup noise may be dropped: %q", got)
	}
}

// One Turn keeps one card: an unchanged state queues nothing, a change inside
// the throttle window queues nothing, and the terminal patch ignores the
// window and closes the card for good.
func TestProgressRelayUpsertsOneCardWithDedupeAndThrottle(t *testing.T) {
	repository := conversationtest.NewMemoryRepository()
	relay, err := conversation.NewProgressRelay(staticProgressSource{}, repository)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 13, 10, 0, 0, 0, time.UTC)
	conversation.SetRelayNow(relay, func() time.Time { return now })
	candidate := progressCandidate()
	first, queued, err := relay.Relay(t.Context(), candidate)
	if err != nil || !queued || first.Kind != conversation.OutboxKindProgress {
		t.Fatalf("first=%#v queued=%v err=%v", first, queued, err)
	}
	if _, queued, err = relay.Relay(t.Context(), candidate); err != nil || queued {
		t.Fatalf("an unchanged card must not be queued again: queued=%v err=%v", queued, err)
	}
	// A real change, but only one second later: throttled.
	now = now.Add(time.Second)
	changed := candidate
	changed.ToolEvents = []json.RawMessage{toolFrame("tool-10", "跑测试", "in_progress")}
	if _, queued, err = relay.Relay(t.Context(), changed); err != nil || queued {
		t.Fatalf("a change inside the throttle window must wait: queued=%v err=%v", queued, err)
	}
	now = now.Add(conversation.ProgressThrottle)
	second, queued, err := relay.Relay(t.Context(), changed)
	if err != nil || !queued || second.ID != first.ID {
		t.Fatalf("second=%#v queued=%v err=%v", second, queued, err)
	}
	var payload conversation.OutboxPayload
	if err = json.Unmarshal(second.Payload, &payload); err != nil || payload.Card == nil || payload.Card.CurrentTool != "跑测试" {
		t.Fatalf("payload=%#v err=%v", payload, err)
	}
	// The terminal patch ignores the throttle window and is the last one.
	completed := candidate.StartedAt.Add(time.Minute)
	terminal := changed
	terminal.TurnStatus, terminal.CompletedAt = "succeeded", &completed
	final, queued, err := relay.Relay(t.Context(), terminal)
	if err != nil || !queued || final.ID != first.ID {
		t.Fatalf("final=%#v queued=%v err=%v", final, queued, err)
	}
	terminal.Sequence = 99
	if _, queued, err = relay.Relay(t.Context(), terminal); err != nil || queued {
		t.Fatalf("a closed card must never be queued again: queued=%v err=%v", queued, err)
	}
	claimed, err := repository.ClaimOutbox(t.Context(), "worker", now.Add(time.Minute), time.Minute, 10)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("one Turn must keep exactly one outbox row: %#v %v", claimed, err)
	}
}

type staticProgressSource struct {
	candidates []conversation.ProgressCandidate
}

func (source staticProgressSource) ListProgressCandidates(_ context.Context, _ int) ([]conversation.ProgressCandidate, error) {
	return source.candidates, nil
}

func TestProgressCardDigestIgnoresElapsedTime(t *testing.T) {
	card := conversation.ProgressCard{TurnStatus: "running", Items: []conversation.ChecklistItem{{Text: "a", Status: conversation.ChecklistPending}}, CurrentTool: "x", ElapsedSeconds: 1}
	later := card
	later.ElapsedSeconds = 600
	if card.Digest() != later.Digest() {
		t.Fatal("a ticking clock must not patch the card")
	}
	later.Items = []conversation.ChecklistItem{{Text: "a", Status: conversation.ChecklistCompleted}}
	if card.Digest() == later.Digest() {
		t.Fatal("a checklist change must patch the card")
	}
}

func TestProgressCandidateAlwaysCreatesInitialAndFinalCard(t *testing.T) {
	now := time.Now().UTC()
	base := conversation.ProgressCandidate{Locator: conversation.ThreadLocator{Provider: "lark", TenantID: "tenant", ExternalChatID: "chat", ExternalThreadID: "thread"}, ConversationID: "conversation", TurnID: "turn", TurnStatus: "queued", StartedAt: now,
		ActionContext: &conversation.CardActionContext{TurnID: "turn", ConversationID: "conversation", ExternalThreadID: "thread"}}
	initial, ok := base.Snapshot(now)
	if !ok || initial.Card.TurnStatus != "queued" || initial.Card.ActionContext == nil {
		t.Fatalf("initial snapshot=%#v ok=%v", initial, ok)
	}
	completed := now.Add(time.Second)
	base.TurnStatus, base.CompletedAt, base.Answer = "succeeded", &completed, "完成"
	final, ok := base.Snapshot(completed)
	if !ok || !final.Card.Terminal() || final.Card.Answer != "完成" {
		t.Fatalf("final snapshot=%#v ok=%v", final, ok)
	}
	changed := final.Card
	changed.Permission = &conversation.CardPermission{ID: "permission", Title: "允许？"}
	if final.Card.Digest() == changed.Digest() {
		t.Fatal("interactive state must participate in the card digest")
	}
}
