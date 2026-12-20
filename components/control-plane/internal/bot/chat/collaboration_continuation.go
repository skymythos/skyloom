package workspaceagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// collaborationPendingReader is intentionally narrower than Repository: only
// the local conversation bridge can expose owner-scoped, ready collaboration
// receipts. PostgreSQL-backed Assistant conversations cannot manufacture them.
type collaborationPendingReader interface {
	PendingCollaboration(context.Context, string) ([]api.CollaborationBatch, error)
}

type collaborationContinuationKey struct{}

func collaborationContinuation(ctx context.Context, batchID string) context.Context {
	return context.WithValue(ctx, collaborationContinuationKey{}, batchID)
}

func collaborationContinuationBatchID(ctx context.Context) string {
	batchID, _ := ctx.Value(collaborationContinuationKey{}).(string)
	return strings.TrimSpace(batchID)
}

// ReconcileCollaboration turns every stable local member-receipt batch into a
// new main-Agent Turn. It deliberately submits through Application.SubmitTurn,
// so current Workspace authorization, the model lock, and MCP capabilities are
// all re-established instead of replaying a previous Turn's secret material.
//
// A failure for one batch does not stop later batches. The returned joined error
// retains each failed batch ID for lifecycle diagnostics and retry.
func (a *Application) ReconcileCollaboration(ctx context.Context, principal identity.Principal) error {
	if a == nil || a.turns == nil || principal.SubjectID == "" {
		return ErrInvalid
	}
	reader, ok := a.turns.repository.(collaborationPendingReader)
	if !ok {
		return ErrCapabilityUnavailable
	}
	batches, err := reader.PendingCollaboration(ctx, principal.SubjectID)
	if err != nil {
		return err
	}
	var result error
	for _, batch := range batches {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		batchCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := a.continueCollaborationBatch(batchCtx, principal, batch)
		cancel()
		if err != nil {
			result = errors.Join(result, fmt.Errorf("collaboration batch %q: %w", batch.ID, err))
		}
	}
	return result
}

func (a *Application) continueCollaborationBatch(ctx context.Context, principal identity.Principal, batch api.CollaborationBatch) error {
	if a.HandleCollaborationBatch != nil {
		handled, err := a.HandleCollaborationBatch(ctx, principal, batch)
		if handled || err != nil {
			return err
		}
	}
	_, err := a.SubmitCollaborationBatch(ctx, principal, batch, "collaboration-"+batch.ID)
	return err
}

// SubmitCollaborationBatch 复用同一 Runner 批次和受理入口；调用者持有服务器读取的批次。
func (a *Application) SubmitCollaborationBatch(ctx context.Context, principal identity.Principal, batch api.CollaborationBatch, commandID string) (Acceptance, error) {
	batch.ID = strings.TrimSpace(batch.ID)
	batch.WorkspaceID = strings.TrimSpace(batch.WorkspaceID)
	batch.ConversationID = strings.TrimSpace(batch.ConversationID)
	if batch.ID == "" || batch.WorkspaceID == "" || batch.ConversationID == "" || len("collaboration-"+batch.ID) > 200 || len(batch.Receipts) == 0 {
		return Acceptance{}, ErrInvalid
	}
	if !principal.CanAccessWorkspace(batch.WorkspaceID) {
		return Acceptance{}, ErrForbidden
	}
	// 按持久绑定读取会话；SubmitTurn 的幂等查询显式使用下方 AgentSession 类型。
	detail, err := a.GetConversation(ctx, principal, batch.WorkspaceID, batch.ConversationID)
	if err != nil {
		return Acceptance{}, err
	}
	if detail.Conversation.Type != ConversationTypeAgentSession || detail.Conversation.UserID != principal.SubjectID || len(detail.Turns) == 0 {
		return Acceptance{}, ErrConflict
	}
	latest := detail.Turns[len(detail.Turns)-1]
	return a.SubmitTurn(collaborationContinuation(ctx, batch.ID), principal, SubmitTurnRequest{
		WorkspaceID:      batch.WorkspaceID,
		ConversationID:   batch.ConversationID,
		Text:             batch.Prompt(),
		IdempotencyKey:   commandID,
		SkillReferences:  cloneSkillReferences(latest.SkillReferences),
		WorkMode:         latest.WorkMode,
		ConversationType: ConversationTypeAgentSession,
		AgentBotID:       detail.Conversation.AgentBotID,
		RuntimeID:        detail.Conversation.RuntimeID,
	})
}
