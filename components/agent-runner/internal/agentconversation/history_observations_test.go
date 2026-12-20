package agentconversation

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestHistoryObservationsKeepUsageProofWithoutBodyOrFrozenPrompt(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := fixture("usage-observation")
	q.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "selected_skill", ID: "skill", Name: "Review", Version: "v1", Enabled: true, Content: "private-frozen-prompt", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("private-skill-file")}}}}}
	q.Turn.MCPSelection = json.RawMessage(`{"artifacts":[{"kind":"mcp","id":"atlas","version":"v1"}]}`)
	if _, _, err := s.Accept(t.Context(), q, "usage"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID); err != nil {
		t.Fatal(err)
	}
	identity := &native.MCPToolIdentity{ID: "atlas", Name: "Atlas", ReleaseVersion: "v1", Server: "atlas"}
	tool := native.Event{Kind: "tool", ToolID: "call", Status: "in_progress", MCP: identity, Text: "private-tool-text", Data: json.RawMessage(`{"output":"private-tool-output"}`)}
	read := native.RuntimeUsageEvent{SchemaVersion: 1, EventID: "read", Kind: native.RuntimeUsageSkillRead, ID: "skill", Name: "Review", Version: "v1"}
	events := []api.Event{
		{Type: "agent.acp", Data: encode(native.Event{Kind: "message", Text: strings.Repeat("private-stream-body", 1000)})},
		{Type: "agent.acp", Data: encode(tool)}, {Type: "agent.acp", Data: encode(tool)},
		{Type: native.RuntimeUsageEventType, Data: encode(read)}, {Type: native.RuntimeUsageEventType, Data: encode(read)},
		{Type: "agent.acp", Data: encode(native.Event{Kind: "failed", Status: "cancelled", ErrorCode: "cancelled", Text: "private-cancel-text"})},
		{Type: "agent.acp", Data: encode(native.Event{Kind: "usage", ContextUsage: &native.ContextUsage{UsedTokens: 123, CapacityTokens: 1000}})},
	}
	appendHistoryObservationEvents(t, s, q, events)
	page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{})
	if err != nil {
		t.Fatal(err)
	}
	observations := page.HistoryObservations
	if observations == nil || observations.Version != 1 || observations.ContextUsage.UsedTokens != 123 || len(observations.Events) != 5 || len(observations.Turns) != 1 {
		t.Fatalf("missing proof: %+v", observations)
	}
	for _, marker := range []string{"private-frozen-prompt", "private-skill-file", "private-stream-body", "private-tool-text", "private-tool-output", "private-cancel-text"} {
		if strings.Contains(string(encode(observations)), marker) {
			t.Fatalf("observation leaked %s", marker)
		}
	}
	proof := observations.Turns[0]
	if proof.ID != q.Turn.ID || proof.Status != "running" || proof.Instructions == nil || proof.Instructions.Sources[0].ID != "skill" || !proof.Instructions.Sources[0].Enabled || len(proof.MCPSelection) == 0 {
		t.Fatalf("authorization proof missing: %+v", proof)
	}
	if observations.Events[0].Cursor >= observations.Events[4].Cursor || len(page.Events) != 0 {
		t.Fatal("metadata changed event ordering or contaminated history cursor")
	}
}

func appendHistoryObservationEvents(t *testing.T, s *Store, q api.Accept, events []api.Event) {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	turn, err := s.turn(t.Context(), tx, q.Conversation.WorkspaceID, q.Conversation.ID, q.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, event := range events {
		event.TurnID, event.Sequence = turn.ID, turn.NextEventSequence+uint64(i)
		if event.OccurredAt.IsZero() {
			event.OccurredAt = time.Now().UTC()
		}
		if _, err = appendEvent(t.Context(), tx, q.Conversation.ID, event); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryContextUsageHonorsContextResetWithoutInventingEmptyUsage(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	q := startContentTurn(t, s, "context-reset-history")
	before, after := time.Now().Add(-2*time.Minute).UTC(), time.Now().UTC()
	appendHistoryObservationEvents(t, s, q, []api.Event{{Type: "turn.succeeded", OccurredAt: before, Data: encode(map[string]any{"contextUsage": &native.ContextUsage{UsedTokens: 10, CapacityTokens: 100}})}})
	if _, err := s.db.Exec(`UPDATE conversations SET document=json_set(document,'$.contextStartAt',?) WHERE id=?`, after.Format(time.RFC3339Nano), q.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	page, err := s.DetailPage(t.Context(), q.Conversation.WorkspaceID, q.Conversation.ID, api.HistoryQuery{})
	if err != nil || page.HistoryObservations.ContextUsage != nil {
		t.Fatalf("pre-reset usage retained: %+v %v", page.HistoryObservations, err)
	}
}
