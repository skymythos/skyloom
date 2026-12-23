package workspaceagent

import (
	"context"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"time"
)

type QueueControlRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	api.QueueControl
}

type queueControlRepository interface {
	ControlQueue(context.Context, string, string, string, api.QueueControl, time.Time) (api.QueueState, error)
}

func (a *Application) ControlQueue(ctx context.Context, p iam.Principal, q QueueControlRequest) (ConversationDetail, error) {
	detail, err := a.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return ConversationDetail{}, err
	}
	repository, ok := a.turns.repository.(queueControlRepository)
	if !ok {
		return ConversationDetail{}, ErrCapabilityUnavailable
	}
	_, err = repository.ControlQueue(ctx, p.SubjectID, q.WorkspaceID, q.ConversationID, q.QueueControl, a.turns.now().UTC())
	if err != nil {
		return ConversationDetail{}, err
	}
	if q.Action == "insert" {
		for _, turn := range detail.Turns {
			if turn.ID != q.TurnID && queueTurnExecuting(detail, turn) {
				if err = a.cancelQueueExecution(ctx, p, q, turn.ID); err != nil {
					return ConversationDetail{}, err
				}
			}
		}
	}
	return a.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID)
}

func (a *Application) cancelQueueExecution(ctx context.Context, p iam.Principal, q QueueControlRequest, id string) error {
	for range 3 {
		detail, err := a.GetConversation(ctx, p, q.WorkspaceID, q.ConversationID)
		if err != nil {
			return err
		}
		for _, turn := range detail.Turns {
			if turn.ID != id || (turn.Status != TurnRunning && turn.Status != TurnQueued) {
				continue
			}
			_, _, err = a.CancelTurn(ctx, p, CancelTurnRequest{WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, TurnID: id, ExpectedRevision: turn.Revision})
			if errors.Is(err, ErrConflict) {
				break
			}
			return err
		}
		if err == nil {
			return nil
		}
	}
	return ErrConflict
}

func queueStateTransition(state api.QueueState, command api.QueueControl) (api.QueueState, error) {
	next, err := api.NextQueueState(state, command)
	if err == nil {
		return next, nil
	}
	if err.Error() == "invalid" {
		return state, ErrInvalid
	}
	return state, ErrConflict
}

func queueTurnExecuting(detail ConversationDetail, turn Turn) bool {
	if turn.Status == TurnRunning {
		return true
	}
	if turn.Status != TurnQueued {
		return false
	}
	for _, message := range detail.Messages {
		if message.ID == turn.MessageID && message.DeliveredAt != nil {
			return true
		}
	}
	return false
}
