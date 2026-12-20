package workspaceagent_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestResourceReceiptHistoryOnlyBuiltinVerifiedOwnedObservations(t *testing.T) {
	current := workspaceagent.Conversation{ID: "conv", UserID: "user", WorkspaceID: "ws"}
	payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "skill", Scope: "workspace", DraftID: "ok"})
	now := time.Now()
	verified := workspaceagent.ActionProposal{ID: "ok", Kind: workspaceagent.ActionResourceCreate, Status: workspaceagent.ProposalApplied, UserID: "user", WorkspaceID: "ws", ConversationID: "conv", Payload: payload, AppliedAt: &now, UpdatedAt: now, Result: &workspaceagent.ActionResult{ResourceKind: "skill", ResourceID: "asset", Link: workspaceagent.ResourceReceiptLink("ws", "skill", "asset")}}
	foreign := verified
	foreign.UserID = "other"
	foreign.Result = &workspaceagent.ActionResult{ResourceKind: "skill", ResourceID: "foreign", Link: workspaceagent.ResourceReceiptLink("ws", "skill", "foreign")}
	forged := verified
	forged.Result = &workspaceagent.ActionResult{ResourceKind: "skill", ResourceID: "bad", Link: "https://evil"}
	pending := verified
	pending.Status = workspaceagent.ProposalPending
	detail := workspaceagent.ConversationDetail{Conversation: current, Proposals: []workspaceagent.ActionProposal{verified, foreign, forged, pending}}
	text := workspaceagent.ResourceReceiptHistory(detail, current)
	if !strings.Contains(text, `"id":"asset"`) || strings.Contains(text, "foreign") || strings.Contains(text, "evil") || strings.Count(text, `"kind":"skill"`) != 1 {
		t.Fatalf("invalid history: %s", text)
	}
	current.UserID = "other"
	if workspaceagent.ResourceReceiptHistory(detail, current) != "" {
		t.Fatal("cross-owner history")
	}
	current = detail.Conversation
	current.WorkspaceID = "other"
	if workspaceagent.ResourceReceiptHistory(detail, current) != "" {
		t.Fatal("cross-workspace history")
	}
	current = detail.Conversation
	current.ID = "other"
	if workspaceagent.ResourceReceiptHistory(detail, current) != "" {
		t.Fatal("cross-conversation history")
	}
	current = detail.Conversation
	cutoff := now.Add(time.Second)
	current.ContextStartAt = &cutoff
	if workspaceagent.ResourceReceiptHistory(detail, current) != "" {
		t.Fatal("reset context included older receipt")
	}
}

func TestLocalRequestPreparerResourceHistoryIsBuiltinOnly(t *testing.T) {
	request := preparerAcceptRequest(false)
	current := request.Conversation
	now := time.Now()
	payload, _ := json.Marshal(workspaceagent.ResourceProposalInput{ResourceKind: "flow", Scope: "workspace", DraftID: "draft"})
	proposal := workspaceagent.ActionProposal{ID: "draft", Kind: workspaceagent.ActionResourceCreate, Status: workspaceagent.ProposalApplied, UserID: current.UserID, WorkspaceID: current.WorkspaceID, ConversationID: current.ID, Payload: payload, AppliedAt: &now, UpdatedAt: now, Result: &workspaceagent.ActionResult{ResourceKind: "flow", ResourceID: "saved", Link: workspaceagent.ResourceReceiptLink(current.WorkspaceID, "flow", "saved")}}
	detail, _ := json.Marshal(workspaceagent.ConversationDetail{Conversation: current, Proposals: []workspaceagent.ActionProposal{proposal}})
	transport := &preparerTransport{response: api.Response{Data: detail}}
	preparer := newPreparerFixture(t, transport, &preparerActionModes{maximum: workspaceagent.ActionModeAutomatic})
	for _, builtin := range []bool{false, true} {
		request.Turn.Instructions = nil
		if builtin {
			request.Turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{workspaceagent.PlatformAssistantAssignment().Source}}
		}
		run, err := preparer.Prepare(t.Context(), request)
		if err != nil || strings.Contains(run.InitialContext, `"id":"saved"`) != builtin {
			t.Fatalf("builtin=%v context=%s err=%v", builtin, run.InitialContext, err)
		}
	}
	request.Turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{workspaceagent.PlatformAssistantAssignment().Source, {Kind: "group_context", Enabled: true}}}
	run, err := preparer.Prepare(t.Context(), request)
	if err != nil || strings.Contains(run.InitialContext, `"id":"saved"`) {
		t.Fatalf("group history leaked: %s %v", run.InitialContext, err)
	}
}
