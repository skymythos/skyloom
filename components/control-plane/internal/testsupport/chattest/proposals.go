package chattest

import (
	"context"
	"sync"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
)

type MemoryProposalRepository struct {
	Mu     sync.Mutex
	values map[string]workspaceagent.ActionProposal
}

func NewMemoryProposalRepository() *MemoryProposalRepository {
	return &MemoryProposalRepository{values: map[string]workspaceagent.ActionProposal{}}
}

func (repository *MemoryProposalRepository) CreateProposal(_ context.Context, proposal workspaceagent.ActionProposal) (workspaceagent.ActionProposal, error) {
	repository.Mu.Lock()
	defer repository.Mu.Unlock()
	if _, exists := repository.values[proposal.ID]; exists {
		return workspaceagent.ActionProposal{}, workspaceagent.ErrConflict
	}
	repository.values[proposal.ID] = cloneProposal(proposal)
	return cloneProposal(proposal), nil
}

func (repository *MemoryProposalRepository) GetProposal(_ context.Context, userID, workspaceID, proposalID string) (workspaceagent.ActionProposal, error) {
	repository.Mu.Lock()
	defer repository.Mu.Unlock()
	proposal, exists := repository.values[proposalID]
	if !exists || proposal.UserID != userID || proposal.WorkspaceID != workspaceID {
		return workspaceagent.ActionProposal{}, workspaceagent.ErrNotFound
	}
	return cloneProposal(proposal), nil
}

func (repository *MemoryProposalRepository) ListProposals(_ context.Context, userID, workspaceID, conversationID string) []workspaceagent.ActionProposal {
	repository.Mu.Lock()
	defer repository.Mu.Unlock()
	values := []workspaceagent.ActionProposal{}
	for _, proposal := range repository.values {
		if proposal.UserID == userID && proposal.WorkspaceID == workspaceID && proposal.ConversationID == conversationID {
			values = append(values, cloneProposal(proposal))
		}
	}
	return values
}

func (repository *MemoryProposalRepository) DecideProposal(_ context.Context, userID, workspaceID, proposalID string, decision workspaceagent.ProposalDecision, expectedRevision uint64, idempotencyKey string, now time.Time) (workspaceagent.ActionProposal, bool, error) {
	repository.Mu.Lock()
	defer repository.Mu.Unlock()
	proposal, exists := repository.values[proposalID]
	if !exists || proposal.UserID != userID || proposal.WorkspaceID != workspaceID {
		return workspaceagent.ActionProposal{}, false, workspaceagent.ErrNotFound
	}
	if proposal.DecisionKey != "" {
		if proposal.DecisionKey != idempotencyKey || proposal.Decision != decision {
			return workspaceagent.ActionProposal{}, false, workspaceagent.ErrIdempotencyConflict
		}
		return cloneProposal(proposal), proposal.Status == workspaceagent.ProposalApproved, nil
	}
	if proposal.Status != workspaceagent.ProposalPending || proposal.Revision != expectedRevision {
		return workspaceagent.ActionProposal{}, false, workspaceagent.ErrConflict
	}
	proposal.DecisionKey, proposal.Decision, proposal.UpdatedAt, proposal.DecidedAt = idempotencyKey, decision, now, &now
	proposal.Revision++
	if decision == workspaceagent.ProposalReject {
		proposal.Status = workspaceagent.ProposalRejected
	} else {
		proposal.Status = workspaceagent.ProposalApproved
	}
	repository.values[proposalID] = cloneProposal(proposal)
	return cloneProposal(proposal), decision == workspaceagent.ProposalApprove, nil
}

func (repository *MemoryProposalRepository) CompleteProposal(_ context.Context, proposalID, idempotencyKey string, result workspaceagent.ActionResult, now time.Time) (workspaceagent.ActionProposal, error) {
	repository.Mu.Lock()
	defer repository.Mu.Unlock()
	proposal, exists := repository.values[proposalID]
	if !exists {
		return workspaceagent.ActionProposal{}, workspaceagent.ErrNotFound
	}
	if proposal.Status == workspaceagent.ProposalApplied && proposal.DecisionKey == idempotencyKey {
		return cloneProposal(proposal), nil
	}
	if proposal.Status != workspaceagent.ProposalApproved || proposal.DecisionKey != idempotencyKey {
		return workspaceagent.ActionProposal{}, workspaceagent.ErrConflict
	}
	proposal.Status, proposal.Result, proposal.UpdatedAt, proposal.AppliedAt = workspaceagent.ProposalApplied, &result, now, &now
	proposal.Revision++
	repository.values[proposalID] = cloneProposal(proposal)
	return cloneProposal(proposal), nil
}

func cloneProposal(proposal workspaceagent.ActionProposal) workspaceagent.ActionProposal {
	proposal.Payload = workspaceagent.CloneJSON(proposal.Payload)
	if proposal.Result != nil {
		result := *proposal.Result
		result.Receipt = workspaceagent.CloneJSON(result.Receipt)
		proposal.Result = &result
	}
	return proposal
}

var _ workspaceagent.ProposalRepository = (*MemoryProposalRepository)(nil)
