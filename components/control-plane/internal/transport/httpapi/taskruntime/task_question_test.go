package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
)

type taskQuestionStub struct {
	calls int
	input taskcontract.TaskQuestionResponse
	err   error
}

func (s *taskQuestionStub) ListTaskQuestions(_ context.Context, ws, task string) ([]uq.Question, error) {
	s.calls++
	if ws != "w" || task != "task" {
		return nil, taskcontract.ErrTaskNotFound
	}
	return []uq.Question{{ID: "q", WorkspaceID: ws, TaskScope: &uq.TaskScope{TaskID: task, WorkNodeID: "code", Attempt: 2, ExecutionGeneration: 3}}}, s.err
}
func (s *taskQuestionStub) RespondTaskQuestion(_ context.Context, input taskcontract.TaskQuestionResponse) (uq.Question, error) {
	s.calls++
	s.input = input
	return uq.Question{ID: input.QuestionID, State: uq.StateAnswered, WaitState: uq.WaitWaiting, DeliveryState: uq.DeliveryPending}, s.err
}

const answerTaskJSON = `{"workspaceId":"w","taskId":"task","questionId":"q","workNodeId":"code","attempt":2,"expectedExecutionGeneration":3,"expectedRevision":4,"action":"accept","answers":{"choice":"recent"}}`

func TestTaskQuestionHTTPBindsPrincipalAttemptAndAnswerWithoutChatSend(t *testing.T) {
	service := &taskQuestionStub{}
	handler := New(Services{Tasks: taskcontract.Application{UserQuestions: service}})
	req := authenticatedRequest(http.MethodPost, "/api/v1/task/question-respond", []byte(answerTaskJSON))
	req.Header.Set("Idempotency-Key", "answer-once")
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != 200 || service.input.RequestedByUserID != "user-1" || service.input.Attempt != 2 || service.input.ExpectedExecutionGeneration != 3 || service.input.ExpectedRevision != 4 || service.input.IdempotencyKey != "answer-once" || string(service.input.Answers) != `{"choice":"recent"}` {
		t.Fatalf("response=%d %s input=%#v", res.Code, res.Body.String(), service.input)
	}
	if !strings.Contains(res.Body.String(), `"deliveryState":"pending"`) {
		t.Fatal("answer persistence was presented as consumed")
	}
	res = httptest.NewRecorder()
	handler.ServeHTTP(res, authenticatedRequest(http.MethodGet, "/api/v1/task/question-list?workspaceId=w&taskId=task", nil))
	if res.Code != 200 || !json.Valid(res.Body.Bytes()) || !strings.Contains(res.Body.String(), `"workNodeId":"code"`) {
		t.Fatalf("list=%d %s", res.Code, res.Body.String())
	}
}

func TestTaskQuestionHTTPRejectsUnscopedOrUnauthorizedAnswersBeforeSideEffects(t *testing.T) {
	for _, tc := range []struct {
		name, body         string
		authenticated, key bool
		want               int
	}{
		{"no identity", answerTaskJSON, false, true, 401},
		{"foreign workspace", strings.Replace(answerTaskJSON, `"workspaceId":"w"`, `"workspaceId":"foreign"`, 1), true, true, 403},
		{"missing key", answerTaskJSON, true, false, 400},
		{"missing attempt", strings.Replace(answerTaskJSON, `"attempt":2`, `"attempt":0`, 1), true, true, 400},
		{"invalid action", strings.Replace(answerTaskJSON, `"accept"`, `"other"`, 1), true, true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := &taskQuestionStub{}
			handler := New(Services{Tasks: taskcontract.Application{UserQuestions: service}})
			req := authenticatedRequest(http.MethodPost, "/api/v1/task/question-respond", []byte(tc.body))
			if !tc.authenticated {
				req = httptest.NewRequest(http.MethodPost, "/api/v1/task/question-respond", strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
			}
			if tc.key {
				req.Header.Set("Idempotency-Key", "once")
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != tc.want || service.calls != 0 {
				t.Fatalf("status=%d calls=%d body=%s", res.Code, service.calls, res.Body.String())
			}
		})
	}
}

func TestTaskQuestionHTTPKeepsConflictMissingAndUnavailableDistinct(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{{runnerport.ErrQuestionConflict, 409}, {runnerport.ErrQuestionNotFound, 404}, {uq.ErrInvalid, 400}, {errors.New("runner offline"), 500}} {
		service := &taskQuestionStub{err: tc.err}
		h := New(Services{Tasks: taskcontract.Application{UserQuestions: service}})
		req := authenticatedRequest(http.MethodPost, "/api/v1/task/question-respond", []byte(answerTaskJSON))
		req.Header.Set("Idempotency-Key", "once")
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != tc.want {
			t.Fatalf("%v: status=%d %s", tc.err, res.Code, res.Body.String())
		}
	}
	service := &taskQuestionStub{err: errors.New("offline")}
	res := httptest.NewRecorder()
	New(Services{Tasks: taskcontract.Application{UserQuestions: service}}).ServeHTTP(res, authenticatedRequest(http.MethodGet, "/api/v1/task/question-list?workspaceId=w&taskId=task", nil))
	if res.Code != 500 {
		t.Fatalf("unavailable converted into empty success: %d", res.Code)
	}
}
