package taskruntime

import (
	"encoding/json"
	"net/http"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func (h *Handler) listUserQuestions(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "conversationId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok || !h.requireChat(w, r) {
		return
	}
	service, ok := h.services.Chat.(chatUserQuestionService)
	if !ok {
		unavailable(w, r, "chat.questions_unavailable", "Agent questions are unavailable.")
		return
	}
	questions, err := service.ListUserQuestions(r.Context(), principal, values.String("workspaceId"), values.String("conversationId"))
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, questions)
}

type userQuestionCommand struct {
	WorkspaceID      string          `json:"workspaceId"`
	ConversationID   string          `json:"conversationId"`
	QuestionID       string          `json:"questionId"`
	Action           string          `json:"action,omitempty"`
	Answers          json.RawMessage `json:"answers,omitempty"`
	ExpectedRevision uint64          `json:"expectedRevision"`
}

func (h *Handler) respondUserQuestion(w http.ResponseWriter, r *http.Request) {
	var input userQuestionCommand
	if !body(w, r, &input) {
		return
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	service := h.services.OwnerQuestions
	if service == nil {
		chatService, ok := h.services.Chat.(chatUserQuestionService)
		if !ok {
			unavailable(w, r, "chat.questions_unavailable", "Agent questions are unavailable.")
			return
		}
		service = chatService
	}
	question, err := service.RespondUserQuestion(r.Context(), principal, input.WorkspaceID, input.ConversationID, userquestionv1.RespondRequest{
		QuestionID: input.QuestionID, Action: input.Action, Answers: input.Answers,
		ExpectedRevision: input.ExpectedRevision, IdempotencyKey: key,
	})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.OK(w, r, question)
}

func (h *Handler) deliverUserQuestion(w http.ResponseWriter, r *http.Request) {
	var input userQuestionCommand
	if !body(w, r, &input) {
		return
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok || !h.requireChat(w, r) {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	service, ok := h.services.Chat.(chatUserQuestionService)
	if !ok {
		unavailable(w, r, "chat.questions_unavailable", "Agent questions are unavailable.")
		return
	}
	question, err := service.DeliverUserQuestion(r.Context(), principal, workspaceagent.DeliverUserQuestionRequest{
		WorkspaceID: input.WorkspaceID, ConversationID: input.ConversationID, QuestionID: input.QuestionID,
		ExpectedRevision: input.ExpectedRevision, IdempotencyKey: key,
	})
	if err != nil {
		chatFailure(w, r, err)
		return
	}
	response.Accepted(w, r, question)
}
