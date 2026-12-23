package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func restoreProposal(b json.RawMessage, p *ActionProposal) error {
	if err := json.Unmarshal(b, p); err != nil {
		return err
	}
	var private struct {
		Key string `json:"_decisionKey"`
	}
	_ = json.Unmarshal(b, &private)
	p.DecisionKey = private.Key
	return nil
}
func (r *LocalConversationRepository) CreateProposal(ctx context.Context, p ActionProposal) (ActionProposal, error) {
	c, err := r.GetConversationBinding(ctx, p.UserID, p.ConversationID)
	if err != nil {
		return ActionProposal{}, err
	}
	if c.WorkspaceID != p.WorkspaceID {
		return ActionProposal{}, ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.CreateProposal(ctx, p)
	}
	if r.usePGAuthority() {
		return r.createPGProposal(ctx, p)
	}
	b, _ := json.Marshal(p)
	var out ActionProposal
	err = r.call(ctx, p.UserID, api.Request{Operation: "proposal.create", WorkspaceID: p.WorkspaceID, ConversationID: p.ConversationID, Value: b}, &out)
	return out, err
}
func (r *LocalConversationRepository) GetProposal(ctx context.Context, user, ws, id string) (ActionProposal, error) {
	if r.usePGAuthority() {
		if p, err := r.getPGProposal(ctx, user, ws, id); err == nil {
			return p, nil
		} else if !errors.Is(err, ErrNotFound) {
			return ActionProposal{}, err
		}
	}
	p, err := r.PostgresRepository.GetProposal(ctx, user, ws, id)
	if err == nil {
		c, e := r.GetConversationBinding(ctx, user, p.ConversationID)
		if e != nil {
			return p, e
		}
		if hostedInControlPlane(c.Type) {
			return p, nil
		}
	} else if !errors.Is(err, ErrNotFound) {
		if r.usePGAuthority() && errors.Is(err, ErrInvalid) {
			return ActionProposal{}, ErrNotFound
		}
		return p, err
	}
	if r.usePGAuthority() {
		return ActionProposal{}, ErrNotFound
	}
	var b json.RawMessage
	err = r.call(ctx, user, api.Request{Operation: "proposal.get", WorkspaceID: ws, TurnID: id}, &b)
	if err != nil {
		return ActionProposal{}, err
	}
	err = restoreProposal(b, &p)
	return p, err
}
func (r *LocalConversationRepository) DecideProposal(ctx context.Context, user, ws, id string, decision ProposalDecision, revision uint64, key string, now time.Time) (ActionProposal, bool, error) {
	p, err := r.GetProposal(ctx, user, ws, id)
	if err != nil {
		return p, false, err
	}
	c, err := r.GetConversationBinding(ctx, user, p.ConversationID)
	if err != nil {
		return p, false, err
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.DecideProposal(ctx, user, ws, id, decision, revision, key, now)
	}
	if r.usePGAuthority() {
		return r.decidePGProposal(ctx, user, ws, id, decision, revision, key, now)
	}
	var out struct {
		Proposal json.RawMessage
		Fresh    bool
	}
	err = r.call(ctx, user, api.Request{Operation: "proposal.decide", WorkspaceID: ws, TurnID: id, Status: string(decision), ExpectedRevision: revision, IdempotencyKey: key}, &out)
	if err == nil {
		err = restoreProposal(out.Proposal, &p)
	}
	return p, out.Fresh, err
}
func (r *LocalConversationRepository) CompleteProposal(ctx context.Context, id, key string, result ActionResult, now time.Time) (ActionProposal, error) {
	// Existing Assistant proposals retain their original repository path. Local
	// proposal completion is owner scoped by the authenticated application call.
	p, ok := iam.PrincipalFromContext(ctx)
	if !ok {
		return ActionProposal{}, ErrForbidden
	}
	if r.usePGAuthority() {
		if prop, err := r.completePGProposal(ctx, p.SubjectID, id, key, result, now); err == nil {
			return prop, nil
		} else if !errors.Is(err, ErrNotFound) {
			return ActionProposal{}, err
		}
	}
	old, lookupErr := scanProposal(r.pool.QueryRow(ctx, `SELECT `+proposalColumns+` FROM workspace_agent_action_proposals WHERE id=$1 AND user_id=$2`, id, p.SubjectID))
	if lookupErr == nil {
		binding, e := r.PostgresRepository.GetConversationBinding(ctx, p.SubjectID, old.ConversationID)
		if e != nil {
			return ActionProposal{}, e
		}
		if hostedInControlPlane(binding.Type) {
			return r.PostgresRepository.CompleteProposal(ctx, id, key, result, now)
		}
	} else if !errors.Is(lookupErr, ErrNotFound) {
		return ActionProposal{}, lookupErr
	}
	var b json.RawMessage
	err := r.call(ctx, p.SubjectID, api.Request{Operation: "proposal.get", TurnID: id}, &b)
	if errors.Is(err, ErrNotFound) {
		return r.PostgresRepository.CompleteProposal(ctx, id, key, result, now)
	}
	if err != nil {
		return ActionProposal{}, err
	}
	var proposal ActionProposal
	if err = restoreProposal(b, &proposal); err != nil {
		return proposal, err
	}
	value, _ := json.Marshal(result)
	err = r.call(ctx, p.SubjectID, api.Request{Operation: "proposal.complete", WorkspaceID: proposal.WorkspaceID, TurnID: id, IdempotencyKey: key, Value: value}, &b)
	if err == nil {
		err = restoreProposal(b, &proposal)
	}
	return proposal, err
}
