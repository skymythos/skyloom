package taskruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestTaskCredentialPreflightReturnsConfigurationGuidance(t *testing.T) {
	required := taskcontract.NewTaskCredentialsRequired("workspace-a", []taskcontract.CredentialRequirement{
		{Kind: "llm", GatewayID: "platform", Model: "deepseek-v4-flash", Message: "请配置个人模型 API Key。"},
		{Kind: "git", Message: "请完成个人 Git 连接授权。"},
	})
	for _, handler := range []func(http.ResponseWriter, *http.Request, error){taskCreateFailure, taskOperationFailure, runtimeRestoreFailure, chatProposalFailure} {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest("POST", "/", nil), fmt.Errorf("sensitive upstream detail: %w", required))
		var envelope struct {
			Code string `json:"code"`
			Info string `json:"info"`
			Data struct {
				Missing           []taskcontract.CredentialRequirement `json:"missing"`
				ConfigurationLink string                               `json:"configurationLink"`
			} `json:"data"`
		}
		if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != http.StatusUnprocessableEntity || envelope.Code != "task.credentials_required" || len(envelope.Data.Missing) != 2 || envelope.Data.ConfigurationLink != "/w/workspace-a/connectors" {
			t.Fatalf("status=%d response=%s", recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "sensitive upstream detail") || envelope.Info != required.Error() {
			t.Fatal("credential diagnostic exposed its wrapped cause")
		}
	}
}

func TestSelectedConnectorCredentialFailuresReturnSafeGuidance(t *testing.T) {
	for _, handler := range []func(http.ResponseWriter, *http.Request, error){taskCreateFailure, taskOperationFailure, runtimeRestoreFailure, chatProposalFailure} {
		recorder := httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(http.MethodPost, "/", nil), fmt.Errorf("private token details: %w", taskcontract.ErrTaskCredentialsRequired))
		if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "task.credentials_required") || strings.Contains(recorder.Body.String(), "private token") {
			t.Fatalf("credential failure status=%d response=%s", recorder.Code, recorder.Body.String())
		}
		recorder = httptest.NewRecorder()
		handler(recorder, httptest.NewRequest(http.MethodPost, "/", nil), errors.New("unexpected failure"))
		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("unexpected failure status=%d, want 500", recorder.Code)
		}
	}
}

type credentialProposalChat struct {
	ChatService
	err       error
	request   workspaceagent.DecideProposalRequest
	principal iam.Principal
}

func (chat *credentialProposalChat) DecideProposal(_ context.Context, principal iam.Principal, request workspaceagent.DecideProposalRequest) (workspaceagent.ActionProposal, error) {
	chat.request, chat.principal = request, principal
	return workspaceagent.ActionProposal{}, chat.err
}

func TestProposalApprovalHTTPReportsCredentialConfigurationBeforeTaskCreation(t *testing.T) {
	chat := &credentialProposalChat{err: taskcontract.NewTaskCredentialsRequired("w", []taskcontract.CredentialRequirement{{Kind: "llm", Message: "请配置个人模型 API Key。"}})}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/proposal-decide", []byte(`{"workspaceId":"w","proposalId":"proposal-a","decision":"approve","expectedRevision":1}`))
	request.Header.Set("Idempotency-Key", "approve-task")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "task.credentials_required") || !strings.Contains(recorder.Body.String(), "/w/w/connectors") {
		t.Fatalf("approval status=%d response=%s", recorder.Code, recorder.Body.String())
	}
	if chat.principal.SubjectID != "user-1" || chat.request.WorkspaceID != "w" || chat.request.ProposalID != "proposal-a" || chat.request.IdempotencyKey != "approve-task" {
		t.Fatalf("approval authority changed: principal=%#v request=%#v", chat.principal, chat.request)
	}
	chat.err = workspaceagent.ErrNotFound
	request = authenticatedRequest(http.MethodPost, "/api/v1/chat/proposal-decide", []byte(`{"workspaceId":"w","proposalId":"proposal-a","decision":"approve","expectedRevision":1}`))
	request.Header.Set("Idempotency-Key", "approve-task")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound || !strings.Contains(recorder.Body.String(), "chat.not_found") {
		t.Fatalf("non-credential failure status=%d response=%s", recorder.Code, recorder.Body.String())
	}
}

type credentialTaskService struct {
	taskcontract.TaskService
	err          error
	created      taskcontract.CreateRequest
	rebuiltOwner string
}

func (tasks *credentialTaskService) Create(_ context.Context, request taskcontract.CreateRequest) (string, error) {
	tasks.created = request
	return "", tasks.err
}

func (tasks *credentialTaskService) Rebuild(_ context.Context, _, _, owner string) (string, error) {
	tasks.rebuiltOwner = owner
	return "", tasks.err
}

func TestTaskCreateAndRebuildHTTPRequirePersonalCredentials(t *testing.T) {
	for _, test := range []struct {
		path string
		body string
	}{
		{"/api/v1/task/create", `{"workspaceId":"w","repository":"owner/repo","baseBranch":"main","modelRef":{"gatewayId":"platform","model":"deepseek-v4-flash"}}`},
		{"/api/v1/task/rebuild", `{"workspaceId":"w","taskId":"task-existing"}`},
	} {
		t.Run(test.path, func(t *testing.T) {
			tasks := &credentialTaskService{err: taskcontract.NewTaskCredentialsRequired("w", []taskcontract.CredentialRequirement{{Kind: "llm", Message: "请配置个人模型 API Key。"}})}
			handler := New(Services{Tasks: taskcontract.Application{Tasks: tasks}})
			request := authenticatedRequest(http.MethodPost, test.path, []byte(test.body))
			request.Header.Set("Idempotency-Key", "check-credentials")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusUnprocessableEntity || !strings.Contains(recorder.Body.String(), "task.credentials_required") || !strings.Contains(recorder.Body.String(), "/w/w/connectors") {
				t.Fatalf("credential preflight status=%d response=%s", recorder.Code, recorder.Body.String())
			}
			if tasks.created.CreatedByUserID != "user-1" && tasks.rebuiltOwner != "user-1" {
				t.Fatal("credential check lost the authenticated task owner")
			}
		})
	}
}
