package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

type recordingActionExecutor struct {
	calls   int
	request workspaceagent.ActionExecutionRequest
}

func (executor *recordingActionExecutor) Execute(_ context.Context, request workspaceagent.ActionExecutionRequest) (workspaceagent.ActionResult, error) {
	executor.calls++
	executor.request = request
	return workspaceagent.ActionResult{ResourceKind: "task", ResourceID: "task-created-1", Link: "/w/workspace-a/tasks/task-created-1"}, nil
}

func TestActionFormCannotExecuteThroughModelAndRecordsTrustedReceipt(t *testing.T) {
	repository := chattest.NewMemoryProposalRepository()
	executor := &recordingActionExecutor{}
	service, err := workspaceagent.NewProposalService(repository)
	if err != nil {
		t.Fatal(err)
	}
	if err = service.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifierFunc(func(_ context.Context, _ identity.Principal, _ workspaceagent.ActionProposal, result workspaceagent.ActionResult) (workspaceagent.ActionResult, error) {
		return result, nil
	})); err != nil {
		t.Fatal(err)
	}
	proposal, err := service.Propose(t.Context(), workspaceagent.ProposeActionRequest{
		ConversationID: "chat-1", TurnID: "turn-1", WorkspaceID: "workspace-a", UserID: "user-a",
		Kind: workspaceagent.ActionDevelopmentEnvironmentCreate, Summary: "创建开发机",
		Payload: json.RawMessage(`{"workspaceId":"workspace-a","name":"frontend-lab","size":"standard"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if proposal.Status != workspaceagent.ProposalPending || executor.calls != 0 {
		t.Fatalf("proposal = %#v, executor calls = %d", proposal, executor.calls)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	decision := workspaceagent.DecideProposalRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, Decision: workspaceagent.ProposalApprove, ExpectedRevision: proposal.Revision, IdempotencyKey: "approve-1"}
	if _, err = service.Decide(t.Context(), principal, decision); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("model-style approval error = %v, want ErrInvalid", err)
	}
	applied, err := service.CompleteActionForm(t.Context(), principal, workspaceagent.CompleteActionFormRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, ExpectedRevision: proposal.Revision, IdempotencyKey: "receipt-1", Result: workspaceagent.ActionResult{ResourceKind: "development_environment", ResourceID: "dev-created-1", Link: "/w/workspace-a/development-environments"}})
	if err != nil {
		t.Fatal(err)
	}
	if applied.Status != workspaceagent.ProposalApplied || applied.Result == nil || applied.Result.ResourceID != "dev-created-1" {
		t.Fatalf("applied proposal = %#v", applied)
	}
	if executor.calls != 0 {
		t.Fatalf("ActionExecutor was called %d times", executor.calls)
	}
	retried, err := service.CompleteActionForm(t.Context(), principal, workspaceagent.CompleteActionFormRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, ExpectedRevision: proposal.Revision, IdempotencyKey: "receipt-1", Result: workspaceagent.ActionResult{ResourceKind: "development_environment", ResourceID: "dev-created-1", Link: "/w/workspace-a/development-environments"}})
	if err != nil {
		t.Fatal(err)
	}
	if retried.Status != workspaceagent.ProposalApplied || executor.calls != 0 {
		t.Fatalf("retry = %#v, executor calls = %d", retried, executor.calls)
	}
}

func TestProposalRejectsNonObjectPayloadAndCrossUserDecision(t *testing.T) {
	repository := chattest.NewMemoryProposalRepository()
	service, err := workspaceagent.NewProposalService(repository)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Propose(t.Context(), workspaceagent.ProposeActionRequest{ConversationID: "chat-1", TurnID: "turn-1", WorkspaceID: "workspace-a", UserID: "user-a", Kind: workspaceagent.ActionDevelopmentEnvironmentCreate, Summary: "bad", Payload: json.RawMessage(`[]`)}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("Propose(array) error = %v, want %v", err, workspaceagent.ErrInvalid)
	}
	proposal, err := service.Propose(t.Context(), workspaceagent.ProposeActionRequest{ConversationID: "chat-1", TurnID: "turn-1", WorkspaceID: "workspace-a", UserID: "user-a", Kind: workspaceagent.ActionDevelopmentEnvironmentCreate, Summary: "safe", Payload: json.RawMessage(`{"workspaceId":"workspace-a","name":"safe"}`)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Decide(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, workspaceagent.DecideProposalRequest{WorkspaceID: "workspace-a", ProposalID: proposal.ID, Decision: workspaceagent.ProposalReject, ExpectedRevision: 1, IdempotencyKey: "reject-1"})
	if !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("cross-user Decide() error = %v, want %v", err, workspaceagent.ErrNotFound)
	}
}
