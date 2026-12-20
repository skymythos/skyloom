package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type threadPassResumeReconciler interface {
	ClaimThreadPassResumes(context.Context, string) ([]api.ThreadPassResumeClaim, error)
	StartThreadPassResume(context.Context, string, api.ThreadPassResumeClaim) (api.ThreadPassState, error)
}

// ClaimThreadPassResumes 拉取当前宿主中所有待恢复且租约未冲突的 Thread Pass 检查点。
func (r *LocalConversationRepository) ClaimThreadPassResumes(ctx context.Context, user string) ([]api.ThreadPassResumeClaim, error) {
	if r == nil || strings.TrimSpace(user) == "" {
		return nil, ErrInvalid
	}
	var claims []api.ThreadPassResumeClaim
	if err := r.call(ctx, user, api.Request{Operation: api.OperationThreadPassResumeClaim}, &claims); err != nil {
		return nil, err
	}
	return claims, nil
}

// StartThreadPassResume 为已领取的 Thread Pass 检查点注入全新短租约凭据并恢复执行。
func (r *LocalConversationRepository) StartThreadPassResume(ctx context.Context, user string, claim api.ThreadPassResumeClaim) (api.ThreadPassState, error) {
	if r == nil || strings.TrimSpace(user) == "" || claim.State.Fence == 0 {
		return api.ThreadPassState{}, ErrInvalid
	}
	if r.prepare == nil {
		return api.ThreadPassState{}, ErrAgentServerUnavailable
	}
	acceptReq, prepared, err := r.prepareThreadPassResumeInputs(ctx, claim)
	if err != nil {
		return api.ThreadPassState{}, err
	}
	startPayload, err := json.Marshal(api.ThreadPassResumeStart{Fence: claim.State.Fence})
	if err != nil {
		return api.ThreadPassState{}, err
	}
	var state api.ThreadPassState
	err = r.call(ctx, user, api.Request{
		Operation:      api.OperationThreadPassResumeStart,
		WorkspaceID:    claim.State.WorkspaceID,
		ConversationID: claim.State.ConversationID,
		TurnID:         claim.State.TurnID,
		Accept:         &acceptReq,
		Native:         &prepared,
		Value:          startPayload,
	}, &state)
	return state, err
}

func (r *LocalConversationRepository) prepareThreadPassResumeInputs(ctx context.Context, claim api.ThreadPassResumeClaim) (api.Accept, native.RunRequest, error) {
	accepted, err := convertThreadPassAcceptRequest(claim)
	if err != nil {
		return api.Accept{}, native.RunRequest{}, err
	}
	prepared, err := r.prepare(ctx, accepted)
	if err != nil {
		return api.Accept{}, native.RunRequest{}, err
	}
	var acceptReq api.Accept
	if err = convertLocal(accepted, &acceptReq); err != nil {
		return api.Accept{}, native.RunRequest{}, err
	}
	return acceptReq, prepared, nil
}

func convertThreadPassAcceptRequest(claim api.ThreadPassResumeClaim) (AcceptRequest, error) {
	var accepted AcceptRequest
	if err := convertLocal(claim.Conversation, &accepted.Conversation); err != nil {
		return AcceptRequest{}, err
	}
	if err := convertLocal(claim.Turn, &accepted.Turn); err != nil {
		return AcceptRequest{}, err
	}
	if err := convertLocal(claim.Message, &accepted.Message); err != nil {
		return AcceptRequest{}, err
	}
	return accepted, nil
}

// ReconcileThreadPassResumes 复验主体与工作区实时访问权，并为重启中断的多 Pass Thread 续接短租约凭据。
func (a *Application) ReconcileThreadPassResumes(ctx context.Context, principal identity.Principal) error {
	if a == nil || a.turns == nil || principal.SubjectID == "" || principal.IsService() {
		return ErrInvalid
	}
	reconciler, ok := a.turns.repository.(threadPassResumeReconciler)
	if !ok {
		return ErrCapabilityUnavailable
	}
	claims, err := reconciler.ClaimThreadPassResumes(ctx, principal.SubjectID)
	if err != nil {
		return err
	}
	var result error
	for _, claim := range claims {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		claimCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := a.resumeClaimedThreadPass(claimCtx, principal, reconciler, claim)
		cancel()
		if err != nil {
			result = errors.Join(result, fmt.Errorf("thread pass resume %q: %w", claim.State.TurnID, err))
		}
	}
	return result
}

func (a *Application) verifyThreadPassResumeAccess(ctx context.Context, principal identity.Principal, claim api.ThreadPassResumeClaim, ws, convID, turnID string) error {
	if !principal.CanAccessWorkspace(ws) {
		_, _, _ = a.turns.CancelTurn(ctx, principal.SubjectID, ws, convID, turnID, claim.Turn.Revision)
		return ErrForbidden
	}
	detail, err := a.GetConversation(ctx, principal, ws, convID)
	if errors.Is(err, ErrForbidden) || errors.Is(err, ErrConflict) {
		_, _, _ = a.turns.CancelTurn(ctx, principal.SubjectID, ws, convID, turnID, claim.Turn.Revision)
		return err
	}
	if err != nil {
		return err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession || detail.Conversation.UserID != principal.SubjectID {
		return ErrForbidden
	}
	return nil
}

func (a *Application) resumeClaimedThreadPass(ctx context.Context, principal identity.Principal, reconciler threadPassResumeReconciler, claim api.ThreadPassResumeClaim) error {
	ws := strings.TrimSpace(claim.State.WorkspaceID)
	convID := strings.TrimSpace(claim.State.ConversationID)
	turnID := strings.TrimSpace(claim.State.TurnID)
	if ws == "" || convID == "" || turnID == "" {
		return ErrInvalid
	}
	if err := a.verifyThreadPassResumeAccess(ctx, principal, claim, ws, convID, turnID); err != nil {
		return err
	}
	if _, err := reconciler.StartThreadPassResume(ctx, principal.SubjectID, claim); err != nil {
		if errors.Is(err, ErrForbidden) {
			_, _, _ = a.turns.CancelTurn(ctx, principal.SubjectID, ws, convID, turnID, claim.Turn.Revision)
		}
		return err
	}
	return nil
}
