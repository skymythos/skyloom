// Package userquestionwait keeps transport waits separate from durable questions.
package userquestionwait

import (
	"context"
	"errors"
	"time"

	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// Await never holds a store lock while waiting for a human. A failed transport
// only interrupts its wait; the persisted question and answer remain available.
func Await(ctx context.Context, store uq.Port, in uq.CreateRequest) (uq.Question, error) {
	q, err := store.CreateQuestion(ctx, in)
	if err != nil {
		return q, err
	}
	// Store may bind this new invocation to an answer already returned and
	// delivered by the same execution. It has no live waiter to heartbeat,
	// return, or interrupt; input answered+returned+accepted → saved answer.
	if q.State == uq.StateAnswered && q.WaitState == uq.WaitReturned && q.DeliveryState == uq.DeliveryAccepted {
		return q, nil
	}
	returned := false
	defer func() {
		if !returned {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			_, _ = store.InterruptQuestion(cleanup, in.WorkspaceID, in.ConversationID, uq.InterruptRequest{QuestionID: q.ID, WaitOwnerInstance: in.WaitOwnerInstance, Reason: "transport_interrupted"})
		}
	}()
	poll := time.NewTicker(200 * time.Millisecond)
	defer poll.Stop()
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	for {
		if ctx.Err() != nil {
			return q, ctx.Err()
		}
		if q.WaitState == uq.WaitInterrupted {
			return q, errors.New("原提问调用已中断")
		}
		if q.State != uq.StatePending {
			q, err = store.MarkQuestionReturned(ctx, in.WorkspaceID, in.ConversationID, uq.ReturnRequest{QuestionID: q.ID, WaitOwnerInstance: in.WaitOwnerInstance})
			if err == nil {
				returned = true
			}
			return q, err
		}
		select {
		case <-ctx.Done():
			return q, ctx.Err()
		case <-poll.C:
			q, err = store.GetQuestion(ctx, in.WorkspaceID, in.ConversationID, q.ID)
		case <-heartbeat.C:
			q, err = store.HeartbeatQuestion(ctx, in.WorkspaceID, in.ConversationID, uq.HeartbeatRequest{QuestionID: q.ID, WaitOwnerInstance: in.WaitOwnerInstance})
		}
		if err != nil {
			return q, err
		}
	}
}
func Result(q uq.Question) map[string]any {
	action := "cancel"
	switch q.State {
	case uq.StateAnswered:
		action = "accept"
	case uq.StateDeclined:
		action = "decline"
	case uq.StateTimedOut:
		action = "timed_out"
	}
	result := map[string]any{"questionId": q.ID, "action": action, "reason": q.State}
	if q.State == uq.StateAnswered {
		result["answers"] = q.Answers
	}
	return result
}
