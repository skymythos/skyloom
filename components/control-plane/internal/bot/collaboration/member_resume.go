package collaboration

import (
	"context"
	"errors"
	"strings"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type memberResumeClaimRepository interface {
	ClaimMemberInvocationResumes(context.Context, string) ([]agentconversationv1.MemberInvocationResumeClaim, error)
}

// ReconcileMemberResumes polls runner-persisted member invocations marked for
// cross-restart resumption, re-verifies real-time principal access, and invokes
// the managed runtime with fresh short-lived credentials.
func (s *Service) ReconcileMemberResumes(ctx context.Context, principal identity.Principal) error {
	if s == nil || s.invoker == nil || principal.SubjectID == "" {
		return ErrInvalid
	}
	claimer, ok := s.repository.(memberResumeClaimRepository)
	if !ok {
		return nil
	}
	ctx = identity.WithPrincipal(ctx, principal)
	claims, err := claimer.ClaimMemberInvocationResumes(ctx, principal.SubjectID)
	if err != nil {
		return err
	}
	var errs []error
	for _, claim := range claims {
		if ctx.Err() != nil {
			return errors.Join(append(errs, ctx.Err())...)
		}
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		resumeErr := s.resumeMemberClaim(callCtx, principal, claim)
		cancel()
		if resumeErr != nil && !errors.Is(resumeErr, ErrConflict) {
			errs = append(errs, resumeErr)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) resumeMemberClaim(ctx context.Context, principal identity.Principal, claim agentconversationv1.MemberInvocationResumeClaim) error {
	current, turnID, ok, err := s.loadResumableMemberSession(ctx, principal, claim)
	if err != nil || !ok {
		return err
	}
	frozen, err := s.prepareResumedMemberMemory(ctx, principal, &current, turnID)
	if err != nil {
		return err
	}
	invokeCtx := ctx
	if current.ExecutionTarget != nil && current.ExecutionTarget.Valid() {
		invokeCtx = WithPinnedExecutionTarget(ctx, *current.ExecutionTarget)
	}
	input := buildMemberResumeInvokeInput(current, turnID, frozen)
	_, err = s.invoker.Invoke(invokeCtx, principal, cloneAgentLock(current.Agent), input)
	return err
}

func (s *Service) loadResumableMemberSession(ctx context.Context, principal identity.Principal, claim agentconversationv1.MemberInvocationResumeClaim) (Session, string, bool, error) {
	if !validMemberResumeClaim(claim) {
		return Session{}, "", false, ErrInvalid
	}
	current, err := s.repository.GetSession(ctx, claim.MemberID)
	if err != nil {
		return Session{}, "", false, err
	}
	if !matchesResumableMemberClaim(current, principal, claim) {
		return Session{}, "", false, nil
	}
	req, err := withPersistedInvocationTurn(InvocationRequest{
		InvocationID:   current.LastInvocationID,
		SessionID:      current.ID,
		WorkspaceID:    current.WorkspaceID,
		ConversationID: current.ConversationID,
		TurnID:         current.LastInvocationTurnID,
		Instruction:    current.LastInstruction,
	}, current)
	if err != nil {
		return Session{}, "", false, err
	}
	if err = s.authorizeInvocationAccess(ctx, principal, req, current); err != nil {
		return Session{}, "", false, err
	}
	return current, req.TurnID, true, nil
}

func validMemberResumeClaim(claim agentconversationv1.MemberInvocationResumeClaim) bool {
	return strings.TrimSpace(claim.InvocationID) != "" &&
		strings.TrimSpace(claim.MemberID) != "" &&
		strings.TrimSpace(claim.WorkspaceID) != "" &&
		strings.TrimSpace(claim.ConversationID) != ""
}

func matchesResumableMemberClaim(current Session, principal identity.Principal, claim agentconversationv1.MemberInvocationResumeClaim) bool {
	return current.UserID == principal.SubjectID &&
		current.WorkspaceID == claim.WorkspaceID &&
		current.ConversationID == claim.ConversationID &&
		current.Agent.ExecutionKind == assetlibrary.AgentExecutionManagedRole &&
		current.LastInvocationID == claim.InvocationID &&
		invocationActive(current)
}

func (s *Service) prepareResumedMemberMemory(ctx context.Context, principal identity.Principal, current *Session, turnID string) (*FrozenMemory, error) {
	if !usesRoleMemory(current.Agent) {
		return nil, nil
	}
	if current.MemoryIntent != nil {
		switch s.roleMemoryAccess(ctx, principal, *current) {
		case memoryAccessRevoked:
			return nil, s.reconcileRevoked(ctx, principal, *current)
		case memoryAccessUnknown:
			return nil, ErrMemoryUnavailable
		}
	}
	prepared, frozen, err := s.prepareRoleMemory(ctx, principal, *current, turnID)
	if err != nil {
		if errors.Is(err, ErrForbidden) && current.MemoryIntent != nil && current.MemoryIntent.Phase == MemoryPhaseFrozen {
			return nil, s.reconcileRevoked(ctx, principal, *current)
		}
		return nil, err
	}
	*current = prepared
	return frozen, nil
}

func buildMemberResumeInvokeInput(current Session, turnID string, frozen *FrozenMemory) InvokeInput {
	input := InvokeInput{
		ExecutionBinding: cloneExecutionBinding(current.ExecutionBinding),
		ExecutionTarget:  cloneExecutionTarget(current.ExecutionTarget),
		InvocationID:     current.LastInvocationID,
		ConversationID:   current.ConversationID,
		SessionID:        current.ID,
		TurnID:           turnID,
		Instruction:      current.LastInstruction,
		Memory:           frozen,
		RemoteContextID:  current.RemoteContextID,
		RemoteTaskID:     current.RemoteTaskID,
	}
	if current.CapabilityAllowance != nil {
		input.CapabilityAllowance = cloneCapabilityAllowance(current.CapabilityAllowance)
		input.ProfileDigest = current.CapabilityAllowance.ProfileDigest
		input.CapabilitySnapshotDigest = current.CapabilityAllowance.SnapshotDigest
	}
	return input
}
