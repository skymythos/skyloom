package application

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// listPlatformUserQuestions 投影指定平台执行中的全部持久问题，包括终态问题，
// 以便重新投影时关闭旧卡片操作。ID、Revision、Schema 和 MemberID 保持原值。
func listPlatformUserQuestions(ctx context.Context, runtime larkQuestionRuntime, principal iam.Principal, execution botchannel.Execution) ([]questions.Question, error) {
	if runtime == nil || principal.SubjectID == "" || execution.Kind != "workspace-turn" || execution.ID == "" || execution.WorkspaceID == "" || execution.ConversationID == "" {
		return nil, conversation.ErrInvalid
	}
	items, err := runtime.ListUserQuestions(ctx, principal, execution.WorkspaceID, execution.ConversationID)
	if err != nil {
		return nil, larkActionError(err)
	}
	selected := make([]questions.Question, 0, len(items))
	for _, question := range items {
		if platformQuestionForTurn(question, execution.ID) {
			selected = append(selected, question)
		}
	}
	sort.Slice(selected, func(i, j int) bool {
		if selected[i].CreatedAt.Equal(selected[j].CreatedAt) {
			return selected[i].ID < selected[j].ID
		}
		return selected[i].CreatedAt.Before(selected[j].CreatedAt)
	})
	return selected, nil
}

// respondPlatformUserQuestion 按 QuestionID 和版本提交结构化答案。等待实例已
// 中断时，领域 API 将结果送入一个新的 Turn；原工具调用不会被重放。
func respondPlatformUserQuestion(ctx context.Context, runtime larkQuestionRuntime, principal iam.Principal, execution botchannel.Execution, questionID string, expectedRevision uint64, action string, rawAnswers json.RawMessage, idempotencyKey string) (questions.Question, error) {
	questionID, idempotencyKey = strings.TrimSpace(questionID), strings.TrimSpace(idempotencyKey)
	if runtime == nil || principal.SubjectID == "" || execution.Kind != "workspace-turn" || execution.ID == "" || execution.WorkspaceID == "" || execution.ConversationID == "" || questionID == "" || expectedRevision == 0 || idempotencyKey == "" {
		return questions.Question{}, conversation.ErrInvalid
	}
	if action != questions.ActionAccept && action != questions.ActionDecline {
		return questions.Question{}, conversation.ErrInvalid
	}
	items, err := runtime.ListUserQuestions(ctx, principal, execution.WorkspaceID, execution.ConversationID)
	if err != nil {
		return questions.Question{}, larkActionError(err)
	}
	var question questions.Question
	for _, item := range items {
		if item.ID == questionID && platformQuestionForTurn(item, execution.ID) {
			question = item
			break
		}
	}
	if question.ID == "" {
		return questions.Question{}, conversation.ErrNotFound
	}
	if question.State == questions.StatePending && question.Revision != expectedRevision {
		return questions.Question{}, conversation.ErrConflict
	}
	var answers json.RawMessage
	if action == questions.ActionAccept {
		answers, err = conversation.NormalizeQuestionAnswers(question.Schema, rawAnswers)
		if err != nil {
			return questions.Question{}, err
		}
	} else if len(rawAnswers) != 0 {
		return questions.Question{}, conversation.ErrInvalid
	}
	question, err = runtime.RespondUserQuestion(ctx, principal, execution.WorkspaceID, execution.ConversationID, questions.RespondRequest{
		QuestionID: question.ID, Action: action, Answers: answers, ExpectedRevision: expectedRevision, IdempotencyKey: idempotencyKey,
	})
	if err != nil {
		return questions.Question{}, larkActionError(err)
	}
	if question.WaitState != questions.WaitInterrupted || question.DeliveryState == questions.DeliveryAccepted {
		return question, nil
	}
	return runtime.DeliverUserQuestion(ctx, principal, workspaceagent.DeliverUserQuestionRequest{
		WorkspaceID: execution.WorkspaceID, ConversationID: execution.ConversationID, QuestionID: question.ID,
		ExpectedRevision: question.Revision, IdempotencyKey: idempotencyKey + ":deliver",
	})
}

func platformQuestionForTurn(question questions.Question, turnID string) bool {
	return question.TurnID == turnID || question.ParentTurnID == turnID
}
