package workspaceagent

import (
	"context"
	"encoding/json"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"time"
)

func (r *LocalConversationRepository) ControlQueue(ctx context.Context, user, ws, conversation string, command api.QueueControl, now time.Time) (api.QueueState, error) {
	c, err := r.GetConversationBinding(ctx, user, conversation)
	if err != nil || c.WorkspaceID != ws {
		return api.QueueState{}, ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.ControlQueue(ctx, user, ws, conversation, command, now)
	}
	var state api.QueueState
	value, err := json.Marshal(command)
	if err != nil {
		return state, ErrInvalid
	}
	err = r.call(ctx, user, api.Request{Operation: "queue.control", WorkspaceID: ws, ConversationID: conversation, Value: value}, &state)
	if err == nil && !state.Paused && state.EditingTurnID == "" {
		err = r.restartQueued(ctx, user, ws, conversation)
		if err != nil {
			pause, _ := json.Marshal(api.QueueControl{Action: "pause", ExpectedQueueRevision: state.Revision})
			_ = r.call(ctx, user, api.Request{Operation: "queue.control", WorkspaceID: ws, ConversationID: conversation, Value: pause}, nil)
		}
	}
	return state, err
}

func (r *LocalConversationRepository) restartQueued(ctx context.Context, user, ws, conversation string) error {
	var detail ConversationDetail
	err := r.call(ctx, user, api.Request{Operation: "get", WorkspaceID: ws, ConversationID: conversation}, &detail)
	if err != nil {
		return err
	}
	for _, turn := range detail.Turns {
		if turn.Status != TurnQueued {
			continue
		}
		accepted, found := queuedLocalAcceptance(detail, turn)
		if !found {
			continue
		}
		if err = r.startQueuedAcceptance(ctx, user, ws, conversation, accepted); err != nil {
			return err
		}
	}
	return nil
}

func queuedLocalAcceptance(detail ConversationDetail, turn Turn) (AcceptRequest, bool) {
	for _, message := range detail.Messages {
		if message.ID == turn.MessageID && message.Action == "" && message.Role == "user" {
			return AcceptRequest{Conversation: detail.Conversation, Turn: turn, Message: message}, true
		}
	}
	return AcceptRequest{}, false
}

func (r *LocalConversationRepository) startQueuedAcceptance(ctx context.Context, user, ws, conversation string, accepted AcceptRequest) error {
	prepared, err := r.prepare(ctx, accepted)
	if err != nil {
		return err
	}
	var request api.Accept
	if err = convertLocal(accepted, &request); err != nil {
		return err
	}
	return r.call(ctx, user, api.Request{Operation: "start", WorkspaceID: ws, ConversationID: conversation, TurnID: accepted.Turn.ID, Accept: &request, Native: &prepared}, nil)
}
