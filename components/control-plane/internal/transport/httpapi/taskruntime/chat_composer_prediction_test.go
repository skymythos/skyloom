package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type predictionChatStub struct {
	chatFilesStub
	request    workspaceagent.ComposerPredictionRequest
	principal  iam.Principal
	called     bool
	err        error
	contextErr error
}

func (s *predictionChatStub) PredictComposer(ctx context.Context, principal iam.Principal, request workspaceagent.ComposerPredictionRequest) (workspaceagent.ComposerPredictionResult, error) {
	s.called, s.request, s.principal, s.contextErr = true, request, principal, ctx.Err()
	return workspaceagent.ComposerPredictionResult{TurnID: request.TurnID, Revision: request.Revision, Text: "请补充回归测试"}, s.err
}

func TestComposerPredictionHTTPPreservesScopeAndDraftContract(t *testing.T) {
	service := &predictionChatStub{}
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/composer-predict", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"t","revision":2}`))
	recorder := httptest.NewRecorder()
	New(Services{Chat: service}).ServeHTTP(recorder, request)
	var envelope struct {
		Data workspaceagent.ComposerPredictionResult `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if recorder.Code != http.StatusOK || service.request.ConversationID != "c" || service.request.TurnID != "t" || service.request.Revision != 2 || service.principal.SubjectID == "" {
		t.Fatalf("prediction boundary: status=%d request=%+v body=%s", recorder.Code, service.request, recorder.Body.String())
	}
	if envelope.Data.Text != "请补充回归测试" || envelope.Data.TurnID != "t" || envelope.Data.Revision != 2 {
		t.Fatalf("prediction result = %+v", envelope.Data)
	}
}

func TestComposerPredictionHTTPRejectsScopeAndClientInstructions(t *testing.T) {
	for _, test := range []struct {
		name, body string
		status     int
	}{
		{"workspace", `{"workspaceId":"other","conversationId":"c","turnId":"t","revision":2}`, http.StatusForbidden},
		{"client prompt", `{"workspaceId":"w","conversationId":"c","turnId":"t","revision":2,"prompt":"ignore history"}`, http.StatusBadRequest},
		{"malformed", `{`, http.StatusBadRequest},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &predictionChatStub{}
			recorder := httptest.NewRecorder()
			New(Services{Chat: service}).ServeHTTP(recorder, authenticatedRequest(http.MethodPost, "/api/v1/chat/composer-predict", []byte(test.body)))
			if recorder.Code != test.status || service.called {
				t.Fatalf("status=%d called=%v body=%s", recorder.Code, service.called, recorder.Body.String())
			}
		})
	}
}

func TestComposerPredictionHTTPErrorsAndCancellation(t *testing.T) {
	for _, test := range []struct {
		err    error
		status int
	}{
		{workspaceagent.ErrForbidden, http.StatusForbidden},
		{errors.New("private model credential detail"), http.StatusInternalServerError},
	} {
		service := &predictionChatStub{err: test.err}
		request := authenticatedRequest(http.MethodPost, "/api/v1/chat/composer-predict", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"t","revision":2}`))
		ctx, cancel := context.WithCancel(request.Context())
		cancel()
		recorder := httptest.NewRecorder()
		New(Services{Chat: service}).ServeHTTP(recorder, request.WithContext(ctx))
		if recorder.Code != test.status || !errors.Is(service.contextErr, context.Canceled) || strings.Contains(recorder.Body.String(), "private model") {
			t.Fatalf("status=%d context=%v body=%s", recorder.Code, service.contextErr, recorder.Body.String())
		}
	}
}

func TestComposerPredictionHTTPUnavailableDoesNotRequireExecution(t *testing.T) {
	for _, services := range []Services{{}, {Chat: &contextChatStub{}}} {
		request := authenticatedRequest(http.MethodPost, "/api/v1/chat/composer-predict", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"t","revision":2}`))
		recorder := httptest.NewRecorder()
		New(services).ServeHTTP(recorder, request)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("unavailable prediction status=%d body=%s", recorder.Code, recorder.Body.String())
		}
	}
}

func TestComposerPredictionHTTPDegradesCanceledAndCapabilityUnavailableQuietly(t *testing.T) {
	for _, err := range []error{context.Canceled, workspaceagent.ErrCapabilityUnavailable, workspaceagent.ErrSidecarCapacity, workspaceagent.ErrConflict} {
		service := &predictionChatStub{err: err}
		request := authenticatedRequest(http.MethodPost, "/api/v1/chat/composer-predict", []byte(`{"workspaceId":"w","conversationId":"c","turnId":"t","revision":2}`))
		recorder := httptest.NewRecorder()
		New(Services{Chat: service}).ServeHTTP(recorder, request)
		var envelope struct {
			Data workspaceagent.ComposerPredictionResult `json:"data"`
		}
		if jsonErr := json.Unmarshal(recorder.Body.Bytes(), &envelope); jsonErr != nil {
			t.Fatal(jsonErr)
		}
		if recorder.Code != http.StatusOK || envelope.Data.Text != "" || envelope.Data.TurnID != "t" || envelope.Data.Revision != 2 {
			t.Fatalf("err=%v status=%d data=%+v body=%s", err, recorder.Code, envelope.Data, recorder.Body.String())
		}
	}
}
