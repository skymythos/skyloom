package workspaceagent

import (
	"context"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func findTurnWithIndex(turns []Turn, id string) (*Turn, int) {
	for index := range turns {
		if turns[index].ID == id {
			return &turns[index], index
		}
	}
	return nil, -1
}

func validateRetryTurnPosition(detail ConversationDetail, source *Turn, sourceIndex int) error {
	if source == nil || source.Status != TurnFailed || sourceIndex != len(detail.Turns)-1 {
		return ErrConflict
	}
	if !retrySourceMessageValid(detail, source.MessageID) {
		return ErrConflict
	}
	return nil
}

func retrySourceMessageValid(detail ConversationDetail, messageID string) bool {
	sourceIdx := findUserMessageIndex(detail.Messages, messageID)
	if sourceIdx < 0 {
		return false
	}
	sourceMsg := detail.Messages[sourceIdx]
	if detail.Conversation.ContextStartAt != nil && sourceMsg.CreatedAt.Before(*detail.Conversation.ContextStartAt) {
		return false
	}
	return !hasLaterUserMessage(detail.Messages, sourceIdx, sourceMsg)
}

func findUserMessageIndex(messages []Message, id string) int {
	for index := range messages {
		if messages[index].ID == id && messages[index].Role == "user" {
			return index
		}
	}
	return -1
}

func hasLaterUserMessage(messages []Message, afterIdx int, source Message) bool {
	for index := afterIdx + 1; index < len(messages); index++ {
		candidate := messages[index]
		if candidate.Role != "user" {
			continue
		}
		if candidate.CreatedAt.After(source.CreatedAt) || candidate.CreatedAt.Equal(source.CreatedAt) && candidate.ID > source.ID {
			return true
		}
	}
	return false
}

func hasLaterRealActivity(detail ConversationDetail, since time.Time) bool {
	for _, turn := range detail.Turns {
		if turn.Status == TurnQueued || turn.Status == TurnRunning || turn.CreatedAt.After(since) {
			return true
		}
	}
	for _, msg := range detail.Messages {
		if msg.Role == "user" && msg.CreatedAt.After(since) {
			return true
		}
	}
	return false
}

func (a *Application) resolveRetryPositionConflict(ctx context.Context, principal identity.Principal, request SubmitTurnRequest, workModeExplicit bool, cause error) (Acceptance, error) {
	concurrent, lookupErr := a.turns.FindAcceptance(ctx, principal.SubjectID, request.WorkspaceID, request.IdempotencyKey, request.ConversationType)
	if lookupErr != nil {
		return Acceptance{}, cause
	}
	if replayErr := a.replaySubmissionWithWakeFallback(ctx, principal, request, concurrent, workModeExplicit); replayErr != nil {
		return Acceptance{}, replayErr
	}
	return concurrent, nil
}

func (a *Application) replaySubmissionWithWakeFallback(ctx context.Context, principal identity.Principal, request SubmitTurnRequest, existing Acceptance, workModeExplicit bool) error {
	err := a.validateConsoleSubmissionReplay(ctx, principal, request, existing, workModeExplicit)
	if err == nil || request.RetryTurnID == "" || a.wakeStore == nil {
		return err
	}
	convID := firstNonEmpty(request.ConversationID, existing.Conversation.ID)
	rec, ok := a.findConversationIntakeByTurn(ctx, principal.SubjectID, request.WorkspaceID, convID, request.RetryTurnID)
	if !ok || rec.MessageID != existing.Message.ID {
		return err
	}
	rewritten := request
	rewritten.RetryTurnID = rec.Request.RetryTurnID
	if !workModeExplicit {
		rewritten.WorkMode = normalizedWorkMode(existing.Turn.WorkMode)
	}
	return a.validateConsoleSubmissionReplay(ctx, principal, rewritten, existing, workModeExplicit)
}

func (a *Application) listConversationIntakesBestEffort(ctx context.Context, userID, workspaceID, conversationID string) []wakeIntakeRecord {
	if a == nil || a.wakeStore == nil || conversationID == "" {
		return nil
	}
	intakes, err := a.wakeStore.ListConversationIntakes(ctx, userID, workspaceID, conversationID)
	if err != nil {
		return nil
	}
	return intakes
}

func (a *Application) findConversationIntakeByTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string) (wakeIntakeRecord, bool) {
	if turnID == "" {
		return wakeIntakeRecord{}, false
	}
	for _, rec := range a.listConversationIntakesBestEffort(ctx, userID, workspaceID, conversationID) {
		if rec.TurnID == turnID {
			return rec, true
		}
	}
	return wakeIntakeRecord{}, false
}

func (a *Application) prepareFailedWakeIntakeRetry(ctx context.Context, principal identity.Principal, request *SubmitTurnRequest, workModeExplicit bool) error {
	if request.RetryTurnID == "" || request.ConversationID == "" {
		return nil
	}
	intakes := a.listConversationIntakesBestEffort(ctx, principal.SubjectID, request.WorkspaceID, request.ConversationID)
	idx, lastActive := locateWakeRetryTarget(intakes, request.RetryTurnID)
	if idx < 0 || intakes[idx].Status == wakeIntakeHandedOff {
		return nil
	}
	rec := intakes[idx]
	if rec.Status != wakeIntakeFailed || idx != lastActive {
		return ErrConflict
	}
	if err := a.validateFailedWakeRetryConsistency(ctx, principal, rec, *request, workModeExplicit); err != nil {
		return err
	}
	applyFailedWakeRetryRewrite(request, rec)
	return nil
}

func locateWakeRetryTarget(intakes []wakeIntakeRecord, turnID string) (int, int) {
	targetIdx, lastActive := -1, -1
	for i, rec := range intakes {
		if rec.TurnID == turnID {
			targetIdx = i
		}
		if rec.Status != wakeIntakeHandedOff {
			lastActive = i
		}
	}
	return targetIdx, lastActive
}

func (a *Application) validateFailedWakeRetryConsistency(ctx context.Context, principal identity.Principal, rec wakeIntakeRecord, request SubmitTurnRequest, workModeExplicit bool) error {
	turn := rec.Acceptance.Turn
	if !sameRetryModelSource(turn, request) {
		return ErrConflict
	}
	if workModeExplicit && request.WorkMode != normalizedWorkMode(turn.WorkMode) {
		return ErrConflict
	}
	if !sameRequestedDesignSession(turn.DesignSession, request.DesignSession) {
		return ErrConflict
	}
	if rec.IsNewConversation {
		return nil
	}
	detail, err := a.turns.GetConversationState(ctx, principal.SubjectID, request.WorkspaceID, rec.ConversationID)
	if err == nil && hasLaterRealActivity(detail, rec.CreatedAt) {
		return ErrConflict
	}
	return nil
}

func applyFailedWakeRetryRewrite(request *SubmitTurnRequest, rec wakeIntakeRecord) {
	request.failedWakeSourceID = rec.ID
	request.DesignSession = cloneDesignSession(rec.Acceptance.Turn.DesignSession)
	request.WorkMode = normalizedWorkMode(rec.Acceptance.Turn.WorkMode)
	if request.ReferencedMessageID == "" {
		request.ReferencedMessageID = rec.Request.ReferencedMessageID
	}
	if rec.Request.RetryTurnID != "" {
		request.RetryTurnID = rec.Request.RetryTurnID
		return
	}
	request.RetryTurnID = ""
	request.wakeMessageID = rec.MessageID
	if rec.IsNewConversation {
		request.ConversationID = ""
		request.wakeConversationID = rec.ConversationID
	}
}

func (a *Application) markFailedWakeSourceHandedOff(ctx context.Context, request SubmitTurnRequest) {
	if a != nil && a.wakeStore != nil && request.failedWakeSourceID != "" {
		_ = a.wakeStore.MarkHandedOff(ctx, request.failedWakeSourceID, time.Now().UTC())
	}
}
