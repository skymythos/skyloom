package taskruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	clonebudget "github.com/SkyMythos-ai/fusion-harness/contracts/repositoryclone/v1"
)

type chatFilesStub struct {
	listScope      conversationworkspace.Scope
	readPath       string
	submitRequest  workspaceagent.SubmitTurnRequest
	listType       workspaceagent.ConversationType
	cloneRequest   conversationworkspace.RepositoryCloneRequest
	cloneErr       error
	fileErr        error
	renameRequest  workspaceagent.RenameConversationRequest
	deleteRequest  workspaceagent.DeleteConversationRequest
	repositoryErr  error
	prepareRequest workspaceagent.PrepareConversationRequest
}

type chatModelsStub struct {
	*chatFilesStub
	listErr error
}

func (s *chatModelsStub) ListAvailableModels(_ context.Context, _ iam.Principal, _ string, _ workspaceagent.ConversationType, _ string) (workspaceagent.AvailableModels, error) {
	if s.listErr != nil {
		return workspaceagent.AvailableModels{}, s.listErr
	}
	ref := workspaceagent.ModelRef{GatewayID: "gateway-a", Model: "reasoning"}
	return workspaceagent.AvailableModels{Models: []workspaceagent.AvailableModel{{ModelRef: ref, DisplayName: "Reasoning"}}, DefaultModelRef: &ref}, nil
}

func (*chatModelsStub) ListManagedRoleModels(_ context.Context, _ iam.Principal, _ string) (workspaceagent.AvailableModels, error) {
	ref := workspaceagent.ModelRef{GatewayID: "gateway-b", Model: "general"}
	return workspaceagent.AvailableModels{Models: []workspaceagent.AvailableModel{{ModelRef: ref, DisplayName: "General"}}}, nil
}

func (stub *chatFilesStub) RenameConversation(_ context.Context, _ iam.Principal, request workspaceagent.RenameConversationRequest) (workspaceagent.Conversation, error) {
	stub.renameRequest = request
	return workspaceagent.Conversation{ID: request.ConversationID, WorkspaceID: request.WorkspaceID, Title: request.Title}, nil
}
func (stub *chatFilesStub) DeleteConversation(_ context.Context, _ iam.Principal, request workspaceagent.DeleteConversationRequest) error {
	stub.deleteRequest = request
	return nil
}

func (stub *chatFilesStub) ListPersonalConversations(_ context.Context, _ iam.Principal, _ string, conversationType workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	stub.listType = conversationType
	return nil, nil
}
func (*chatFilesStub) GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	return workspaceagent.ConversationDetail{}, nil
}
func (stub *chatFilesStub) PrepareConversation(_ context.Context, principal iam.Principal, request workspaceagent.PrepareConversationRequest) (workspaceagent.ConversationDetail, error) {
	if principal.SubjectID != "user-1" || request.WorkspaceID != "w" {
		return workspaceagent.ConversationDetail{}, workspaceagent.ErrForbidden
	}
	stub.prepareRequest = request
	return workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "prepared", UserID: principal.SubjectID, WorkspaceID: request.WorkspaceID, Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: request.RuntimeID}, Messages: []workspaceagent.Message{}, Turns: []workspaceagent.Turn{}, Events: []workspaceagent.Event{}}, nil
}
func (stub *chatFilesStub) SubmitTurn(_ context.Context, _ iam.Principal, request workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error) {
	stub.submitRequest = request
	return workspaceagent.Acceptance{Conversation: workspaceagent.Conversation{ID: "c", UserID: "user-1", WorkspaceID: request.WorkspaceID, Type: request.ConversationType}}, nil
}

func TestPrepareConversationRequiresWorkspaceAccessAndIdempotencyKey(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-prepare", []byte(`{"workspaceId":"w","runtimeId":"claude"}`))
	request.Header.Set("Idempotency-Key", "team-start-1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || chat.prepareRequest.WorkspaceID != "w" || chat.prepareRequest.RuntimeID != "claude" || chat.prepareRequest.IdempotencyKey != "team-start-1" {
		t.Fatalf("prepare status=%d request=%#v body=%s", recorder.Code, chat.prepareRequest, recorder.Body.String())
	}

	forbidden := authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-prepare", []byte(`{"workspaceId":"other"}`))
	forbidden.Header.Set("Idempotency-Key", "team-start-2")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, forbidden)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("forbidden status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	missingKey := authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-prepare", []byte(`{"workspaceId":"w"}`))
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, missingKey)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("missing idempotency key status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}
func (*chatFilesStub) DecideProposal(context.Context, iam.Principal, workspaceagent.DecideProposalRequest) (workspaceagent.ActionProposal, error) {
	return workspaceagent.ActionProposal{}, nil
}
func (*chatFilesStub) CompleteActionForm(context.Context, iam.Principal, workspaceagent.CompleteActionFormRequest) (workspaceagent.ActionProposal, error) {
	return workspaceagent.ActionProposal{}, nil
}
func (*chatFilesStub) CancelTurn(context.Context, iam.Principal, workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error) {
	return workspaceagent.Turn{}, workspaceagent.Event{}, nil
}
func (*chatFilesStub) GetActionModeSettings(context.Context, iam.Principal, string, string) (workspaceagent.ActionModeSettings, error) {
	return workspaceagent.ActionModeSettings{}, nil
}
func (*chatFilesStub) UpdateActionMode(context.Context, iam.Principal, workspaceagent.UpdateActionModeRequest) (workspaceagent.ActionModeSettings, error) {
	return workspaceagent.ActionModeSettings{}, nil
}
func (stub *chatFilesStub) ListConversationFiles(_ context.Context, principal iam.Principal, workspaceID, conversationID string, scope conversationworkspace.Scope) (conversationworkspace.FileList, error) {
	if principal.SubjectID != "user-1" || workspaceID != "w" || conversationID != "c" {
		return conversationworkspace.FileList{}, conversationworkspace.ErrForbidden
	}
	if stub.fileErr != nil {
		return conversationworkspace.FileList{}, stub.fileErr
	}
	stub.listScope = scope
	return conversationworkspace.FileList{Files: []conversationworkspace.File{{Path: "src/main.go", Name: "main.go", Kind: conversationworkspace.FileKindFile, Text: true}}}, nil
}
func (stub *chatFilesStub) ReadConversationFile(_ context.Context, principal iam.Principal, workspaceID, conversationID string, scope conversationworkspace.Scope, path string, offset int64, limit int) (conversationworkspace.FileChunk, error) {
	if principal.SubjectID != "user-1" || workspaceID != "w" || conversationID != "c" || scope != conversationworkspace.ScopeRepositories || offset != 0 || limit != 64 {
		return conversationworkspace.FileChunk{}, conversationworkspace.ErrInvalid
	}
	if stub.fileErr != nil {
		return conversationworkspace.FileChunk{}, stub.fileErr
	}
	stub.readPath = path
	return conversationworkspace.FileChunk{File: conversationworkspace.File{Path: path, Name: "main.go", Kind: conversationworkspace.FileKindFile, Text: true}, ContentBase64: "cGFja2FnZSBtYWlu", NextOffset: 12, EOF: true}, nil
}
func (stub *chatFilesStub) CloneConversationRepository(_ context.Context, principal iam.Principal, request conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error) {
	if principal.SubjectID != "user-1" {
		return conversationworkspace.RepositoryCloneResult{}, conversationworkspace.ErrForbidden
	}
	stub.cloneRequest = request
	if stub.cloneErr != nil {
		return conversationworkspace.RepositoryCloneResult{}, stub.cloneErr
	}
	return conversationworkspace.RepositoryCloneResult{Path: "repositories/repo"}, nil
}

func (stub *chatFilesStub) ListConversationRepositories(_ context.Context, principal iam.Principal, workspaceID, conversationID string) (conversationworkspace.RepositoryList, error) {
	if principal.SubjectID != "user-1" || workspaceID != "w" || conversationID != "c" {
		return conversationworkspace.RepositoryList{}, conversationworkspace.ErrForbidden
	}
	if stub.repositoryErr != nil {
		return conversationworkspace.RepositoryList{}, stub.repositoryErr
	}
	return conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: "repo", Name: "repo", Branch: "main", Head: "abc"}}}, nil
}

func (stub *chatFilesStub) ConversationRepositoryChanges(_ context.Context, principal iam.Principal, workspaceID, conversationID, repository string) (conversationworkspace.RepositoryChanges, error) {
	if principal.SubjectID != "user-1" || workspaceID != "w" || conversationID != "c" || repository != "repo" {
		return conversationworkspace.RepositoryChanges{}, conversationworkspace.ErrForbidden
	}
	if stub.repositoryErr != nil {
		return conversationworkspace.RepositoryChanges{}, stub.repositoryErr
	}
	return conversationworkspace.RepositoryChanges{Repository: conversationworkspace.Repository{Path: "repo", Name: "repo", Branch: "main", Head: "abc"}, Files: []conversationworkspace.RepositoryFileChange{{Path: "main.go", Status: "modified"}}}, nil
}

func (stub *chatFilesStub) ConversationRepositoryDiff(_ context.Context, principal iam.Principal, workspaceID, conversationID, repository, path string) (conversationworkspace.RepositoryDiff, error) {
	if principal.SubjectID != "user-1" || workspaceID != "w" || conversationID != "c" || repository != "repo" || path != "main.go" {
		return conversationworkspace.RepositoryDiff{}, conversationworkspace.ErrForbidden
	}
	if stub.repositoryErr != nil {
		return conversationworkspace.RepositoryDiff{}, stub.repositoryErr
	}
	return conversationworkspace.RepositoryDiff{Path: path, Status: "modified", Original: "old", Modified: "new"}, nil
}

func TestConversationRepositoryReviewRoutesAuthorizedChatService(t *testing.T) {
	handler := New(Services{Chat: &chatFilesStub{}})
	for _, requestPath := range []string{
		"/api/v1/chat/session-repositories-list?workspaceId=w&conversationId=c",
		"/api/v1/chat/session-repository-changes?workspaceId=w&conversationId=c&repository=repo",
		"/api/v1/chat/session-repository-diff?workspaceId=w&conversationId=c&repository=repo&path=main.go",
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, requestPath, nil))
		if recorder.Code != http.StatusOK {
			t.Fatalf("path=%s status=%d body=%s", requestPath, recorder.Code, recorder.Body.String())
		}
	}
}

func TestConversationRepositoryReviewMapsAvailabilityAndAuthorization(t *testing.T) {
	for _, test := range []struct {
		name   string
		chat   ChatService
		path   string
		status int
	}{
		{name: "unavailable service", chat: nil, path: "/api/v1/chat/session-repositories-list?workspaceId=w&conversationId=c", status: http.StatusServiceUnavailable},
		{name: "forbidden", chat: &chatFilesStub{repositoryErr: conversationworkspace.ErrForbidden}, path: "/api/v1/chat/session-repository-changes?workspaceId=w&conversationId=c&repository=repo", status: http.StatusForbidden},
		{name: "not found", chat: &chatFilesStub{repositoryErr: conversationworkspace.ErrNotFound}, path: "/api/v1/chat/session-repository-diff?workspaceId=w&conversationId=c&repository=repo&path=main.go", status: http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			New(Services{Chat: test.chat}).ServeHTTP(recorder, authenticatedRequest(http.MethodGet, test.path, nil))
			if recorder.Code != test.status {
				t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestConversationRepositoryCloneMapsRunnerFailure(t *testing.T) {
	chat := &chatFilesStub{cloneErr: conversationworkspace.ErrCloneTimeout}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-repository-clone", []byte(`{"workspaceId":"w","conversationId":"c","url":"git@git.example.test:acme/repo.git"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusGatewayTimeout || !strings.Contains(recorder.Body.String(), "chat.repository_clone_timeout") {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestConversationFilesListUsesAuthorizedChatService(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodGet, "/api/v1/chat/session-files-list?workspaceId=w&conversationId=c&scope=repositories", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || chat.listScope != conversationworkspace.ScopeRepositories {
		t.Fatalf("status=%d scope=%q body=%s", recorder.Code, chat.listScope, recorder.Body.String())
	}
	var envelope struct {
		Data conversationworkspace.FileList `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil || len(envelope.Data.Files) != 1 {
		t.Fatalf("envelope=%#v err=%v", envelope, err)
	}
}

func TestConversationRepositoryCloneUsesAuthorizedChatService(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-repository-clone", []byte(`{"workspaceId":"w","conversationId":"c","url":"https://git.example.test/acme/repo.git","branch":"main","connectorId":"gitlab"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || chat.cloneRequest.URL != "https://git.example.test/acme/repo.git" || chat.cloneRequest.ConnectorID != "gitlab" {
		t.Fatalf("status=%d request=%#v body=%s", recorder.Code, chat.cloneRequest, recorder.Body.String())
	}
	var envelope struct {
		Data conversationworkspace.RepositoryCloneResult `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &envelope); err != nil || envelope.Data.Path != "repositories/repo" {
		t.Fatalf("envelope=%#v err=%v", envelope, err)
	}
}

func TestChatSendForwardsImmutableConversationType(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","text":"执行任务","conversationType":"agent_session","agentBotId":"agent-a","modelRef":{"gatewayId":"gateway-a","model":"reasoning"}}`))
	request.Header.Set("Idempotency-Key", "session-send-1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || chat.submitRequest.ConversationType != workspaceagent.ConversationTypeAgentSession || chat.submitRequest.AgentBotID != "agent-a" || chat.submitRequest.ModelRef == nil || chat.submitRequest.ModelRef.Model != "reasoning" {
		t.Fatalf("status=%d request=%#v body=%s", recorder.Code, chat.submitRequest, recorder.Body.String())
	}
}

func TestChatSendForwardsAssistantFeature(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","text":"解释当前页面","conversationType":"assistant_chat","assistantFeature":"workflow"}`))
	request.Header.Set("Idempotency-Key", "assistant-feature-send-1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || chat.submitRequest.AssistantFeature != workspaceagent.AssistantFeatureWorkflow {
		t.Fatalf("status=%d request=%#v body=%s", recorder.Code, chat.submitRequest, recorder.Body.String())
	}
}

// 已退役的 Agent Cowork 助手字段不再是请求合同的一部分，所以被拒绝。
func TestChatSendRefusesTheRetiredAssistantField(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/send", []byte(`{"workspaceId":"w","text":"群里的问题","conversationType":"assistant_chat","agentCoworkId":"acw-1"}`))
	request.Header.Set("Idempotency-Key", "cowork-send-1")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestChatModelListAvailableReturnsScopedProjection(t *testing.T) {
	handler := New(Services{Chat: &chatModelsStub{chatFilesStub: &chatFilesStub{}}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/chat/model-list-available?workspaceId=w&conversationType=agent_session", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"displayName":"Reasoning"`) || strings.Contains(recorder.Body.String(), "baseUrl") {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestChatModelListAvailableSupportsManagedRolePurpose(t *testing.T) {
	handler := New(Services{Chat: &chatModelsStub{chatFilesStub: &chatFilesStub{}}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/chat/model-list-available?workspaceId=w&conversationType=assistant_chat&purpose=managed_role", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"displayName":"General"`) || strings.Contains(recorder.Body.String(), `"displayName":"Reasoning"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func TestChatModelListAvailableReturnsEmptyListWhenPlatformModelMissing(t *testing.T) {
	handler := New(Services{Chat: &chatModelsStub{
		chatFilesStub: &chatFilesStub{},
		listErr:       fmt.Errorf("resolve platform Chat Agent model: %w", llmgateway.ErrNotFound),
	}})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/chat/model-list-available?workspaceId=w&conversationType=assistant_chat", nil))
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), `"models":[]`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}

	failureRecorder := httptest.NewRecorder()
	chatFailure(failureRecorder, httptest.NewRequest(http.MethodPost, "/api/v1/chat/send", nil), fmt.Errorf("resolve platform Chat Agent model: %w", llmgateway.ErrNotFound))
	if failureRecorder.Code != http.StatusUnprocessableEntity || !strings.Contains(failureRecorder.Body.String(), `"code":"chat.platform_model_unconfigured"`) {
		t.Fatalf("status=%d body=%s", failureRecorder.Code, failureRecorder.Body.String())
	}
}

func TestConversationListForwardsConversationTypeFilter(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodGet, "/api/v1/chat/conversation-list?workspaceId=w&conversationType=assistant_chat", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || chat.listType != workspaceagent.ConversationTypeAssistantChat {
		t.Fatalf("status=%d type=%q body=%s", recorder.Code, chat.listType, recorder.Body.String())
	}
}

func TestConversationLifecycleCommandsUseOwnedWorkspaceScope(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-rename", []byte(`{"workspaceId":"w","conversationId":"c","title":"新标题"}`)))
	if recorder.Code != http.StatusOK || chat.renameRequest.Title != "新标题" || !strings.Contains(recorder.Body.String(), `"title":"新标题"`) {
		t.Fatalf("rename status=%d request=%#v body=%s", recorder.Code, chat.renameRequest, recorder.Body.String())
	}
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, authenticatedRequest(http.MethodPost, "/api/v1/chat/conversation-delete", []byte(`{"workspaceId":"w","conversationId":"c"}`)))
	if recorder.Code != http.StatusOK || chat.deleteRequest.ConversationID != "c" || !strings.Contains(recorder.Body.String(), `"deleted":true`) {
		t.Fatalf("delete status=%d request=%#v body=%s", recorder.Code, chat.deleteRequest, recorder.Body.String())
	}
}

func TestConversationFileReadValidatesChunkAndPath(t *testing.T) {
	chat := &chatFilesStub{}
	handler := New(Services{Chat: chat})
	request := authenticatedRequest(http.MethodGet, "/api/v1/chat/session-file-read?workspaceId=w&conversationId=c&scope=repositories&path=src%2Fmain.go&offset=0&limit=64", nil)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || chat.readPath != "src/main.go" {
		t.Fatalf("status=%d path=%q body=%s", recorder.Code, chat.readPath, recorder.Body.String())
	}

	request = authenticatedRequest(http.MethodGet, "/api/v1/chat/session-file-read?workspaceId=w&conversationId=c&scope=repositories&path=..%2Fsecret&offset=0&limit=0", nil)
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("invalid status=%d body=%s", recorder.Code, recorder.Body.String())
	}
}

func (stub *chatFilesStub) StartConversationRepositoryClone(_ context.Context, principal iam.Principal, request workspaceagent.RepositoryCloneStartRequest) (workspaceagent.RepositoryCloneJob, error) {
	if principal.SubjectID != "user-1" {
		return workspaceagent.RepositoryCloneJob{}, conversationworkspace.ErrForbidden
	}
	if request.RequestID != "request-1" {
		return workspaceagent.RepositoryCloneJob{}, conversationworkspace.ErrInvalid
	}
	if stub.cloneErr != nil {
		return workspaceagent.RepositoryCloneJob{}, stub.cloneErr
	}
	return workspaceagent.RepositoryCloneJob{ID: "clone-1", Path: "repositories/repo", State: "queued"}, nil
}

func (stub *chatFilesStub) ListConversationRepositoryClones(_ context.Context, principal iam.Principal, workspaceID, conversationID string) ([]workspaceagent.RepositoryCloneJob, error) {
	if principal.SubjectID != "user-1" || workspaceID != "w" || conversationID != "c" {
		return nil, conversationworkspace.ErrForbidden
	}
	if stub.cloneErr != nil {
		return nil, stub.cloneErr
	}
	return []workspaceagent.RepositoryCloneJob{{ID: "clone-1", Path: "repositories/repo", State: "running"}}, nil
}

func TestConversationRepositoryCloneAcceptsBackgroundJob(t *testing.T) {
	handler := New(Services{Chat: &chatFilesStub{}})
	request := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-repository-clone-start", []byte(`{"workspaceId":"w","conversationId":"c","url":"https://git.example.test/acme/repo.git","requestId":"request-1"}`))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || !strings.Contains(recorder.Body.String(), `"state":"queued"`) {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	for _, forbidden := range []string{"git.example.test", "token", "username", "connectorId"} {
		if strings.Contains(recorder.Body.String(), forbidden) {
			t.Fatalf("accepted response disclosed %s", forbidden)
		}
	}
}

func TestConversationRepositoryCloneListRequiresConversationScope(t *testing.T) {
	handler := New(Services{Chat: &chatFilesStub{}})
	for _, test := range []struct {
		query  string
		status int
	}{
		{"workspaceId=w&conversationId=c", http.StatusOK},
		{"workspaceId=w", http.StatusBadRequest},
		{"workspaceId=w&conversationId=other", http.StatusForbidden},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(http.MethodGet, "/api/v1/chat/session-repository-clone-list?"+test.query, nil))
		if recorder.Code != test.status {
			t.Fatalf("query=%s status=%d body=%s", test.query, recorder.Code, recorder.Body.String())
		}
		if test.status == http.StatusOK && !strings.Contains(recorder.Body.String(), `"state":"running"`) {
			t.Fatal("missing persisted job")
		}
	}
}

func TestConversationRepositoryCloneStartRejectsSecretsAndConflicts(t *testing.T) {
	for _, test := range []struct {
		extra  string
		err    error
		status int
		code   string
	}{
		{`,"token":"do-not-accept"`, nil, http.StatusBadRequest, ""},
		{"", workspaceagent.ErrConflict, http.StatusConflict, "chat.repository_clone_conflict"},
		{"", conversationworkspace.ErrForbidden, http.StatusForbidden, "chat.session_files_forbidden"},
	} {
		handler := New(Services{Chat: &chatFilesStub{cloneErr: test.err}})
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, authenticatedRequest(http.MethodPost, "/api/v1/chat/session-repository-clone-start", []byte(`{"workspaceId":"w","conversationId":"c","url":"https://git.example.test/acme/repo.git","requestId":"request-1"`+test.extra+`}`)))
		if recorder.Code != test.status || (test.code != "" && !strings.Contains(recorder.Body.String(), test.code)) {
			t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
		}
		if strings.Contains(recorder.Body.String(), "do-not-accept") {
			t.Fatal("request secret leaked")
		}
	}
}

type slowCloneStub struct{ *chatFilesStub }

func (s *slowCloneStub) CloneConversationRepository(ctx context.Context, _ iam.Principal, _ conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error) {
	select {
	case <-time.After(60 * time.Millisecond):
		return conversationworkspace.RepositoryCloneResult{Path: "repositories/repo"}, nil
	case <-ctx.Done():
		return conversationworkspace.RepositoryCloneResult{}, ctx.Err()
	}
}
func TestSynchronousCloneOutlivesOrdinaryHTTPWriteDeadline(t *testing.T) {
	handler := New(Services{Chat: &slowCloneStub{&chatFilesStub{}}})
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authenticated := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-repository-clone", []byte(`{"workspaceId":"w","conversationId":"c","url":"https://git.example.test/repo.git"}`))
		handler.ServeHTTP(w, authenticated)
	}))
	server.Config.WriteTimeout = 20 * time.Millisecond
	server.Start()
	defer server.Close()
	response, err := server.Client().Post(server.URL, "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status=%d", response.StatusCode)
	}
}

type personalCloneBudgetStub struct {
	*chatFilesStub
	remaining time.Duration
}

func (*personalCloneBudgetStub) ConversationCloneBudget(_ context.Context, p iam.Principal, workspace, conversation string) (clonebudget.Budget, error) {
	if p.SubjectID != "user-1" || workspace != "w" || conversation != "c" {
		return clonebudget.Budget{}, workspaceagent.ErrForbidden
	}
	return clonebudget.Budget{Total: 45 * time.Minute}, nil
}
func (s *personalCloneBudgetStub) CloneConversationRepository(ctx context.Context, _ iam.Principal, q conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error) {
	s.cloneRequest = q
	deadline, ok := ctx.Deadline()
	if ok {
		s.remaining = time.Until(deadline)
	}
	return conversationworkspace.RepositoryCloneResult{Path: "repositories/repo"}, nil
}

type cloneDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (r *cloneDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.deadline = deadline
	return nil
}

func TestSynchronousCloneUsesPersonalBudgetForDeadline(t *testing.T) {
	t.Setenv(clonebudget.TimeoutEnvironment, "1m")
	chat := &personalCloneBudgetStub{chatFilesStub: &chatFilesStub{}}
	handler := New(Services{Chat: chat})
	req := authenticatedRequest(http.MethodPost, "/api/v1/chat/session-repository-clone", []byte(`{"workspaceId":"w","conversationId":"c","url":"https://example.com/repo.git"}`))
	rec := &cloneDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || chat.cloneRequest.BudgetTotal != "45m0s" || chat.remaining < 45*time.Minute || time.Until(rec.deadline) < 45*time.Minute {
		t.Fatalf("status=%d budget=%q deadline=%s body=%s", rec.Code, chat.cloneRequest.BudgetTotal, chat.remaining, rec.Body.String())
	}
}

type fileEditFailureStub struct {
	*chatFilesStub
	editErr error
}

func (s *fileEditFailureStub) EditConversationFile(_ context.Context, _ iam.Principal, _ conversationworkspace.FileEditRequest) (conversationworkspace.FileEditResult, error) {
	return conversationworkspace.FileEditResult{}, s.editErr
}

func TestConversationFileFailureMapsSandboxWakeAndAvailabilityErrors(t *testing.T) {
	editBody := `{"workspaceId":"w","conversationId":"c","scope":"inputs","action":"upload","path":"note.txt","contentBase64":"YQ==","clientId":"client-1","requestId":"request-1","generation":1,"sourceFence":"source-1"}`
	cases := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{name: "agent server unavailable", err: workspaceagent.ErrAgentServerUnavailable, status: http.StatusServiceUnavailable, code: "chat.session_files_unavailable"},
		{name: "sandbox waking", err: workspaceagent.ErrSandboxWaking, status: http.StatusServiceUnavailable, code: "chat.sandbox_waking"},
		{name: "sandbox recovery required", err: workspaceagent.ErrSandboxRecoveryRequired, status: http.StatusConflict, code: "chat.sandbox_recovery_required"},
		{name: "workspace unavailable", err: conversationworkspace.ErrUnavailable, status: http.StatusServiceUnavailable, code: "chat.session_files_unavailable"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := New(Services{Chat: &fileEditFailureStub{chatFilesStub: &chatFilesStub{fileErr: tc.err}, editErr: tc.err}})
			for _, req := range []*http.Request{
				authenticatedRequest(http.MethodGet, "/api/v1/chat/session-files-list?workspaceId=w&conversationId=c&scope=inputs", nil),
				authenticatedRequest(http.MethodGet, "/api/v1/chat/session-file-read?workspaceId=w&conversationId=c&scope=repositories&path=src%2Fmain.go&offset=0&limit=64", nil),
				authenticatedRequest(http.MethodPost, "/api/v1/chat/session-file-edit", []byte(editBody)),
			} {
				rec := httptest.NewRecorder()
				handler.ServeHTTP(rec, req)
				if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
					t.Fatalf("%s %s: status=%d want=%d code=%s body=%s", req.Method, req.URL.Path, rec.Code, tc.status, tc.code, rec.Body.String())
				}
			}
		})
	}
}
