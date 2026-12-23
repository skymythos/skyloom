package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentsession/port"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/google/uuid"
)

// QuestionStore is the owning conversation database, not the ACP process log.
type QuestionStore interface {
	CreateQuestion(context.Context, uq.CreateRequest) (uq.Question, error)
	GetQuestion(context.Context, string, string, string) (uq.Question, error)
	MarkQuestionReturned(context.Context, string, string, uq.ReturnRequest) (uq.Question, error)
	InterruptQuestion(context.Context, string, string, uq.InterruptRequest) (uq.Question, error)
	HeartbeatQuestion(context.Context, string, string, uq.HeartbeatRequest) (uq.Question, error)
}

func newQuestionNamespace() string { return uuid.NewString() }
func (rt *runtime) question(ctx context.Context, request port.Question) (port.Answer, error) {
	rt.activeMu.Lock()
	at := rt.current
	rt.activeMu.Unlock()
	if at == nil || at.ctx == nil {
		return port.Answer{State: "interrupted"}, nil
	}
	// 没有活跃业务等待时回复协议取消，而不是返回传输错误。
	select {
	case <-at.ctx.Done():
		return port.Answer{State: "interrupted"}, nil
	default:
	}
	q, err := rt.createQuestion(at, request)
	if err != nil {
		return port.Answer{}, port.ErrQuestionUnavailable
	}
	if q.State == uq.StateAnswered && q.WaitState == uq.WaitReturned && q.DeliveryState == uq.DeliveryAccepted {
		if at.ctx.Err() != nil {
			return port.Answer{}, at.ctx.Err()
		}
		return questionExtensionResult(q)
	}
	return rt.waitQuestion(ctx, at.ctx, q)
}

// createQuestion 使用本轮业务生命周期；协议请求只控制等待，不接管问题的归属。
func (rt *runtime) createQuestion(at *activeTurn, request port.Question) (uq.Question, error) {
	id := "question-" + uuid.NewSHA1(uuid.NameSpaceOID, []byte(rt.questionNamespace+"/"+at.id+"/"+string(request.CallID))).String()
	return rt.questions.CreateQuestion(at.ctx, uq.CreateRequest{QuestionID: id, IdempotencyKey: id, SourceCallID: request.ToolCallID, WorkspaceID: rt.workspaceID, ConversationID: rt.conversationID, TurnID: at.id, MemberID: rt.memberID, Message: request.Message, Schema: request.Schema, WaitOwnerInstance: rt.questionNamespace})
}

func (rt *runtime) waitQuestion(ctx, turnCtx context.Context, q uq.Question) (port.Answer, error) {
	returned := false
	defer func() {
		if !returned {
			rt.interruptQuestion(turnCtx, q)
		}
	}()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	for {
		if ctx.Err() != nil {
			return port.Answer{}, ctx.Err()
		}
		if q.WaitState == uq.WaitInterrupted {
			return port.Answer{}, errors.New("用户提问的原等待已中断")
		}
		if q.State != uq.StatePending {
			if err := rt.returnQuestion(turnCtx, q); err != nil {
				return port.Answer{}, err
			}
			returned = true
			return questionExtensionResult(q)
		}
		var err error
		q, err = rt.pollQuestion(ctx, turnCtx, q, heartbeat.C, ticker.C)
		if err != nil {
			return port.Answer{}, err
		}
	}
}

func (rt *runtime) returnQuestion(ctx context.Context, q uq.Question) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, err := rt.questions.MarkQuestionReturned(ctx, q.WorkspaceID, q.ConversationID, uq.ReturnRequest{QuestionID: q.ID, WaitOwnerInstance: rt.questionNamespace})
	return err
}

func (rt *runtime) pollQuestion(ctx, turnCtx context.Context, q uq.Question, heartbeat, tick <-chan time.Time) (uq.Question, error) {
	select {
	case <-ctx.Done():
		return q, ctx.Err()
	case <-turnCtx.Done():
		return q, turnCtx.Err()
	case <-rt.exited:
		return q, errors.New("ACP process exited")
	case <-heartbeat:
		_, err := rt.questions.HeartbeatQuestion(turnCtx, q.WorkspaceID, q.ConversationID, uq.HeartbeatRequest{QuestionID: q.ID, WaitOwnerInstance: rt.questionNamespace})
		return q, err
	case <-tick:
		return rt.questions.GetQuestion(turnCtx, q.WorkspaceID, q.ConversationID, q.ID)
	}
}
func (rt *runtime) interruptQuestion(ctx context.Context, q uq.Question) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, _ = rt.questions.InterruptQuestion(cleanup, q.WorkspaceID, q.ConversationID, uq.InterruptRequest{QuestionID: q.ID, WaitOwnerInstance: rt.questionNamespace, Reason: "acp_interrupted"})
}

func questionExtensionResult(q uq.Question) (port.Answer, error) {
	result := port.Answer{QuestionID: q.ID, State: q.State}
	if q.State == uq.StateAnswered && json.Unmarshal(q.Answers, &result.Content) != nil {
		return port.Answer{}, errors.New("invalid saved answer")
	}
	return result, nil
}
