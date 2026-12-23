package taskruntime

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

func (h *Handler) listTaskQuestions(w http.ResponseWriter, r *http.Request) {
	values, ok := h.taskQuery(w, r)
	if !ok {
		return
	}
	if h.services.Tasks.UserQuestions == nil {
		unavailable(w, r, "task.questions_unavailable", "任务提问暂不可用。")
		return
	}
	questions, err := h.services.Tasks.UserQuestions.ListTaskQuestions(r.Context(), values.String("workspaceId"), values.String("taskId"))
	if err != nil {
		taskReadFailure(w, r, err, "task.questions_read_failed", "无法读取任务提问。")
		return
	}
	if questions == nil {
		questions = []uq.Question{}
	}
	response.OK(w, r, questions)
}

func (h *Handler) respondTaskQuestion(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkspaceID                 string          `json:"workspaceId"`
		TaskID                      string          `json:"taskId"`
		QuestionID                  string          `json:"questionId"`
		Action                      string          `json:"action"`
		Answers                     json.RawMessage `json:"answers,omitempty"`
		ExpectedRevision            uint64          `json:"expectedRevision"`
		WorkNodeID                  string          `json:"workNodeId"`
		Attempt                     uint32          `json:"attempt"`
		ExpectedExecutionGeneration uint64          `json:"expectedExecutionGeneration"`
	}
	if !body(w, r, &input) {
		return
	}
	if strings.TrimSpace(input.WorkspaceID) == "" || strings.TrimSpace(input.TaskID) == "" || strings.TrimSpace(input.WorkNodeID) == "" || input.Attempt == 0 || input.ExpectedExecutionGeneration == 0 {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, input.WorkspaceID)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	command := uq.RespondRequest{QuestionID: input.QuestionID, Action: input.Action, Answers: input.Answers, ExpectedRevision: input.ExpectedRevision, IdempotencyKey: key}
	if uq.ValidateRespond(command) != nil {
		invalid(w, r)
		return
	}
	if h.services.Tasks.UserQuestions == nil {
		unavailable(w, r, "task.questions_unavailable", "任务提问暂不可用。")
		return
	}
	question, err := h.services.Tasks.UserQuestions.RespondTaskQuestion(r.Context(), taskcontract.TaskQuestionResponse{WorkspaceID: input.WorkspaceID, TaskID: input.TaskID, WorkNodeID: input.WorkNodeID, Attempt: input.Attempt, ExpectedExecutionGeneration: input.ExpectedExecutionGeneration, RequestedByUserID: principal.SubjectID, RespondRequest: command})
	if errors.Is(err, uq.ErrInvalid) || errors.Is(err, runnerport.ErrInvalidRequest) {
		invalid(w, r)
		return
	}
	if errors.Is(err, runnerport.ErrQuestionConflict) {
		fail(w, r, http.StatusConflict, "task.question_conflict", "问题或执行状态已变化，请刷新后查看。")
		return
	}
	if errors.Is(err, runnerport.ErrQuestionNotFound) {
		fail(w, r, http.StatusNotFound, "task.question_not_found", "任务问题不存在。")
		return
	}
	if err != nil {
		taskOperationFailure(w, r, err)
		return
	}
	response.OK(w, r, question)
}
