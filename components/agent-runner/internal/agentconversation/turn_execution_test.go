package agentconversation

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestTurnExecutionProjectsBindingStoppedAtAndExcludesNativePassUsage(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store, err := Open(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	stoppedAt := time.Date(2026, 12, 26, 15, 5, 29, 340000000, time.UTC)
	conv := api.Conversation{
		ID:                   "thread-conv",
		UserID:               "owner",
		WorkspaceID:          "ws",
		Type:                 "agent_session",
		ThreadID:             "thread-conv",
		ParentConversationID: "parent-conv",
		RuntimeID:            "codex",
		ActionMode:           "automatic",
	}
	turn := api.Turn{
		ID:                   "turn-1",
		ConversationID:       "thread-conv",
		WorkspaceID:          "ws",
		UserID:               "owner",
		MessageID:            "msg-1",
		ThreadSourceTurnID:   "src-turn-1",
		WorkItemID:           "work-1",
		ExecutionGeneration:  2,
		RequirementsRevision: 3,
		Status:               "succeeded",
		Revision:             5,
		StoppedAt:            &stoppedAt,
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, conv.ID, conv.WorkspaceID, encode(conv)); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO turns(id,conversation,ordinal,status,document) VALUES(?,?,?,?,?)`, turn.ID, turn.ConversationID, 1, turn.Status, encode(turn)); err != nil {
		t.Fatal(err)
	}
	cost := 0.12
	insertEvent := func(cursor uint64, eventType string, data any) {
		raw, mErr := json.Marshal(data)
		if mErr != nil {
			t.Fatal(mErr)
		}
		ev := api.Event{Cursor: cursor, TurnID: turn.ID, Sequence: cursor, Type: eventType, Data: raw, OccurredAt: stoppedAt}
		if _, eErr := store.db.ExecContext(ctx, `INSERT INTO events(cursor,conversation,turn,sequence,document) VALUES(?,?,?,?,?)`, cursor, conv.ID, turn.ID, cursor, encode(ev)); eErr != nil {
			t.Fatal(eErr)
		}
	}
	insertEvent(1, "agent.acp", native.Event{Sequence: 1, Kind: "usage", UsageScope: "turn", InputTokens: 100, OutputTokens: 20})
	insertEvent(2, "agent.acp", native.Event{Sequence: 2, Kind: "native_pass", UsageScope: "native_prompt_unverified", InputTokens: 999, OutputTokens: 888, Data: json.RawMessage(`{"pass":1,"usage":{"inputTokens":999}}`)})
	insertEvent(3, "agent.acp", native.Event{Sequence: 3, Kind: "completed", UsageScope: "turn_total", InputTokens: 150, OutputTokens: 45, ReasoningTokens: 10, CacheReadTokens: 5, CacheWriteTokens: 2, ReportedCostUSD: &cost, ReasoningIncludedInOutput: true})
	insertEvent(4, "turn.stopped", api.TurnStopped{Stopped: true, WorkspaceID: "ws", ConversationID: conv.ID, TurnID: turn.ID, RuntimeGeneration: 7, Status: "succeeded"})

	server := &Server{store: store, generation: 7}
	got, err := server.turnExecution(ctx, api.Request{
		Operation:      api.OperationTurnExecutionGet,
		WorkspaceID:    "ws",
		ConversationID: "thread-conv",
		TurnID:         "turn-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID != "owner" || got.WorkspaceID != "ws" || got.ConversationID != "thread-conv" ||
		got.ThreadID != "thread-conv" || got.ParentConversationID != "parent-conv" ||
		got.ThreadSourceTurnID != "src-turn-1" || got.TurnID != "turn-1" ||
		got.WorkItemID != "work-1" || got.ExecutionGeneration != 2 || got.RequirementsRevision != 3 ||
		got.RuntimeGeneration != 7 || got.Status != "succeeded" || got.Revision != 5 {
		t.Fatalf("unexpected TurnExecution binding: %+v", got)
	}
	if got.StoppedAt == nil || !got.StoppedAt.Equal(stoppedAt) {
		t.Fatalf("StoppedAt = %v, want %v", got.StoppedAt, stoppedAt)
	}
	if len(got.Usage) != 2 || got.Usage[0].Kind != "usage" || got.Usage[0].Sequence != 1 || got.Usage[0].InputTokens != 100 ||
		got.Usage[1].Kind != "completed" || got.Usage[1].Sequence != 3 || got.Usage[1].InputTokens != 150 ||
		got.Usage[1].ReportedCostUSD == nil || *got.Usage[1].ReportedCostUSD != cost || !got.Usage[1].ReasoningIncludedInOutput {
		t.Fatalf("unexpected TurnExecution usage: %+v", got.Usage)
	}

	for _, tc := range []struct {
		name string
		req  api.Request
		want error
	}{
		{name: "wrong-workspace", req: api.Request{WorkspaceID: "other-ws", ConversationID: "thread-conv", TurnID: "turn-1"}, want: ErrNotFound},
		{name: "wrong-conversation", req: api.Request{WorkspaceID: "ws", ConversationID: "other-conv", TurnID: "turn-1"}, want: ErrNotFound},
		{name: "missing-turn", req: api.Request{WorkspaceID: "ws", ConversationID: "thread-conv", TurnID: "missing-turn"}, want: ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, e := server.turnExecution(ctx, tc.req); !errors.Is(e, tc.want) {
				t.Fatalf("error = %v, want %v", e, tc.want)
			}
		})
	}
	foreign := conv
	foreign.ID, foreign.UserID = "foreign-conv", "other-owner"
	if _, err = store.db.ExecContext(ctx, `INSERT INTO conversations(id,workspace,document) VALUES(?,?,?)`, foreign.ID, foreign.WorkspaceID, encode(foreign)); err != nil {
		t.Fatal(err)
	}
	foreignTurn := turn
	foreignTurn.ID, foreignTurn.ConversationID, foreignTurn.UserID = "foreign-turn", foreign.ID, "other-owner"
	if _, err = store.db.ExecContext(ctx, `INSERT INTO turns(id,conversation,ordinal,status,document) VALUES(?,?,?,?,?)`, foreignTurn.ID, foreignTurn.ConversationID, 1, foreignTurn.Status, encode(foreignTurn)); err != nil {
		t.Fatal(err)
	}
	if _, err = server.turnExecution(ctx, api.Request{WorkspaceID: "ws", ConversationID: foreign.ID, TurnID: foreignTurn.ID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign owner error = %v, want ErrForbidden", err)
	}
}
