package agentconversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

type sessionQuestionInput struct {
	Message        string          `json:"message"`
	Schema         json.RawMessage `json:"schema"`
	TimeoutSeconds *int            `json:"timeoutSeconds,omitempty"`
}

func parseSessionQuestion(raw json.RawMessage) (sessionQuestionInput, error) {
	var input sessionQuestionInput
	if decodeSessionObject(raw, &input) != nil || utf8.RuneCountInString(input.Message) < 1 || utf8.RuneCountInString(input.Message) > 8000 || uq.ValidateSchema(input.Schema) != nil {
		return input, ErrInvalid
	}
	if input.TimeoutSeconds != nil && (*input.TimeoutSeconds < 1 || *input.TimeoutSeconds > 3600) {
		return input, ErrInvalid
	}
	return input, nil
}

func (scope *localSessionTools) askUser(ctx context.Context, raw json.RawMessage, sourceID string) (result json.RawMessage, resultErr error) {
	if strings.TrimSpace(sourceID) == "" || len(sourceID) > 512 || !scope.questionInFlight.CompareAndSwap(false, true) {
		return nil, ErrConflict
	}
	defer scope.questionInFlight.Store(false)
	input, err := parseSessionQuestion(raw)
	if err != nil {
		return nil, err
	}
	q := scope.request
	digest := sha256.Sum256([]byte(strings.Join([]string{scope.store.owner, q.WorkspaceID, q.ConversationID, q.TurnID, sourceID}, "\x00")))
	id := "question-" + hex.EncodeToString(digest[:16])
	interaction := scope.waitOwner + "-" + hex.EncodeToString(digest[:16])
	// 即使 acquire 响应丢失也可能已持有屏障；始终以同一身份尝试释放。
	defer func() {
		resultErr = errors.Join(resultErr, scope.releaseQuestionInteraction(ctx, interaction))
	}()
	if err = scope.authorizeQuestion(ctx, interaction, "acquire"); err != nil {
		return nil, err
	}
	question, err := scope.store.CreateQuestion(ctx, uq.CreateRequest{QuestionID: id, IdempotencyKey: "question-create:" + id, SourceCallID: sourceID, WorkspaceID: q.WorkspaceID, ConversationID: q.ConversationID, TurnID: q.TurnID, Message: input.Message, Schema: input.Schema, WaitOwnerInstance: scope.waitOwner})
	if err != nil {
		return nil, err
	}
	returned := false
	defer func() {
		if !returned {
			scope.interruptQuestion(ctx, id)
		}
	}()
	question, err = scope.waitQuestion(ctx, question, interaction)
	if err != nil {
		return nil, err
	}
	question, err = scope.finishQuestion(ctx, question)
	if err != nil {
		return nil, err
	}
	returned = true
	return sessiontools.QuestionResult(question)
}

// releaseQuestionInteraction 有界清理本次屏障；无法确认释放时终止 Turn，避免永久阻塞。
func (scope *localSessionTools) releaseQuestionInteraction(ctx context.Context, interaction string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	err := authorizeSessionInteraction(ctx, scope.authorization, native.SessionToolAuthorization{ToolName: native.SessionToolAskUser, InteractionID: interaction, Phase: "release"})
	if err != nil {
		scope.failInteractionRelease(ctx)
	}
	return err
}

func (scope *localSessionTools) finishQuestion(ctx context.Context, question uq.Question) (uq.Question, error) {
	if question.WaitState == uq.WaitReturned {
		return question, nil
	}
	return scope.store.MarkQuestionReturned(ctx, question.WorkspaceID, question.ConversationID, uq.ReturnRequest{QuestionID: question.ID, WaitOwnerInstance: scope.waitOwner})
}

func (scope *localSessionTools) authorizeQuestion(ctx context.Context, interaction, phase string) error {
	if _, err := scope.currentTurn(ctx, true); err != nil {
		return err
	}
	if err := authorizeSessionInteraction(ctx, scope.authorization, native.SessionToolAuthorization{ToolName: native.SessionToolAskUser, InteractionID: interaction, Phase: phase}); err != nil {
		return err
	}
	_, err := scope.currentTurn(ctx, true)
	return err
}

func (scope *localSessionTools) waitQuestion(ctx context.Context, question uq.Question, interaction string) (uq.Question, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	heartbeat := time.Now().Add(5 * time.Second)
	for question.State == uq.StatePending && question.WaitState != uq.WaitInterrupted {
		select {
		case <-ctx.Done():
			return question, ctx.Err()
		case <-ticker.C:
		}
		if err := scope.authorizeQuestion(ctx, interaction, "check"); err != nil {
			return question, err
		}
		var err error
		if time.Now().After(heartbeat) {
			_, err = scope.store.HeartbeatQuestion(ctx, question.WorkspaceID, question.ConversationID, uq.HeartbeatRequest{QuestionID: question.ID, WaitOwnerInstance: scope.waitOwner})
			if err != nil {
				return question, err
			}
			heartbeat = time.Now().Add(5 * time.Second)
		}
		question, err = scope.store.GetQuestion(ctx, question.WorkspaceID, question.ConversationID, question.ID)
		if err != nil {
			return question, err
		}
	}
	if question.WaitState == uq.WaitInterrupted {
		return question, ErrConflict
	}
	return question, nil
}

func (scope *localSessionTools) interruptQuestion(ctx context.Context, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	q := scope.request
	_, _ = scope.store.InterruptQuestion(ctx, q.WorkspaceID, q.ConversationID, uq.InterruptRequest{QuestionID: id, WaitOwnerInstance: scope.waitOwner, Reason: "question waiter ended before return"})
}
