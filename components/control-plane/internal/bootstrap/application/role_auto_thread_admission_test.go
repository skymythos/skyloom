package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestThreadWorkAdmissionWithoutWorkAndInvalidBinding(t *testing.T) {
	t.Parallel()
	a, chat, _, _, _ := newThreadMainFixture(t)
	q := workspaceagent.AcceptRequest{Conversation: chat.child.Conversation, Turn: chat.child.Turns[0]}
	q.Job.IdempotencyKey = "ordinary-child"
	_, ticket, err := a.AdmitThreadWork(t.Context(), q, "ordinary-human-source", q.Job.IdempotencyKey)
	if err != nil || ticket.ID != "" {
		t.Fatal("ordinary Thread was attached to an unrelated Work", ticket, err)
	}
	q.Conversation.ThreadID = "foreign-thread"
	if _, _, err = a.AdmitThreadWork(t.Context(), q, "turn", q.Job.IdempotencyKey); !errors.Is(err, collaborationrun.ErrForbidden) {
		t.Fatal(err)
	}
}

func TestThreadWorkAcceptanceMismatchPreservesUnknownSlot(t *testing.T) {
	t.Parallel()
	a, chat, _, root, _ := newThreadMainFixture(t)
	q := workspaceagent.AcceptRequest{Conversation: chat.child.Conversation, Turn: chat.child.Turns[0]}
	q.Job.IdempotencyKey = "mismatched-response"
	_, ticket, err := a.AdmitThreadWork(t.Context(), q, root.SourceTurnID, q.Job.IdempotencyKey)
	if err != nil || ticket.ID == "" {
		t.Fatal(ticket, err)
	}
	accepted := workspaceagent.Acceptance{Conversation: q.Conversation, Turn: q.Turn}
	accepted.Turn.ThreadSourceTurnID = "foreign-source"
	if err = a.RecordThreadWorkAcceptance(t.Context(), ticket, accepted, nil); !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) {
		t.Fatal(err)
	}
	value, err := a.repo.ThreadExecution(t.Context(), ticket.ID)
	if err != nil || value.State != collaborationrun.ThreadUnknown {
		t.Fatal(value, err)
	}
	current, err := a.repo.GetRoot(t.Context(), root.ID)
	if err != nil || current.ActiveCount != 1 {
		t.Fatal(current, err)
	}
	if err = a.RecordThreadWorkAcceptance(t.Context(), workspaceagent.ThreadWorkReceipt{ID: "missing"}, accepted, nil); !errors.Is(err, collaborationrun.ErrNotFound) {
		t.Fatal(err)
	}
}

type threadStoppedProofFixture struct {
	*autoReceiptFixture
	proof api.TurnStopped
	err   error
}

func (f threadStoppedProofFixture) WaitThreadTurnStopped(context.Context, string, string, string, string) (api.TurnStopped, error) {
	return f.proof, f.err
}

func TestThreadWorkExitProofRejectsWrongIdentityGenerationAndLiveStatus(t *testing.T) {
	t.Parallel()
	value := collaborationrun.ThreadExecution{OwnerUserID: "owner", WorkspaceID: "ws", ConversationID: "child", TurnID: "turn", Target: collaborationrun.ExecutionTarget{Generation: 7}}
	good := api.TurnStopped{Stopped: true, WorkspaceID: "ws", ConversationID: "child", TurnID: "turn", RuntimeGeneration: 7, Status: "succeeded"}
	for _, scenario := range []string{"valid", "missing-waiter", "dependency", "workspace", "conversation", "turn", "generation", "negative-generation", "status", "still-alive", "nonterminal"} {
		t.Run(scenario, func(t *testing.T) {
			proof, execution, status := good, value, "succeeded"
			fixture := threadStoppedProofFixture{autoReceiptFixture: &autoReceiptFixture{}}
			want := collaborationrun.ErrExecutionUnverifiable
			switch scenario {
			case "valid":
				want = nil
			case "dependency":
				fixture.err, want = collaborationrun.ErrAuthorityDependency, collaborationrun.ErrAuthorityDependency
			case "workspace":
				proof.WorkspaceID = "foreign"
			case "conversation":
				proof.ConversationID = "foreign"
			case "turn":
				proof.TurnID = "foreign"
			case "generation":
				proof.RuntimeGeneration++
			case "negative-generation":
				execution.Target.Generation = -1
			case "status":
				proof.Status = "failed"
			case "still-alive":
				proof.Stopped = false
			case "nonterminal":
				status = "running"
			}
			fixture.proof = proof
			a := &roleAutoRuntime{ack: fixture}
			if scenario == "missing-waiter" {
				a.ack, want = &autoReceiptFixture{}, collaborationrun.ErrAuthorityDependency
			}
			if err := a.waitThreadExecution(t.Context(), execution, value.ConversationID, value.TurnID, status); !errors.Is(err, want) {
				t.Fatalf("proof=%+v err=%v want=%v", proof, err, want)
			}
		})
	}
}

func TestThreadWorkRawUsageRetainsFactsAndRejectsMalformedEvents(t *testing.T) {
	t.Parallel()
	cost := 0.03
	data, err := json.Marshal(native.Event{Kind: "usage", Sequence: 2, InputTokens: 10, OutputTokens: 7, ReasoningTokens: 3, ReasoningIncludedInOutput: true, ReportedCostUSD: &cost})
	if err != nil {
		t.Fatal(err)
	}
	events := []workspaceagent.Event{
		{TurnID: "other", Type: workspaceagent.EventAgentACP, Data: json.RawMessage(`{`)},
		{TurnID: "turn", Type: workspaceagent.EventAgentACP, Data: json.RawMessage(`{"kind":"text"}`)},
		{TurnID: "turn", Type: workspaceagent.EventAgentACP, Data: data},
	}
	raw, err := threadExecutionUsage(events, "turn")
	var facts []threadUsageFact
	if err != nil || json.Unmarshal(raw, &facts) != nil || len(facts) != 1 || !facts[0].ReasoningIncludedInOutput || facts[0].ReportedCostUSD == nil || *facts[0].ReportedCostUSD != cost {
		t.Fatal(string(raw), err)
	}
	events = append(events, workspaceagent.Event{TurnID: "turn", Type: workspaceagent.EventAgentACP, Data: json.RawMessage(`{`)})
	if _, err = threadExecutionUsage(events, "turn"); err == nil {
		t.Fatal("malformed usage was silently settled")
	}
}
