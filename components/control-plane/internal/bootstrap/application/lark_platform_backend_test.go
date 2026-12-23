package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/conversation"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
)

type stubLarkPlatformAssistant struct{}

type stubStreamingPlatformAssistant struct{ snapshots []string }

func (assistant *stubStreamingPlatformAssistant) Respond(context.Context, botchannel.Actor, botchannel.Session, string) (string, error) {
	return "final", nil
}
func (assistant *stubStreamingPlatformAssistant) RespondStreaming(ctx context.Context, _ botchannel.Actor, _ botchannel.Session, _ string, progress func(context.Context, string) error) (string, error) {
	for _, snapshot := range []string{"增", "增量"} {
		assistant.snapshots = append(assistant.snapshots, snapshot)
		if err := progress(ctx, snapshot); err != nil {
			return "", err
		}
	}
	return "增量", nil
}

type stubDevelopmentEnvironments struct {
	values []developmentenvironment.Environment
}

func (stub stubDevelopmentEnvironments) List(context.Context, iam.Principal) ([]developmentenvironment.Environment, error) {
	return append([]developmentenvironment.Environment(nil), stub.values...), nil
}

type stubPersonalMemory struct{}

func (stubPersonalMemory) CreateSnapshot(context.Context, iam.Principal, personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{ID: "snapshot", SHA256: strings.Repeat("a", 64)}, nil
}

type stubWorkspaceModels struct{}

type stubConversationWorkspace struct{}

func (stubConversationWorkspace) Prepare(_ context.Context, _ iam.Principal, workspaceID, conversationID string) (conversationworkspace.Binding, error) {
	return conversationworkspace.Binding{WorkspaceID: workspaceID, ConversationID: conversationID, Path: "/workspace", EnvironmentGeneration: 1}, nil
}
func (stubConversationWorkspace) ListFiles(context.Context, iam.Principal, string, string, conversationworkspace.Scope) (conversationworkspace.FileList, error) {
	return conversationworkspace.FileList{}, nil
}
func (stubConversationWorkspace) ReadFile(context.Context, iam.Principal, string, string, conversationworkspace.Scope, string, int64, int) (conversationworkspace.FileChunk, error) {
	return conversationworkspace.FileChunk{}, nil
}
func (stubConversationWorkspace) CloneRepository(context.Context, iam.Principal, conversationworkspace.RepositoryCloneRequest, conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositoryCloneResult, error) {
	return conversationworkspace.RepositoryCloneResult{}, nil
}

func (stubWorkspaceModels) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return workspaceagent.ModelLock{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, LogicalModel: "model", ProviderID: "openai", ModelID: "model", Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://example.test"}, nil
}

func (stubWorkspaceModels) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://example.test", APIKey: "secret", Model: "model"}, nil
}

func (models stubWorkspaceModels) LockDefaultForRuntime(ctx context.Context, _ string) (workspaceagent.ModelLock, error) {
	return models.Lock(ctx)
}

type stubTasks struct{ values []taskcontract.Snapshot }

func (stub stubTasks) List(_ context.Context, query taskcontract.ListQuery) (taskcontract.ListPage, error) {
	start := min((query.Page-1)*query.Size, len(stub.values))
	end := min(start+query.Size, len(stub.values))
	return taskcontract.ListPage{Tasks: append([]taskcontract.Snapshot(nil), stub.values[start:end]...), Total: len(stub.values)}, nil
}
func (stub stubTasks) Snapshot(_ context.Context, _, id string) (taskcontract.Snapshot, error) {
	for _, value := range stub.values {
		if value.TaskID == id {
			return value, nil
		}
	}
	return taskcontract.Snapshot{}, errors.New("not found")
}
func (stubTasks) RetryCreation(context.Context, string, string) error { return nil }

type recordingTaskControl struct{ canceled string }

func (control *recordingTaskControl) CancelTask(_ context.Context, _, taskID, _, _ string) error {
	control.canceled = taskID
	return nil
}

func (stubLarkPlatformAssistant) Respond(_ context.Context, _ botchannel.Actor, _ botchannel.Session, text string) (string, error) {
	return "answer: " + text, nil
}

func newLarkBackendIdentity(t *testing.T) (*iam.Service, iam.Principal) {
	t.Helper()
	repository := identitytest.NewMemoryRepository()
	service := iam.NewService(repository)
	user, err := service.Bootstrap(t.Context(), iam.BootstrapInput{
		Email: "admin@example.com", DisplayName: "Admin", Password: "correct horse battery staple",
		OrganizationName: "Acme", OrganizationSlug: "acme",
	})
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	principal, err := service.ResolveActivePrincipal(t.Context(), user.ID)
	if err != nil {
		t.Fatalf("ResolveActivePrincipal() error = %v", err)
	}
	return service, principal
}

func newTestWorkspaceApplication(t *testing.T, selectedMachine *string) *workspaceagent.Application {
	t.Helper()
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(stubPersonalMemory{})
	if err != nil {
		t.Fatal(err)
	}
	application, err := workspaceagent.NewApplication(service, contexts, stubWorkspaceModels{})
	if err != nil {
		t.Fatal(err)
	}
	if err = application.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatal(err)
	}
	if err = application.SetConversationWorkspace(stubConversationWorkspace{}); err != nil {
		t.Fatal(err)
	}
	application.ValidateRuntimeTarget = func(ctx context.Context, _ iam.Principal, _, _, _ string) error {
		machineID, _ := executionenvironment.Selected(ctx)
		*selectedMachine = machineID
		if machineID != "" {
			return workspaceagent.ErrAgentServerUnavailable
		}
		return nil
	}

	return application
}

func TestLarkPlatformBackendSelectsOnlyAuthorizedWorkspace(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{},
	}}
	session := botchannel.Session{UserID: principal.SubjectID}

	listed, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "workspace"})
	if err != nil || !strings.Contains(listed.Text, principal.WorkspaceIDs[0]) {
		t.Fatalf("list workspace = %#v, %v", listed, err)
	}
	selected, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "workspace", Args: []string{principal.WorkspaceIDs[0]}})
	if err != nil || selected.Session.WorkspaceID != principal.WorkspaceIDs[0] {
		t.Fatalf("select workspace = %#v, %v", selected, err)
	}
	rejected, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "workspace", Args: []string{"workspace-other"}})
	if err != nil || rejected.Session.WorkspaceID != "" || !strings.Contains(rejected.Text, "无法访问") {
		t.Fatalf("reject workspace = %#v, %v", rejected, err)
	}
}

func TestLarkPlatformBackendReauthorizesEveryOperation(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{},
	}}
	session := botchannel.Session{UserID: principal.SubjectID}

	if _, err := backend.Process(t.Context(), botchannel.Actor{UserID: "different-user"}, session, botchannel.Input{}); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("Process(cross-user) error = %v", err)
	}
	if err := backend.CanDeliver(t.Context(), botchannel.Actor{UserID: "different-user"}, session); !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("CanDeliver(cross-user) error = %v", err)
	}
}

func TestLarkPlatformBackendRestoresLegacyPlatformAssistantWithoutWorkspace(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{},
	}}
	result, err := processLegacyAssistant(backend, t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "如何创建开发机？"})
	if err != nil || result.Text != "answer: 如何创建开发机？" || result.Session.Mode != larkModeAssistant {
		t.Fatalf("Process(assistant) = %#v, %v", result, err)
	}
}

func TestLarkPlatformBackendRestoresLegacyAssistantProgress(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	assistant := &stubStreamingPlatformAssistant{}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: assistant}}
	var published []string
	result, err := processLegacyAssistant(backend, t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID}, botchannel.Input{Text: "question", Progress: func(_ context.Context, snapshot string) error { published = append(published, snapshot); return nil }})
	if err != nil || result.Text != "增量" || strings.Join(published, "|") != "增|增量" {
		t.Fatalf("Process()=%#v progress=%q err=%v", result, published, err)
	}
}

func TestLarkPlatformBackendRejectsMissingIdentityDependencies(t *testing.T) {
	t.Parallel()
	backend := &larkPlatformBackend{}
	_, err := backend.Resolve(t.Context(), botchannel.Event{Group: true, SenderID: "ou-user"})
	if !errors.Is(err, conversation.ErrForbidden) {
		t.Fatalf("Resolve(group) error = %v", err)
	}
}

func TestLarkPlatformBackendPlatformEnvironmentNeverBecomesMachineSelection(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	selectedMachine := "not-called"
	application := newTestWorkspaceApplication(t, &selectedMachine)
	environment := developmentenvironment.Environment{ID: "environment-user", OwnerID: principal.SubjectID, Name: "我的开发机", Ready: true, Status: "running"}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: application, Assistant: stubLarkPlatformAssistant{}, Development: stubDevelopmentEnvironments{values: []developmentenvironment.Environment{environment}}, Now: func() time.Time { return time.Unix(10, 0).UTC() },
	}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}
	selected, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "dev-machine", Args: []string{environment.ID}})
	if err != nil || selected.Session.EnvironmentID != environment.ID || selected.Session.MachineID != "" {
		t.Fatalf("select environment = %#v, %v", selected, err)
	}
	submitted, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, selected.Session, botchannel.Input{Text: "检查项目", IdempotencyKey: "message-1"})
	if err != nil || submitted.Execution == nil || selectedMachine != "" || submitted.Execution.MachineID != "" {
		t.Fatalf("submit environment = %#v, selected machine %q, %v", submitted, selectedMachine, err)
	}
}

func TestLarkPlatformBackendRejectsForeignAndUnreadyEnvironment(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	selectedMachine := ""
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{
		Identity: identity, WorkspaceAgent: newTestWorkspaceApplication(t, &selectedMachine), Assistant: stubLarkPlatformAssistant{}, Development: stubDevelopmentEnvironments{values: []developmentenvironment.Environment{
			{ID: "foreign", OwnerID: "other", Ready: true}, {ID: "stopped", OwnerID: principal.SubjectID, Ready: false},
		}},
	}}
	for _, id := range []string{"foreign", "stopped"} {
		result, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0]}, botchannel.Input{Command: "dev-machine", Args: []string{id}})
		if err != nil || result.Session.EnvironmentID != "" || !strings.Contains(result.Text, "未找到本人可用") {
			t.Fatalf("select %s = %#v, %v", id, result, err)
		}
	}
}

func TestLarkPlatformBackendLegacyAssistantHistoryAndStateReset(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}}}
	session := botchannel.Session{UserID: principal.SubjectID}
	for index := 0; index < 20; index++ {
		result, err := processLegacyAssistant(backend, t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Text: "q"})
		if err != nil {
			t.Fatal(err)
		}
		session = result.Session
	}
	if len(session.History) != platformAssistantHistoryLimit {
		t.Fatalf("history len = %d", len(session.History))
	}
	session.WorkspaceID, session.MachineID, session.EnvironmentID, session.ProjectID, session.ConversationID = principal.WorkspaceIDs[0], "machine", "environment", "project", "conversation"
	session.Skills = []botchannel.Skill{{ID: "skill"}}
	session.TaskDraft = &botchannel.TaskDraft{ID: "draft-1", Revision: 1, WorkspaceID: principal.WorkspaceIDs[0]}
	session.LastExecution = &botchannel.Execution{ID: "old"}
	reset, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "new"})
	if err != nil || len(reset.Session.History) != 0 || len(reset.Session.Skills) != 0 || reset.Session.TaskDraft == nil || reset.Session.LastExecution != nil {
		t.Fatalf("new reset = %#v, %v", reset, err)
	}
	switched, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "workspace", Args: []string{principal.WorkspaceIDs[0]}})
	if err != nil || switched.Session.MachineID != "" || switched.Session.EnvironmentID != "" || switched.Session.ProjectID != "" || switched.Session.LastExecution != nil || len(switched.Session.History) != 0 || switched.Session.TaskDraft == nil {
		t.Fatalf("workspace reset = %#v, %v", switched, err)
	}
}

func TestLarkPlatformBackendTaskSelectionReplacesOldExecution(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	control := &recordingTaskControl{}
	task := taskcontract.Snapshot{TaskID: "task-1", WorkspaceID: principal.WorkspaceIDs[0], ProjectID: "project-1", CreatedByUserID: principal.SubjectID, Status: taskcontract.TaskRunning}
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}, Tasks: stubTasks{values: []taskcontract.Snapshot{task}}, TaskControl: control, Now: func() time.Time { return time.Unix(20, 0).UTC() }}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: task.WorkspaceID, ConversationID: "old-conversation", LastExecution: &botchannel.Execution{Kind: "workspace-turn", ID: "old-turn"}}
	selected, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "task", Args: []string{task.TaskID}})
	if err != nil || selected.Session.LastExecution == nil || selected.Session.LastExecution.Kind != "task" || selected.Session.LastExecution.ID != task.TaskID || selected.Session.ConversationID != "" {
		t.Fatalf("select task = %#v, %v", selected, err)
	}
	result, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, selected.Session, botchannel.Input{Command: "result"})
	if err != nil || !strings.Contains(result.Text, task.TaskID) {
		t.Fatalf("task result = %#v, %v", result, err)
	}
	_, err = backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, selected.Session, botchannel.Input{Command: "cancel"})
	if err != nil || control.canceled != task.TaskID {
		t.Fatalf("cancel target = %q, %v", control.canceled, err)
	}
}

func TestLarkPlatformBackendWorkspaceRevocationAllowsEscapeOnly(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: "revoked"}
	err := backend.CanDeliver(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session)
	if !errors.Is(err, botchannel.ErrUnauthorized) {
		t.Fatalf("CanDeliver() error = %v", err)
	}
	escaped, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "assistant"})
	if err != nil || escaped.Session.WorkspaceID != "" || escaped.Session.Mode != larkModeAssistant {
		t.Fatalf("assistant escape = %#v, %v", escaped, err)
	}
	listed, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: "workspace"})
	if err != nil || !strings.Contains(listed.Text, principal.WorkspaceIDs[0]) {
		t.Fatalf("workspace escape = %#v, %v", listed, err)
	}
}

func TestLarkPlatformBackendTaskModeRejectsFrozenSpecificationChanges(t *testing.T) {
	t.Parallel()
	identity, principal := newLarkBackendIdentity(t)
	backend := &larkPlatformBackend{larkPlatformBackendDependencies: larkPlatformBackendDependencies{Identity: identity, WorkspaceAgent: &workspaceagent.Application{}, Assistant: stubLarkPlatformAssistant{}}}
	session := botchannel.Session{UserID: principal.SubjectID, WorkspaceID: principal.WorkspaceIDs[0], Mode: larkModeFusionTask, TargetID: "task-1", LastExecution: &botchannel.Execution{Kind: "task", ID: "task-1"}}
	for _, command := range []string{"project", "new", "clear", "skill-load", "skill-unload"} {
		result, err := backend.Process(t.Context(), botchannel.Actor{UserID: principal.SubjectID}, session, botchannel.Input{Command: command, IdempotencyKey: "request-" + command})
		if err != nil || result.Session.TargetID != session.TargetID || result.Session.LastExecution == nil || result.Session.LastExecution.ID != "task-1" || !strings.Contains(result.Text, "冻结") {
			t.Fatalf("Process(%s) = %#v, %v", command, result, err)
		}
	}
}
