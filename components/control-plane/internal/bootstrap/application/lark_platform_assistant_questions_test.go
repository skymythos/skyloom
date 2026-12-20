package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	questions "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

// 仅替换持久问题存储边界；真实 Application、Backend 投影、表单校验与控制分发均被执行。
type nativeQuestionRepository struct {
	*chattest.MemoryRepository
	question  questions.Question
	responses int
}

func (r *nativeQuestionRepository) ListUserQuestions(_ context.Context, user, workspace, conversationID string) ([]questions.Question, error) {
	q := r.question
	if q.UserID != user || q.WorkspaceID != workspace || q.ConversationID != conversationID {
		return nil, workspaceagent.ErrForbidden
	}
	return []questions.Question{q}, nil
}
func (r *nativeQuestionRepository) GetUserQuestion(ctx context.Context, user, workspace, conversationID, id string) (questions.Question, error) {
	list, err := r.ListUserQuestions(ctx, user, workspace, conversationID)
	if err != nil {
		return questions.Question{}, err
	}
	if len(list) != 1 || list[0].ID != id {
		return questions.Question{}, workspaceagent.ErrNotFound
	}
	return list[0], nil
}
func (r *nativeQuestionRepository) RespondUserQuestion(ctx context.Context, user, workspace, conversationID string, request questions.RespondRequest) (questions.Question, error) {
	q, err := r.GetUserQuestion(ctx, user, workspace, conversationID, request.QuestionID)
	if err != nil {
		return q, err
	}
	if q.Revision != request.ExpectedRevision || q.State != questions.StatePending {
		return q, workspaceagent.ErrConflict
	}
	r.responses++
	q.State = questions.StateDeclined
	if request.Action == questions.ActionAccept {
		q.State = questions.StateAnswered
		q.Answers = append(json.RawMessage(nil), request.Answers...)
	}
	q.Revision++
	r.question = q
	return q, nil
}
func (r *nativeQuestionRepository) DeliverUserQuestion(context.Context, string, string, string, questions.DeliverRequest) (questions.Question, error) {
	return questions.Question{}, workspaceagent.ErrConflict
}

func nativeAssistantWithQuestion(t *testing.T) (*larkPlatformBackend, iam.Principal, botchannel.Result, *nativeQuestionRepository) {
	t.Helper()
	backend, p, models, _ := nativeAssistantBackend(t)
	repository := &nativeQuestionRepository{MemoryRepository: models.repository}
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(stubPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(service, contexts, models)
	if err != nil {
		t.Fatal(err)
	}
	if err = app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatal(err)
	}
	if err = app.SetConversationWorkspace(stubConversationWorkspace{}); err != nil {
		t.Fatal(err)
	}
	backend.WorkspaceAgent = app
	accepted, err := backend.Process(t.Context(), botchannel.Actor{UserID: p.SubjectID}, botchannel.Session{UserID: p.SubjectID}, botchannel.Input{Text: "修改个人指令", IdempotencyKey: "native-question-turn"})
	if err != nil {
		t.Fatal(err)
	}
	repository.question = questions.Question{ID: "native-confirmation", UserID: p.SubjectID, WorkspaceID: accepted.Session.WorkspaceID, ConversationID: accepted.Session.ConversationID, TurnID: accepted.Execution.ID, Message: "确认修改个人指令？", Schema: json.RawMessage(`{"type":"object","properties":{"decision":{"type":"string","enum":["confirm","cancel"]}},"required":["decision"],"additionalProperties":false}`), State: questions.StatePending, WaitState: questions.WaitWaiting, Revision: 3}
	return backend, p, accepted, repository
}

func TestNativeAssistantQuestionsProjectRefreshAndAcceptThroughOriginalControl(t *testing.T) {
	t.Parallel()
	backend, p, accepted, repository := nativeAssistantWithQuestion(t)
	actor := botchannel.Actor{UserID: p.SubjectID}
	if accepted.Session.Mode != larkModeAssistant {
		t.Fatalf("mode=%s", accepted.Session.Mode)
	}
	for _, execution := range []*botchannel.Execution{nil, accepted.Execution} {
		views, err := backend.ProjectConversation(t.Context(), actor, accepted.Session, execution)
		if err != nil || len(views.Questions) != 1 || views.Questions[0].ID != repository.question.ID || views.Questions[0].Revision != 3 || !views.Questions[0].CanDecline {
			t.Fatalf("views=%#v error=%v", views, err)
		}
	}
	result, err := backend.ProcessControl(t.Context(), actor, accepted.Session, botchannel.ControlInput{Action: "question_answer", QuestionID: repository.question.ID, QuestionRevision: 3, Answers: json.RawMessage(`{"decision":"confirm"}`), IdempotencyKey: "native-human-confirmation", Execution: accepted.Execution})
	if err != nil || repository.responses != 1 || repository.question.State != questions.StateAnswered || len(result.QuestionUpdates) != 1 || result.QuestionUpdates[0].State != questions.StateAnswered || result.Session.ConversationID != accepted.Session.ConversationID {
		t.Fatalf("result=%#v question=%#v error=%v", result, repository.question, err)
	}
}

func TestNativeAssistantQuestionsKeepRevisionSchemaAndExecutionFences(t *testing.T) {
	t.Parallel()
	backend, p, accepted, repository := nativeAssistantWithQuestion(t)
	actor := botchannel.Actor{UserID: p.SubjectID}
	input := botchannel.ControlInput{Action: "question_answer", QuestionID: repository.question.ID, QuestionRevision: 2, Answers: json.RawMessage(`{"decision":"confirm"}`), IdempotencyKey: "stale-native-confirmation", Execution: accepted.Execution}
	if _, err := backend.ProcessControl(t.Context(), actor, accepted.Session, input); !errors.Is(err, conversation.ErrConflict) || repository.responses != 0 {
		t.Fatalf("stale answer error=%v", err)
	}
	input.QuestionRevision = 3
	input.Answers = json.RawMessage(`{"decision":"model-approved"}`)
	if _, err := backend.ProcessControl(t.Context(), actor, accepted.Session, input); err == nil || repository.responses != 0 {
		t.Fatalf("invalid answer error=%v", err)
	}
	input.Answers = json.RawMessage(`{"decision":"confirm"}`)
	other := *accepted.Execution
	other.ConversationID = "foreign-conversation"
	input.Execution = &other
	if _, err := backend.ProcessControl(t.Context(), actor, accepted.Session, input); !errors.Is(err, conversation.ErrConflict) || repository.responses != 0 {
		t.Fatalf("foreign execution error=%v", err)
	}
	input.Execution = accepted.Execution
	input.Action = "question_decline"
	input.Answers = nil
	result, err := backend.ProcessControl(t.Context(), actor, accepted.Session, input)
	if err != nil || repository.responses != 1 || repository.question.State != questions.StateDeclined || len(result.QuestionUpdates) != 1 || result.QuestionUpdates[0].CanDecline {
		t.Fatalf("decline=%#v error=%v", result, err)
	}
}
