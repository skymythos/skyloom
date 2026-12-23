package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type fakeConversationWorkspace struct {
	prepareCalls    int
	listCalls       int
	reviewCalls     int
	cloneRequest    conversationworkspace.RepositoryCloneRequest
	cloneCredential conversationworkspace.RepositoryCloneCredential
}

func (workspace *fakeConversationWorkspace) Prepare(_ context.Context, _ identity.Principal, workspaceID, conversationID string) (conversationworkspace.Binding, error) {
	workspace.prepareCalls++
	return conversationworkspace.Binding{WorkspaceID: workspaceID, ConversationID: conversationID, Path: "/workspace/sessions/" + workspaceID + "/" + conversationID, EnvironmentGeneration: 7}, nil
}

func (workspace *fakeConversationWorkspace) ListFiles(_ context.Context, _ identity.Principal, _, _ string, _ conversationworkspace.Scope) (conversationworkspace.FileList, error) {
	workspace.listCalls++
	return conversationworkspace.FileList{Files: []conversationworkspace.File{{Path: "brief.md", Name: "brief.md", Kind: conversationworkspace.FileKindFile, Text: true}}}, nil
}

func (*fakeConversationWorkspace) ReadFile(_ context.Context, _ identity.Principal, _, _ string, _ conversationworkspace.Scope, filePath string, _ int64, _ int) (conversationworkspace.FileChunk, error) {
	return conversationworkspace.FileChunk{File: conversationworkspace.File{Path: filePath, Name: filePath, Kind: conversationworkspace.FileKindFile}, ContentBase64: "b2s=", NextOffset: 2, EOF: true}, nil
}

func (workspace *fakeConversationWorkspace) CloneRepository(_ context.Context, _ identity.Principal, request conversationworkspace.RepositoryCloneRequest, credential conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositoryCloneResult, error) {
	workspace.cloneRequest, workspace.cloneCredential = request, credential
	return conversationworkspace.RepositoryCloneResult{Path: "repositories/repo"}, nil
}

func (workspace *fakeConversationWorkspace) ListRepositories(_ context.Context, _ identity.Principal, _, _ string) (conversationworkspace.RepositoryList, error) {
	workspace.reviewCalls++
	return conversationworkspace.RepositoryList{Repositories: []conversationworkspace.Repository{{Path: "repo", Name: "repo", Branch: "main", Head: "abc"}}}, nil
}

func (workspace *fakeConversationWorkspace) RepositoryChanges(_ context.Context, _ identity.Principal, _, _, repository string) (conversationworkspace.RepositoryChanges, error) {
	workspace.reviewCalls++
	return conversationworkspace.RepositoryChanges{Repository: conversationworkspace.Repository{Path: repository, Name: repository, Branch: "main", Head: "abc"}}, nil
}

func (workspace *fakeConversationWorkspace) RepositoryDiff(_ context.Context, _ identity.Principal, _, _, repository, filePath string) (conversationworkspace.RepositoryDiff, error) {
	workspace.reviewCalls++
	return conversationworkspace.RepositoryDiff{Path: filePath, Status: "modified", Modified: repository}, nil
}

type fakeRepositoryCloneCredentialResolver struct{}

func (fakeRepositoryCloneCredentialResolver) ResolveRepositoryCloneCredential(_ context.Context, userID, repositoryURL, connectorID string) (conversationworkspace.RepositoryCloneCredential, error) {
	if userID != "user-a" || repositoryURL != "https://git.example.test/acme/repo.git" || connectorID != "gitlab" {
		return conversationworkspace.RepositoryCloneCredential{}, conversationworkspace.ErrInvalid
	}
	return conversationworkspace.RepositoryCloneCredential{Username: "oauth2", Token: "personal-secret"}, nil
}

type applicationDesignAuthorizer struct{}

func (applicationDesignAuthorizer) AuthorizeDesignSession(_ context.Context, _ identity.Principal, workspaceID string, session workspaceagent.DesignSession) (workspaceagent.DesignSession, error) {
	if workspaceID == "" || session.AssetName == "" || session.BaseRevision == 0 {
		return workspaceagent.DesignSession{}, workspaceagent.ErrInvalid
	}
	if session.ID == "" {
		session.ID = "design-session-a"
	}
	return session, nil
}

type oneShotDesignAuthorizer struct{ calls int }

type selectableApplicationModels struct {
	workerModelResolver
	selected []workspaceagent.ModelRef
}

func (models *selectableApplicationModels) SelectThreadModel(_ context.Context, reference *workspaceagent.ModelRef, runtime string) (workspaceagent.ModelRef, string, error) {
	if reference == nil {
		reference = &workspaceagent.ModelRef{GatewayID: testModelLock.GatewayID, Model: testModelLock.LogicalModel}
	}
	if runtime == "" {
		runtime = "codex"
	}
	return *reference, runtime, nil
}

func (models *selectableApplicationModels) LockModelExecution(ctx context.Context, reference *workspaceagent.ModelRef) (workspaceagent.ModelExecution, error) {
	if reference == nil {
		return workspaceagent.ModelExecution{}, workspaceagent.ErrInvalid
	}
	lock, err := models.LockModel(ctx, *reference, "codex")
	return workspaceagent.ModelExecution{RuntimeID: "codex", Model: lock}, err
}

func (models *selectableApplicationModels) LockModel(_ context.Context, reference workspaceagent.ModelRef, runtimeID string) (workspaceagent.ModelLock, error) {
	models.selected = append(models.selected, reference)
	lock := testModelLock
	lock.GatewayID, lock.LogicalModel, lock.ModelID = reference.GatewayID, reference.Model, reference.Model+"-id"
	if runtimeID == "claude" {
		lock.Protocol = modelconfig.ModelProtocolAnthropicMessages
	}
	return lock, nil
}

func (authorizer *oneShotDesignAuthorizer) AuthorizeDesignSession(_ context.Context, _ identity.Principal, _ string, session workspaceagent.DesignSession) (workspaceagent.DesignSession, error) {
	authorizer.calls++
	if authorizer.calls > 1 {
		return workspaceagent.DesignSession{}, workspaceagent.ErrConflict
	}
	session.ID = "frozen-session"
	return session, nil
}

func TestApplicationFreezesPersonalContextOnceAcrossIdempotentRetry(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	memory := &fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256, Summary: "Language: Chinese"}}
	contexts, _ := workspaceagent.NewContextAssembler(memory)
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "分析仓库", IdempotencyKey: "client-submit-1"}
	first, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	memory.snapshot = personalmemory.Snapshot{ID: "personal-snapshot-2", SHA256: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}
	second, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if second.Turn.ID != first.Turn.ID || second.Turn.PersonalMemorySnapshotID != "personal-snapshot-1" {
		t.Fatalf("idempotent retry changed frozen Turn: first=%#v second=%#v", first, second)
	}
	if !first.Turn.Model.Equal(testModelLock) || !second.Turn.Model.Equal(testModelLock) {
		t.Fatalf("idempotent retry changed frozen model: first=%#v second=%#v", first.Turn.Model, second.Turn.Model)
	}
}

func TestApplicationPrepareConversationIsAuthorizedIdempotentAndCreatesNoTurn(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	_ = application.SetConversationWorkspace(workspace)
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.PrepareConversationRequest{WorkspaceID: "workspace-a", IdempotencyKey: "team-start-1", RuntimeID: "claude"}

	first, err := application.PrepareConversation(t.Context(), principal, request)
	if err != nil || first.Conversation.Type != workspaceagent.ConversationTypeAgentSession || first.Conversation.RuntimeID != "claude" || first.Conversation.Title != "新会话" || len(first.Messages) != 0 || len(first.Turns) != 0 || len(first.Events) != 0 || workspace.prepareCalls != 1 {
		t.Fatalf("prepared conversation = %#v, prepareCalls=%d, err=%v", first, workspace.prepareCalls, err)
	}
	second, err := application.PrepareConversation(t.Context(), principal, request)
	if err != nil || second.Conversation.ID != first.Conversation.ID || len(second.Turns) != 0 || workspace.prepareCalls != 1 {
		t.Fatalf("idempotent preparation = %#v, prepareCalls=%d, err=%v", second, workspace.prepareCalls, err)
	}
	if _, err = application.PrepareConversation(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"other-workspace"}}, request); !errors.Is(err, workspaceagent.ErrForbidden) || workspace.prepareCalls != 1 {
		t.Fatalf("unauthorized preparation error=%v, prepareCalls=%d", err, workspace.prepareCalls)
	}
}

func TestApplicationFreezesValidatedAgentSessionExecutionBeforeQueueing(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	_ = application.SetConversationWorkspace(workspace)
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "分析仓库", IdempotencyKey: "lark-message-1", AgentBotID: "assistant"}
	first, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if first.Conversation.AgentBotID != "assistant" || first.Conversation.AgentBotRevision != 1 || first.Conversation.EnvironmentGeneration != 7 || workspace.prepareCalls != 1 {
		t.Fatalf("frozen conversation = %#v, prepare calls = %d", first.Conversation, workspace.prepareCalls)
	}
	second, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil || second.Turn.ID != first.Turn.ID || workspace.prepareCalls != 1 {
		t.Fatalf("retry = %#v, err = %v, prepare calls = %d", second, err, workspace.prepareCalls)
	}
	request.IdempotencyKey = "lark-message-2"
	request.AgentBotID = "unjoined-role-agent"
	if _, err = application.SubmitTurn(t.Context(), principal, request); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("unvalidated AgentBot error = %v, want %v", err, workspaceagent.ErrNotFound)
	}
}

func TestApplicationAllowsModelChoiceOnlyForAgentSessionsAndInheritsIt(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	models := &selectableApplicationModels{workerModelResolver: workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}}}
	application, _ := workspaceagent.NewApplication(service, contexts, models)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	if _, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "help", IdempotencyKey: "assistant-model", ConversationType: workspaceagent.ConversationTypeAssistantChat, ModelRef: &workspaceagent.ModelRef{GatewayID: "gateway-b", Model: "reasoning"}}); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("assistant selected model error = %v, want %v", err, workspaceagent.ErrInvalid)
	}
	assistantRequest := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "help", IdempotencyKey: "assistant-retry", ConversationType: workspaceagent.ConversationTypeAssistantChat}
	if _, err := application.SubmitTurn(t.Context(), principal, assistantRequest); err != nil {
		t.Fatal(err)
	}
	assistantRequest.ModelRef = &workspaceagent.ModelRef{GatewayID: "gateway-b", Model: "reasoning"}
	if _, err := application.SubmitTurn(t.Context(), principal, assistantRequest); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("assistant idempotent retry selected model error = %v, want %v", err, workspaceagent.ErrInvalid)
	}
	first, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "work", IdempotencyKey: "session-model-1", ConversationType: workspaceagent.ConversationTypeAgentSession, ModelRef: &workspaceagent.ModelRef{GatewayID: "gateway-b", Model: "reasoning"}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "continue", IdempotencyKey: "session-model-2", ConversationType: workspaceagent.ConversationTypeAgentSession})
	if err != nil {
		t.Fatal(err)
	}
	if first.Turn.Model.LogicalModel != "reasoning" || second.Turn.Model.LogicalModel != "reasoning" || len(models.selected) != 2 {
		t.Fatalf("first=%#v second=%#v selections=%#v", first.Turn.Model, second.Turn.Model, models.selected)
	}
}

func TestApplicationFreezesAgentBotTurnsAcrossModelDirectorySwitch(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	oldRef := llmgateway.ModelRef{GatewayID: "gateway-a", Model: "legacy"}
	newRef := llmgateway.ModelRef{GatewayID: "gateway-a", Model: "modern"}
	registry := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "modern", ModelID: "modern-id", ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.invalid/modern", Secret: "platform-secret"}, byReference: map[llmgateway.ModelRef]llmgateway.ResolvedModel{
		oldRef: {GatewayID: "gateway-a", GatewayRevision: 1, CredentialRevision: 1, DefaultRuntimeID: "codex", Model: "legacy", ModelID: "legacy-id", ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.invalid/legacy", Secret: "platform-secret"},
		newRef: {GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "modern", ModelID: "modern-id", ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}, BaseURL: "https://gateway.invalid/modern", Secret: "platform-secret"},
	}}
	resolver, err := workspaceagent.NewPlatformModelResolver(registry)
	if err != nil {
		t.Fatal(err)
	}
	application, _ := workspaceagent.NewApplication(service, contexts, resolver)
	workspace := &fakeConversationWorkspace{}
	_ = application.SetConversationWorkspace(workspace)
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	first, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "T1", IdempotencyKey: "switch-t1", AgentBotID: "assistant", RuntimeID: "codex", ModelRef: &workspaceagent.ModelRef{GatewayID: oldRef.GatewayID, Model: oldRef.Model}})
	if err != nil || first.Turn.Status != workspaceagent.TurnQueued || first.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("T1 acceptance = %#v, err = %v", first, err)
	}
	oldLock := first.Turn.Model

	// Simulate a refreshed catalog that has dropped the old model and advertises
	// only the new one. Resolving an accepted lock must not consult this directory.
	registry.available = []llmgateway.AvailableGateway{{ID: "gateway-a", Models: map[string]llmgateway.Model{"modern": {Protocol: runnerv1.ModelProtocolOpenAIResponses}}}}
	delete(registry.byReference, oldRef)
	frozen, err := resolver.Resolve(identity.WithPrincipal(t.Context(), principal), oldLock)
	if err != nil || frozen.Protocol != modelconfig.ModelProtocolOpenAIResponses || frozen.Model != "legacy-id" || frozen.BaseURL != oldLock.BaseURL {
		t.Fatalf("Resolve(old lock) = %#v, err = %v", frozen, err)
	}
	if got, want := registry.credentialRequests, []credentialResolveRequest{{gatewayID: "gateway-a", revision: 1}}; !equalCredentialResolveRequests(got, want) {
		t.Fatalf("Resolve(old lock) credential requests = %#v, want %#v", got, want)
	}

	second, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "T2", IdempotencyKey: "switch-t2", AgentBotID: "assistant", ModelRef: &workspaceagent.ModelRef{GatewayID: newRef.GatewayID, Model: newRef.Model}})
	if err != nil || second.Turn.Status != workspaceagent.TurnQueued || second.Turn.Model.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("T2 acceptance = %#v, err = %v", second, err)
	}
	detail, err := application.GetConversation(t.Context(), principal, "workspace-a", first.Conversation.ID)
	if err != nil || len(detail.Turns) != 2 || !detail.Turns[0].Model.Equal(oldLock) || detail.Turns[0].Status != workspaceagent.TurnQueued || !detail.Turns[1].Model.Equal(second.Turn.Model) || detail.Turns[1].Status != workspaceagent.TurnQueued {
		t.Fatalf("queued turn snapshots = %#v, err = %v", detail.Turns, err)
	}
	if got, want := registry.modelResolveRequests, []llmgateway.ModelRef{oldRef, newRef}; !equalModelRefs(got, want) {
		t.Fatalf("model directory requests = %#v, want %#v", got, want)
	}
}

func equalModelRefs(left, right []llmgateway.ModelRef) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func equalCredentialResolveRequests(left, right []credentialResolveRequest) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}

func TestApplicationEnforcesWorkspaceScope(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	_, err := application.SubmitTurn(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "test", IdempotencyKey: "key"})
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("SubmitTurn error = %v", err)
	}
}

func TestApplicationAuthorizesConversationBeforeListingSessionFiles(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	if err := application.SetConversationWorkspace(workspace); err != nil {
		t.Fatal(err)
	}
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "first", IdempotencyKey: "files-first"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := application.ListConversationFiles(t.Context(), principal, "workspace-a", accepted.Conversation.ID, conversationworkspace.ScopeInputs)
	if err != nil || len(files.Files) != 1 || workspace.prepareCalls != 2 || workspace.listCalls != 1 {
		t.Fatalf("files=%#v prepare=%d list=%d err=%v", files, workspace.prepareCalls, workspace.listCalls, err)
	}
	if _, err = application.ListConversationFiles(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", accepted.Conversation.ID, conversationworkspace.ScopeInputs); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign conversation err=%v", err)
	}
}

func TestApplicationAuthorizesConversationAndUsesPersonalCloneCredential(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	_ = application.SetConversationWorkspace(workspace)
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	_ = application.SetRepositoryCloneCredentialResolver(fakeRepositoryCloneCredentialResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "first", IdempotencyKey: "clone-first"})
	if err != nil {
		t.Fatal(err)
	}
	request := conversationworkspace.RepositoryCloneRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, URL: "https://git.example.test/acme/repo.git", ConnectorID: "gitlab"}
	result, err := application.CloneConversationRepository(t.Context(), principal, request)
	if err != nil || result.Path != "repositories/repo" || workspace.prepareCalls != 2 || workspace.cloneCredential.Token != "personal-secret" {
		t.Fatalf("result=%#v credential=%#v prepare=%d err=%v", result, workspace.cloneCredential, workspace.prepareCalls, err)
	}
}

func TestApplicationRejectsSessionFilesForPlatformAssistantConversation(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	if err := application.SetConversationWorkspace(workspace); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "解释当前页面", IdempotencyKey: "assistant-first", ConversationType: workspaceagent.ConversationTypeAssistantChat, AssistantFeature: workspaceagent.AssistantFeatureAgentBot}
	accepted, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Conversation.Type != workspaceagent.ConversationTypeAssistantChat {
		t.Fatalf("conversation type = %q", accepted.Conversation.Type)
	}
	request.AssistantFeature = workspaceagent.AssistantFeatureWorkflow
	if _, retryErr := application.SubmitTurn(t.Context(), principal, request); !errors.Is(retryErr, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("assistant feature retry error = %v, want %v", retryErr, workspaceagent.ErrIdempotencyConflict)
	}
	_, err = application.ListConversationFiles(t.Context(), principal, "workspace-a", accepted.Conversation.ID, conversationworkspace.ScopeInputs)
	if !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || workspace.prepareCalls != 0 || workspace.listCalls != 0 {
		t.Fatalf("files error=%v prepare=%d list=%d", err, workspace.prepareCalls, workspace.listCalls)
	}
	_, err = application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, Text: "切换为 Agent", IdempotencyKey: "assistant-switch", ConversationType: workspaceagent.ConversationTypeAgentSession})
	if !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("conversation type switch error = %v, want %v", err, workspaceagent.ErrConflict)
	}
}

func TestApplicationAuthorizesConversationBeforeRepositoryReview(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	workspace := &fakeConversationWorkspace{}
	if err := application.SetConversationWorkspace(workspace); err != nil {
		t.Fatal(err)
	}
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	owner := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	agent, err := application.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "review", IdempotencyKey: "repository-review"})
	if err != nil {
		t.Fatal(err)
	}
	if repositories, err := application.ListConversationRepositories(t.Context(), owner, "workspace-a", agent.Conversation.ID); err != nil || len(repositories.Repositories) != 1 || workspace.prepareCalls != 2 || workspace.reviewCalls != 1 {
		t.Fatalf("repositories=%#v prepare=%d review=%d err=%v", repositories, workspace.prepareCalls, workspace.reviewCalls, err)
	}
	if _, err := application.ConversationRepositoryChanges(t.Context(), identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", agent.Conversation.ID, "repo"); !errors.Is(err, workspaceagent.ErrNotFound) || workspace.reviewCalls != 1 {
		t.Fatalf("foreign conversation err=%v review=%d", err, workspace.reviewCalls)
	}
	assistant, err := application.SubmitTurn(t.Context(), owner, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "explain", IdempotencyKey: "assistant-review", ConversationType: workspaceagent.ConversationTypeAssistantChat})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := application.ConversationRepositoryDiff(t.Context(), owner, "workspace-a", assistant.Conversation.ID, "repo", "main.go"); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) || workspace.reviewCalls != 1 {
		t.Fatalf("assistant err=%v review=%d", err, workspace.reviewCalls)
	}
}

func TestApplicationRejectsSwitchingWorkspaceInsideConversation(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a", "workspace-b"}}
	accepted, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "first", IdempotencyKey: "first"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-b", ConversationID: accepted.Conversation.ID, Text: "switch", IdempotencyKey: "second"})
	if !errors.Is(err, workspaceagent.ErrWorkspaceMismatch) {
		t.Fatalf("SubmitTurn() error = %v, want ErrWorkspaceMismatch", err)
	}
}

func TestApplicationFreezesDesignSessionAndRejectsConversationAssetSwitch(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	if err := application.SetDesignSessionAuthorizer(applicationDesignAuthorizer{}); err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "rename", IdempotencyKey: "design-first", DesignSession: &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: 1}})
	if err != nil || first.Turn.DesignSession == nil || first.Turn.DesignSession.ID != "design-session-a" {
		t.Fatalf("first Design Session = %#v, %v", first.Turn.DesignSession, err)
	}
	_, err = application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "switch", IdempotencyKey: "design-second", DesignSession: &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "other", BaseRevision: 1}})
	if !errors.Is(err, workspaceagent.ErrWorkspaceMismatch) {
		t.Fatalf("asset switch error = %v, want ErrWorkspaceMismatch", err)
	}
}

func TestApplicationDesignRetryUsesFrozenAcceptanceBeforeReauthorizingRevision(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	authorizer := &oneShotDesignAuthorizer{}
	_ = application.SetDesignSessionAuthorizer(authorizer)
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	request := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "rename", IdempotencyKey: "design-retry", DesignSession: &workspaceagent.DesignSession{AssetKind: workspaceagent.DesignAssetFlow, AssetName: "delivery", BaseRevision: 1}}
	first, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := application.SubmitTurn(t.Context(), principal, request)
	if err != nil || second.Turn.ID != first.Turn.ID || authorizer.calls != 1 {
		t.Fatalf("retry = %#v, %v; authorizer calls = %d", second, err, authorizer.calls)
	}
}

func TestApplicationNativeDefaultPreservesExplicitModesAndWorkspaceLimit(t *testing.T) {
	for _, tc := range []struct {
		name                                           string
		kind                                           workspaceagent.ConversationType
		preference, explicit, maximum, want, effective workspaceagent.ActionMode
	}{
		{"native default", workspaceagent.ConversationTypeAgentSession, "", "", "", workspaceagent.ActionModeAutomatic, workspaceagent.ActionModeAutomatic},
		{"assistant default", workspaceagent.ConversationTypeAssistantChat, "", "", "", workspaceagent.ActionModeSmartApproval, workspaceagent.ActionModeSmartApproval},
		{"saved preference", workspaceagent.ConversationTypeAgentSession, workspaceagent.ActionModeSmartApproval, "", "", workspaceagent.ActionModeSmartApproval, workspaceagent.ActionModeSmartApproval},
		{"explicit request", workspaceagent.ConversationTypeAgentSession, "", workspaceagent.ActionModeConfirmEach, "", workspaceagent.ActionModeConfirmEach, workspaceagent.ActionModeConfirmEach},
		{"workspace cap", workspaceagent.ConversationTypeAgentSession, "", "", workspaceagent.ActionModeConfirmEach, workspaceagent.ActionModeAutomatic, workspaceagent.ActionModeConfirmEach},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repository := chattest.NewMemoryRepository()
			turns, _ := workspaceagent.New(repository)
			contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
			application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
			modes, _ := workspaceagent.NewActionModeService(repository)
			_ = application.SetActionModeService(modes)
			if tc.preference != "" {
				_, _ = repository.UpdateUserActionMode(t.Context(), "user-a", tc.preference, 0)
			}
			if tc.maximum != "" {
				_, _ = repository.UpdateWorkspaceActionMode(t.Context(), "workspace-a", tc.maximum, 0)
			}
			principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
			accepted, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "apply changes", IdempotencyKey: "native-default", ConversationType: tc.kind, ActionMode: tc.explicit})
			if err != nil || accepted.Conversation.ActionMode != tc.want {
				t.Fatalf("mode=%s error=%v", accepted.Conversation.ActionMode, err)
			}
			settings, err := modes.Settings(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil || settings.EffectiveMode != tc.effective {
				t.Fatalf("effective=%s error=%v", settings.EffectiveMode, err)
			}
			// Changing the user default does not overwrite this conversation.
			preference, _ := repository.GetUserActionMode(t.Context(), "user-a")
			_, _ = repository.UpdateUserActionMode(t.Context(), "user-a", workspaceagent.ActionModeAutomatic, preference.Revision)
			settings, err = modes.Settings(t.Context(), "user-a", "workspace-a", accepted.Conversation.ID)
			if err != nil || settings.RequestedMode != tc.want {
				t.Fatalf("existing mode changed: %#v %v", settings, err)
			}
		})
	}
}

func TestApplicationFreezesUserDefaultAndRequiresWorkspaceAdminForMaximum(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	actionModes, _ := workspaceagent.NewActionModeService(repository)
	_ = application.SetActionModeService(actionModes)
	member := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}, Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}}
	settings, err := application.UpdateActionMode(t.Context(), member, workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", Scope: workspaceagent.ActionModeScopeUserDefault, Mode: workspaceagent.ActionModeAutomatic, ExpectedRevision: 0})
	if err != nil || settings.UserDefault.Mode != workspaceagent.ActionModeAutomatic {
		t.Fatalf("user default = %#v, %v", settings, err)
	}
	accepted, err := application.SubmitTurn(t.Context(), member, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "apply changes", IdempotencyKey: "mode-default"})
	if err != nil || accepted.Conversation.ActionMode != workspaceagent.ActionModeAutomatic || accepted.Conversation.ActionModeRevision != 1 {
		t.Fatalf("conversation = %#v, %v", accepted.Conversation, err)
	}
	_, err = application.UpdateActionMode(t.Context(), member, workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", Scope: workspaceagent.ActionModeScopeWorkspaceMaximum, Mode: workspaceagent.ActionModeConfirmEach, ExpectedRevision: 0})
	if !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("member workspace maximum error = %v", err)
	}
	admin := member
	admin.Memberships = []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceAdmin}}
	settings, err = application.UpdateActionMode(t.Context(), admin, workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", Scope: workspaceagent.ActionModeScopeWorkspaceMaximum, Mode: workspaceagent.ActionModeConfirmEach, ExpectedRevision: 0})
	if err != nil || settings.EffectiveMode != workspaceagent.ActionModeConfirmEach || !settings.LimitedByWorkspace {
		t.Fatalf("admin maximum = %#v, %v", settings, err)
	}
}

func TestApplicationPrepareConversationHonorsExplicitActionModeAndClampsWorkspaceMaximum(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	turns, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(turns, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	actionModes, _ := workspaceagent.NewActionModeService(repository)
	_ = application.SetActionModeService(actionModes)
	_ = application.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	member := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}, Memberships: []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceMember}}}
	admin := member
	admin.Memberships = []identity.Membership{{WorkspaceID: "workspace-a", Role: identity.WorkspaceAdmin}}

	if _, err := application.UpdateActionMode(t.Context(), member, workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", Scope: workspaceagent.ActionModeScopeUserDefault, Mode: workspaceagent.ActionModeSmartApproval, ExpectedRevision: 0}); err != nil {
		t.Fatal(err)
	}
	prepared, err := application.PrepareConversation(t.Context(), member, workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "workspace-a",
		IdempotencyKey: "prepare-auto-1",
		RuntimeID:      "claude",
		ActionMode:     workspaceagent.ActionModeAutomatic,
	})
	if err != nil || prepared.Conversation.ActionMode != workspaceagent.ActionModeAutomatic {
		t.Fatalf("prepared actionMode = %#v, err=%v, want automatic", prepared.Conversation, err)
	}
	if _, err := application.PrepareConversation(t.Context(), member, workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "workspace-a",
		IdempotencyKey: "prepare-auto-1",
		RuntimeID:      "claude",
		ActionMode:     workspaceagent.ActionModeConfirmEach,
	}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("replay with changed actionMode err = %v, want ErrConflict", err)
	}

	if _, err := application.UpdateActionMode(t.Context(), admin, workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", Scope: workspaceagent.ActionModeScopeWorkspaceMaximum, Mode: workspaceagent.ActionModeSmartApproval, ExpectedRevision: 0}); err != nil {
		t.Fatal(err)
	}
	clamped, err := application.PrepareConversation(t.Context(), member, workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "workspace-a",
		IdempotencyKey: "prepare-clamped-2",
		RuntimeID:      "claude",
		ActionMode:     workspaceagent.ActionModeAutomatic,
	})
	if err != nil || clamped.Conversation.ActionMode != workspaceagent.ActionModeSmartApproval {
		t.Fatalf("clamped prepared actionMode = %#v, err=%v, want smart_approval", clamped.Conversation, err)
	}
}

func TestApplicationAllowsSwitchingPreparedRuntimeBeforeFirstTurn(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	_ = application.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	prepared, err := application.PrepareConversation(t.Context(), principal, workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "workspace-a",
		IdempotencyKey: "prepare-before-attachment",
		RuntimeID:      "pi",
	})
	if err != nil || prepared.Conversation.RuntimeID != "pi" {
		t.Fatalf("prepared = %#v err=%v", prepared.Conversation, err)
	}
	first, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "workspace-a",
		ConversationID:   prepared.Conversation.ID,
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "codex",
		Text:             "使用 codex 分析附件",
		IdempotencyKey:   "first-turn-after-attachment",
		ModelRef:         &workspaceagent.ModelRef{GatewayID: "gateway-1", Model: "model-1"},
	})
	if err != nil {
		t.Fatalf("first SubmitTurn after runtime switch failed: %v", err)
	}
	if first.Conversation.RuntimeID != "codex" {
		t.Fatalf("conversation runtime = %q want codex", first.Conversation.RuntimeID)
	}
	if _, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "workspace-a",
		ConversationID:   prepared.Conversation.ID,
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "claude",
		Text:             "第二轮尝试切回 claude",
		IdempotencyKey:   "second-turn-locked",
		ModelRef:         &workspaceagent.ModelRef{GatewayID: "gateway-1", Model: "model-1"},
	}); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("switching runtime after first turn error = %v want ErrConflict", err)
	}
}

func TestApplicationInheritsConversationMCPSelectionAcrossTurnsAndReplay(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "personal-snapshot-1", SHA256: snapshotSHA256}})
	application, _ := workspaceagent.NewApplication(service, contexts, workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "secret", Model: testModelLock.ModelID}})
	_ = application.SetConversationWorkspace(&fakeConversationWorkspace{})
	_ = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})
	_ = application.SetMCPResolver(selectedMCPFixture{servers: []agentbotv1.MCPServer{{Name: "weekly", URL: "https://mcp.example/sse"}}})
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	modelRef := &workspaceagent.ModelRef{GatewayID: testModelLock.GatewayID, Model: testModelLock.LogicalModel}
	initialSelection := &artifactruntime.Selection{
		EnvironmentID: "default",
		Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "mcp-weekly", Version: "0.0.0-save.1"}},
	}
	first, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "workspace-a",
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "codex",
		Text:             "[apigo-weekly](fusion-capability://mcp/mcp-weekly/0.0.0-save.1) 生成周报",
		IdempotencyKey:   "turn-1-with-mcp",
		MCPSelection:     initialSelection,
		ModelRef:         modelRef,
	})
	if err != nil {
		t.Fatalf("first SubmitTurn err = %v", err)
	}
	if first.Conversation.Title != "apigo-weekly 生成周报" {
		t.Fatalf("conversation title = %q, want %q", first.Conversation.Title, "apigo-weekly 生成周报")
	}

	second, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "workspace-a",
		ConversationID:   first.Conversation.ID,
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "codex",
		Text:             "继续补充下周计划",
		IdempotencyKey:   "turn-2-without-mcp",
		MCPSelection:     &artifactruntime.Selection{EnvironmentID: "default", Artifacts: nil},
		ModelRef:         modelRef,
	})
	if err != nil {
		t.Fatalf("second SubmitTurn err = %v", err)
	}
	if second.Turn.MCPSelection == nil || len(second.Turn.MCPSelection.Artifacts) != 1 || second.Turn.MCPSelection.Artifacts[0].ID != "mcp-weekly" {
		t.Fatalf("turn 2 inherited MCPSelection = %#v, want mcp-weekly", second.Turn.MCPSelection)
	}

	replayed, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "workspace-a",
		ConversationID:   first.Conversation.ID,
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "codex",
		Text:             "继续补充下周计划",
		IdempotencyKey:   "turn-2-without-mcp",
		MCPSelection:     nil,
		ModelRef:         modelRef,
	})
	if err != nil || replayed.Turn.ID != second.Turn.ID {
		t.Fatalf("turn 2 replay = %#v, err = %v", replayed.Turn.ID, err)
	}

	if _, err := application.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      "workspace-a",
		ConversationID:   first.Conversation.ID,
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "codex",
		Text:             "继续补充下周计划",
		IdempotencyKey:   "turn-2-without-mcp",
		MCPSelection:     &artifactruntime.Selection{EnvironmentID: "default", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "mcp-other", Version: "1.0.0"}}},
		ModelRef:         modelRef,
	}); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("conflicting replay err = %v, want ErrIdempotencyConflict", err)
	}
}
