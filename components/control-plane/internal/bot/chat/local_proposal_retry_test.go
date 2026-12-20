package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
)

// runnerProposalRetryFixture 模拟 Runner 的重复决定 fresh=false 和首次完成 RPC 失败。
type runnerProposalRetryFixture struct {
	*chattest.MemoryProposalRepository
	failed        bool
	completeCalls int
}

func (r *runnerProposalRetryFixture) DecideProposal(ctx context.Context, user, ws, id string, decision workspaceagent.ProposalDecision, revision uint64, key string, now time.Time) (workspaceagent.ActionProposal, bool, error) {
	current, err := r.GetProposal(ctx, user, ws, id)
	if err != nil {
		return current, false, err
	}
	if current.DecisionKey == key && current.Decision == decision {
		return current, false, nil
	}
	return r.MemoryProposalRepository.DecideProposal(ctx, user, ws, id, decision, revision, key, now)
}
func (r *runnerProposalRetryFixture) CompleteProposal(ctx context.Context, id, key string, result workspaceagent.ActionResult, now time.Time) (workspaceagent.ActionProposal, error) {
	r.completeCalls++
	if !r.failed {
		r.failed = true
		return workspaceagent.ActionProposal{}, errors.New("runner complete RPC failed")
	}
	return r.MemoryProposalRepository.CompleteProposal(ctx, id, key, result, now)
}
func TestCompleteActionFormRetriesRunnerApprovedProposal(t *testing.T) {
	repo := &runnerProposalRetryFixture{MemoryProposalRepository: chattest.NewMemoryProposalRepository()}
	service, _ := workspaceagent.NewProposalService(repo)
	verifyCalls := 0
	_ = service.SetActionReceiptVerifier(workspaceagent.ActionReceiptVerifierFunc(func(_ context.Context, _ identity.Principal, _ workspaceagent.ActionProposal, result workspaceagent.ActionResult) (workspaceagent.ActionResult, error) {
		verifyCalls++
		if result.ResourceID != "actual" {
			return workspaceagent.ActionResult{}, workspaceagent.ErrInvalid
		}
		result.Link = "/verified"
		return result, nil
	}))
	p := identity.Principal{SubjectID: "user", WorkspaceIDs: []string{"ws"}}
	proposal := workspaceagent.ActionProposal{ID: "origin", Kind: workspaceagent.ActionResourceCreate, UserID: "user", WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", Payload: json.RawMessage(`{}`), Status: workspaceagent.ProposalPending, Revision: 1}
	if _, err := repo.CreateProposal(t.Context(), proposal); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.CompleteActionFormRequest{WorkspaceID: "ws", ProposalID: "origin", ExpectedRevision: 1, IdempotencyKey: "key", Result: workspaceagent.ActionResult{ResourceKind: "skill", ResourceID: "actual", Link: "https://untrusted"}}
	if _, err := service.CompleteActionForm(t.Context(), p, request); err == nil {
		t.Fatal("expected transport failure")
	}
	wrong := request
	wrong.IdempotencyKey = "other"
	if _, err := service.CompleteActionForm(t.Context(), p, wrong); err == nil {
		t.Fatal("other key accepted")
	}
	forged := request
	forged.Result.ResourceID = "forged"
	if _, err := service.CompleteActionForm(t.Context(), p, forged); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("unverified retry: %v", err)
	}
	applied, err := service.CompleteActionForm(t.Context(), p, request)
	if err != nil || applied.Status != workspaceagent.ProposalApplied || applied.Result == nil || applied.Result.Link != "/verified" || repo.completeCalls != 2 || verifyCalls < 2 {
		t.Fatalf("failed resume: %+v calls=%d verifies=%d err=%v", applied, repo.completeCalls, verifyCalls, err)
	}
	repeated, err := service.CompleteActionForm(t.Context(), p, request)
	if err != nil || repeated.Status != workspaceagent.ProposalApplied || repo.completeCalls != 2 {
		t.Fatalf("replay: %+v %v", repeated, err)
	}
}
