package workspaceagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

const NativeAskUserTool = sessiontools.AskUserToolName

type localUserQuestionStore interface {
	CreateUserQuestion(context.Context, string, userquestionv1.CreateRequest) (userquestionv1.Question, error)
	ListUserQuestions(context.Context, string, string, string) ([]userquestionv1.Question, error)
	GetUserQuestion(context.Context, string, string, string, string) (userquestionv1.Question, error)
	ReturnUserQuestion(context.Context, string, string, string, userquestionv1.ReturnRequest) (userquestionv1.Question, error)
	InterruptUserQuestion(context.Context, string, string, string, userquestionv1.InterruptRequest) (userquestionv1.Question, error)
	HeartbeatUserQuestion(context.Context, string, string, string, userquestionv1.HeartbeatRequest) (userquestionv1.Question, error)
}

func structuredAskUserToolDefinition() agentruntime.RuntimeToolDefinition {
	return agentruntime.RuntimeToolDefinition{
		Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_ask_user", Version: "v1",
		Description:  sessiontools.AskUserDescription,
		InputSchema:  json.RawMessage(sessiontools.AskUserInputSchema),
		OutputSchema: json.RawMessage(sessiontools.AskUserOutputSchema),
		Timeout:      time.Hour, MaxOutputBytes: 64 << 10, Interaction: agentruntime.RuntimeInteractionUserQuestion,
	}
}

type localQuestionWaiter struct {
	store                                                  localUserQuestionStore
	userID, workspaceID, conversationID, turnID, waitOwner string
	authorize                                              func(context.Context) error
}

func newLocalAskUserTool(store localUserQuestionStore, userID, conversationID, turnID, waitOwner string, authorize func(context.Context) error) ([]agentruntime.RuntimeTool, error) {
	waiter := localQuestionWaiter{store: store, userID: userID, conversationID: conversationID, turnID: turnID, waitOwner: waitOwner, authorize: authorize}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{structuredAskUserToolDefinition()}, agentruntime.RuntimeToolExecutorFunc(waiter.execute))
}

func (w localQuestionWaiter) execute(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
	if w.store == nil || strings.TrimSpace(call.SourceCallID) == "" {
		return nil, agentruntime.ErrRuntimeToolInvocation
	}
	w.workspaceID = call.WorkspaceID
	question, err := w.create(ctx, call)
	if err != nil {
		return nil, err
	}
	returned := false
	defer func() {
		if !returned {
			w.interrupt(ctx, question.ID)
		}
	}()
	question, err = w.wait(ctx, question)
	if err != nil {
		return nil, err
	}
	// 已交付答案由 Store 在同轮精确匹配后复用；新调用不接管旧等待身份。
	if question.WaitState != userquestionv1.WaitReturned {
		question, err = w.store.ReturnUserQuestion(ctx, w.userID, w.workspaceID, w.conversationID, userquestionv1.ReturnRequest{QuestionID: question.ID, WaitOwnerInstance: w.waitOwner})
		if err != nil {
			return nil, err
		}
	}
	returned = true
	return localQuestionResult(question)
}

func (w localQuestionWaiter) create(ctx context.Context, call agentruntime.RuntimeToolCall) (userquestionv1.Question, error) {
	var input struct {
		Message string
		Schema  json.RawMessage
	}
	if json.Unmarshal(call.Arguments, &input) != nil || userquestionv1.ValidateSchema(input.Schema) != nil {
		return userquestionv1.Question{}, ErrInvalid
	}
	digest := sha256.Sum256([]byte(strings.Join([]string{w.userID, w.workspaceID, w.conversationID, w.turnID, call.SourceCallID}, "\x00")))
	questionID := "question-" + hex.EncodeToString(digest[:16])
	return w.store.CreateUserQuestion(ctx, w.userID, userquestionv1.CreateRequest{
		QuestionID: questionID, IdempotencyKey: "question-create:" + questionID, SourceCallID: call.SourceCallID,
		WorkspaceID: w.workspaceID, ConversationID: w.conversationID, TurnID: w.turnID,
		Message: input.Message, Schema: input.Schema, WaitOwnerInstance: w.waitOwner,
	})
}

func (w localQuestionWaiter) interrupt(ctx context.Context, questionID string) {
	// 等待取消后仍须完成存储清理，保留调用上下文并限制清理时间。
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	_, _ = w.store.InterruptUserQuestion(ctx, w.userID, w.workspaceID, w.conversationID, userquestionv1.InterruptRequest{QuestionID: questionID, WaitOwnerInstance: w.waitOwner, Reason: "question waiter ended before return"})
}

func (w localQuestionWaiter) wait(ctx context.Context, question userquestionv1.Question) (userquestionv1.Question, error) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	heartbeat := time.Now().Add(5 * time.Second)
	for question.State == userquestionv1.StatePending && question.WaitState != userquestionv1.WaitInterrupted {
		select {
		case <-ctx.Done():
			return question, ctx.Err()
		case <-ticker.C:
		}
		var err error
		question, heartbeat, err = w.refresh(ctx, question.ID, heartbeat)
		if err != nil {
			return question, err
		}
	}
	if question.WaitState == userquestionv1.WaitInterrupted {
		return question, agentruntime.ErrRuntimeToolInvocation
	}
	return question, nil
}

func (w localQuestionWaiter) refresh(ctx context.Context, questionID string, heartbeat time.Time) (userquestionv1.Question, time.Time, error) {
	if w.authorize != nil {
		if err := w.authorize(ctx); err != nil {
			return userquestionv1.Question{}, heartbeat, err
		}
	}
	if time.Now().After(heartbeat) {
		_, err := w.store.HeartbeatUserQuestion(ctx, w.userID, w.workspaceID, w.conversationID, userquestionv1.HeartbeatRequest{QuestionID: questionID, WaitOwnerInstance: w.waitOwner})
		if err != nil {
			return userquestionv1.Question{}, heartbeat, err
		}
		heartbeat = time.Now().Add(5 * time.Second)
	}
	question, err := w.store.GetUserQuestion(ctx, w.userID, w.workspaceID, w.conversationID, questionID)
	return question, heartbeat, err
}

func localQuestionResult(question userquestionv1.Question) (json.RawMessage, error) {
	return sessiontools.QuestionResult(question)
}

// ConfirmRuntimeOperation 将写入绑定到当前轮次的持久确认卡和明确选择。
func ConfirmRuntimeOperation(ctx context.Context, ask agentruntime.RuntimeTool, call agentruntime.RuntimeToolCall, sourceID, summary string) (bool, error) {
	args, err := json.Marshal(map[string]any{"message": "请确认以下操作，确认前不会执行。\n\n" + summary,
		"schema": map[string]any{"type": "object", "required": []string{"decision"}, "properties": map[string]any{"decision": map[string]any{"type": "string", "title": "执行此操作", "enum": []string{"confirm", "cancel"}}}, "additionalProperties": false}})
	if err != nil {
		return false, err
	}
	call.Name, call.Arguments = agentruntime.NativeAskUserTool, args
	call.SourceCallID = sourceID
	output, err := ask.Execute(ctx, call)
	if err != nil {
		return false, err
	}
	var result struct {
		Action  string `json:"action"`
		Answers struct {
			Decision string `json:"decision"`
		} `json:"answers"`
	}
	if json.Unmarshal(output, &result) != nil {
		return false, ErrInvalid
	}
	return result.Action == "accept" && result.Answers.Decision == "confirm", nil
}
