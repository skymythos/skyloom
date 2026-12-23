package application

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat/assettools"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestRunStartupStepsStopsAtTheFirstFailureAndKeepsItsCause(t *testing.T) {
	t.Parallel()
	cause := errors.New("port missing")
	ran := []string{}
	err := runStartupSteps(
		startupStep{failStartup(2, "bind first", nil), func() error { ran = append(ran, "first"); return nil }},
		startupStep{failStartup(1, "bind second", nil), func() error { ran = append(ran, "second"); return cause }},
		startupStep{failStartup(2, "bind third", nil), func() error { ran = append(ran, "third"); return nil }},
	)
	if strings.Join(ran, ",") != "first,second" {
		t.Fatalf("ran = %v, want the steps up to the first failure", ran)
	}
	requireStartupFailure(t, err, 1, "bind second")
	if !errors.Is(err, cause) {
		t.Fatalf("failure = %v, want the cause %v", err, cause)
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	if exit := reportStartup(err); !errors.Is(exit, StartupError(1)) {
		t.Fatalf("exit = %v, want StartupError(1)", exit)
	}
	if !strings.Contains(logs.String(), `msg="bind second" error="port missing"`) {
		t.Fatalf("log = %q, want the step message followed by its cause", logs.String())
	}
	if err = runStartupSteps(startupStep{failStartup(2, "bind first", nil), func() error { return nil }}); err != nil {
		t.Fatalf("successful steps returned %v", err)
	}
}

func TestWithStartupCauseReturnsThePlainCauseForOtherErrors(t *testing.T) {
	t.Parallel()
	cause := errors.New("cause")
	got := withStartupCause(errors.New("not a startup failure"), cause)
	if _, isFailure := errors.AsType[*startupFailure](got); isFailure || !errors.Is(got, cause) {
		t.Fatalf("withStartupCause = %v, want the plain cause", got)
	}
	original := failStartup(2, "bind", nil)
	if copied := withStartupCause(original, cause); !errors.Is(copied, cause) || errors.Is(original, cause) {
		t.Fatal("withStartupCause must add the cause to a copy, not to the shared step failure")
	}
}

func TestDevelopmentEndpointsOfKeepsANilServiceNil(t *testing.T) {
	t.Parallel()
	if developmentEndpointsOf(nil) != nil {
		t.Fatal("a nil Development Environment service became a non-nil interface")
	}
	if developmentEndpointsOf(&developmentenvironment.Service{}) == nil {
		t.Fatal("a Development Environment service was dropped")
	}
}

// developmentEndpointsFixture 记录调用并返回固定的端点。
type developmentEndpointsFixture struct {
	err      error
	calls    []string
	target   string
	environs developmentenvironment.Environment
}

func (f *developmentEndpointsFixture) ConversationWorkspaceEndpoint(context.Context, identity.Principal) (string, uint64, error) {
	f.calls = append(f.calls, "current")
	return "http://current", 3, f.err
}

func (f *developmentEndpointsFixture) ConversationWorkspaceEndpointForTarget(_ context.Context, _ identity.Principal, environmentID string, generation uint64) (string, uint64, error) {
	f.calls = append(f.calls, "target")
	f.target = environmentID
	return "http://target", generation, f.err
}

func (f *developmentEndpointsFixture) Get(context.Context, identity.Principal) (developmentenvironment.Environment, error) {
	f.calls = append(f.calls, "get")
	return f.environs, f.err
}

func TestConversationRuntimeResolverResolvesTheCurrentOrPinnedEnvironment(t *testing.T) {
	t.Parallel()
	owner := identity.Principal{SubjectID: "owner"}
	ctx := context.Background()
	if _, err := (conversationRuntimeResolver{}).resolve(ctx, owner); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatalf("no Development Environment service: %v", err)
	}
	endpoints := &developmentEndpointsFixture{}
	resolver := conversationRuntimeResolver{development: endpoints}
	if _, err := resolver.resolve(executionenvironment.WithMachine(ctx, "machine-1"), owner); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatalf("a selected machine must not resolve a cloud runtime: %v", err)
	}
	access, err := resolver.resolve(ctx, owner)
	if err != nil || access.BaseURL != "http://current" || access.Generation != 3 {
		t.Fatalf("current runtime = %+v %v", access, err)
	}
	pinned := executionenvironment.RuntimeConstraint{OwnerID: "owner", Kind: collaboration.ExecutionTargetCloud, EnvironmentID: "env-1", Generation: 9}
	access, err = resolver.resolve(executionenvironment.WithRuntimeConstraint(ctx, pinned), owner)
	if err != nil || access.BaseURL != "http://target" || access.Generation != 9 || endpoints.target != "env-1" {
		t.Fatalf("pinned runtime = %+v %v", access, err)
	}
	foreign := pinned
	foreign.OwnerID = "someone-else"
	if _, err = resolver.resolve(executionenvironment.WithRuntimeConstraint(ctx, foreign), owner); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatalf("a target of another owner: %v", err)
	}
	if strings.Join(endpoints.calls, ",") != "current,target" {
		t.Fatalf("calls = %v, a foreign target must not reach the service", endpoints.calls)
	}
	endpoints.err = developmentenvironment.ErrForbidden
	if _, err = resolver.resolve(ctx, owner); !errors.Is(err, conversationworkspace.ErrForbidden) {
		t.Fatalf("forbidden environment: %v", err)
	}
	endpoints.err = errors.New("down")
	if _, err = resolver.resolve(ctx, owner); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatalf("unavailable environment: %v", err)
	}
}

func TestDevelopmentEndpointAdaptersFailClosedWithoutTheService(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	owner := identity.Principal{SubjectID: "owner"}
	if _, err := (managedEnvironmentReader{}).get(ctx, owner); !errors.Is(err, managedruntime.ErrUnavailable) {
		t.Fatalf("managed environments without a service: %v", err)
	}
	if _, _, err := (targetEndpoint{unavailable: rolememory.ErrUnavailable}).resolve(ctx, owner, "env", 1); !errors.Is(err, rolememory.ErrUnavailable) {
		t.Fatalf("target endpoint without a service: %v", err)
	}

	endpoints := &developmentEndpointsFixture{environs: developmentenvironment.Environment{ID: "env-7"}}
	if environment, err := (managedEnvironmentReader{development: endpoints}).get(ctx, owner); err != nil || environment.ID != "env-7" {
		t.Fatalf("managed environment = %+v %v", environment, err)
	}
	if base, generation, err := (targetEndpoint{development: endpoints}).resolve(ctx, owner, "env-7", 4); err != nil || base != "http://target" || generation != 4 {
		t.Fatalf("target endpoint = %q %d %v", base, generation, err)
	}

}

// workspaceTaskServiceFixture 只实现任务列表；其他方法不应被调用。
type workspaceTaskServiceFixture struct {
	taskcontract.TaskService
	tasks []taskcontract.Snapshot
}

func (f workspaceTaskServiceFixture) List(_ context.Context, query taskcontract.ListQuery) (taskcontract.ListPage, error) {
	start := min((query.Page-1)*query.Size, len(f.tasks))
	end := min(start+query.Size, len(f.tasks))
	return taskcontract.ListPage{Tasks: f.tasks[start:end], Total: len(f.tasks)}, nil
}

func TestWorkspaceTaskOverviewListsOnlyAuthorizedWorkspaces(t *testing.T) {
	t.Parallel()
	overview := workspaceTaskOverview{tasks: workspaceTaskServiceFixture{tasks: []taskcontract.Snapshot{{TaskID: "task-1", Title: "Build", Status: "running", FlowID: "flow-1"}}}}
	if _, err := overview.execute(context.Background(), workspaceagent.QueryToolCall{WorkspaceID: "w"}); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("unauthenticated call: %v", err)
	}
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: "owner", WorkspaceIDs: []string{"w"}})
	if _, err := overview.execute(ctx, workspaceagent.QueryToolCall{WorkspaceID: "other"}); !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("foreign workspace: %v", err)
	}
	raw, err := overview.execute(ctx, workspaceagent.QueryToolCall{WorkspaceID: "w"})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Tasks []workspaceTaskSummary `json:"tasks"`
		Count int                    `json:"count"`
	}
	if err = json.Unmarshal(raw, &result); err != nil || result.Count != 1 || result.Tasks[0] != (workspaceTaskSummary{ID: "task-1", Title: "Build", Status: "running", FlowID: "flow-1"}) {
		t.Fatalf("overview = %s %v", raw, err)
	}
}

type chatConversationBindingFixture struct {
	conversation workspaceagent.Conversation
	err          error
}

func (f chatConversationBindingFixture) GetConversationBinding(context.Context, string, string) (workspaceagent.Conversation, error) {
	return f.conversation, f.err
}

type chatCLIBackendFixture struct{ project, profile string }

func (f *chatCLIBackendFixture) ResolveCLI(_ context.Context, _, _, machine, projectID, profileID string) (*executionmanifest.LocalCLISelection, error) {
	f.project, f.profile = projectID, profileID
	return &executionmanifest.LocalCLISelection{MachineID: machine}, nil
}

type modelLockFixture struct{ err error }

func (f modelLockFixture) LockModel(context.Context, workspaceagent.ModelRef, string) (workspaceagent.ModelLock, error) {
	return workspaceagent.ModelLock{}, f.err
}

func TestExecutionBindingValidatorChecksMachinesAndPlatformModels(t *testing.T) {
	t.Parallel()
	owner := identity.Principal{SubjectID: "owner"}
	cloud := collaboration.ExecutionBinding{RuntimeID: "codex", GatewayID: "g", Model: "m"}
	if err := (executionBindingValidator{models: modelLockFixture{}}).validate(context.Background(), owner, "w", cloud); err != nil {
		t.Fatalf("lockable model: %v", err)
	}
	if err := (executionBindingValidator{models: modelLockFixture{err: errors.New("gone")}}).validate(context.Background(), owner, "w", cloud); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("unlockable model: %v", err)
	}
	local := collaboration.ExecutionBinding{RuntimeID: "codex", LocalCLI: &executionmanifest.LocalCLISelection{}}
	noMachines := executionBindingValidator{models: modelLockFixture{}}
	if err := noMachines.validate(context.Background(), owner, "w", local); err == nil {
		t.Fatal("a local CLI binding without a machine workspace was accepted")
	}
}

type actionModeSettingsFixture struct {
	mode workspaceagent.ActionMode
	err  error
}

func (f actionModeSettingsFixture) Settings(context.Context, string, string, string) (workspaceagent.ActionModeSettings, error) {
	return workspaceagent.ActionModeSettings{EffectiveMode: f.mode}, f.err
}

func TestConversationActionModesAuthorizeOnlyTheEffectiveMode(t *testing.T) {
	t.Parallel()
	owner := identity.Principal{SubjectID: "owner"}
	modes := conversationActionModes{modes: actionModeSettingsFixture{mode: workspaceagent.ActionModeAutomatic}}
	if err := modes.authorize(context.Background(), owner, "w", "c", string(workspaceagent.ActionModeAutomatic)); err != nil {
		t.Fatalf("effective mode: %v", err)
	}
	if err := modes.authorize(context.Background(), owner, "w", "c", string(workspaceagent.ActionModeConfirmEach)); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("other mode: %v", err)
	}
	if mode, err := modes.effective(context.Background(), owner, "w", "c"); err != nil || mode != string(workspaceagent.ActionModeAutomatic) {
		t.Fatalf("effective = %q %v", mode, err)
	}
	failing := errors.New("settings")
	if err := (conversationActionModes{modes: actionModeSettingsFixture{err: failing}}).authorize(context.Background(), owner, "w", "c", ""); !errors.Is(err, failing) {
		t.Fatalf("settings failure: %v", err)
	}
}

type activePrincipalFixture struct{ err error }

func (f activePrincipalFixture) ResolveActivePrincipal(_ context.Context, userID string) (identity.Principal, error) {
	return identity.Principal{SubjectID: userID}, f.err
}

type roleConversationFixture struct{ err error }

func (f roleConversationFixture) AuthorizeRoleAgentConversation(context.Context, identity.Principal, string, string) error {
	return f.err
}

func TestMemberModelAuthorizerRequiresAnActiveUserTheConversationAndItsMode(t *testing.T) {
	t.Parallel()
	automatic := conversationActionModes{modes: actionModeSettingsFixture{mode: workspaceagent.ActionModeAutomatic}}
	mode := string(workspaceagent.ActionModeAutomatic)
	inactive, denied, broken := errors.New("inactive"), errors.New("denied"), errors.New("settings")
	cases := []struct {
		name       string
		authorizer memberModelAuthorizer
		mode       string
		want       error
	}{
		{"allowed", memberModelAuthorizer{principals: activePrincipalFixture{}, chat: roleConversationFixture{}, modes: automatic}, mode, nil},
		{"inactive user", memberModelAuthorizer{principals: activePrincipalFixture{err: inactive}, chat: roleConversationFixture{}, modes: automatic}, mode, inactive},
		{"foreign conversation", memberModelAuthorizer{principals: activePrincipalFixture{}, chat: roleConversationFixture{err: denied}, modes: automatic}, mode, denied},
		{"settings failure", memberModelAuthorizer{principals: activePrincipalFixture{}, chat: roleConversationFixture{}, modes: conversationActionModes{modes: actionModeSettingsFixture{err: broken}}}, mode, broken},
		{"other mode", memberModelAuthorizer{principals: activePrincipalFixture{}, chat: roleConversationFixture{}, modes: automatic}, string(workspaceagent.ActionModeConfirmEach), collaboration.ErrForbidden},
	}
	for _, tc := range cases {
		err := tc.authorizer.authorize(context.Background(), "owner", "w", "c", tc.mode)
		if (tc.want == nil && err != nil) || (tc.want != nil && !errors.Is(err, tc.want)) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestNewSessionCapabilitiesBridgesOnlyAvailableRegistries(t *testing.T) {
	t.Setenv("FUSION_PUBLIC_BASE_URL", "")
	t.Setenv("FUSION_POD_IP", "")
	t.Setenv("FUSION_NATIVE_MACHINES_ENABLED", "true")
	none := newSessionCapabilities("")
	if none.bridge != nil || none.cloud != nil {
		t.Fatalf("capabilities without configuration = %+v", none)
	}
	t.Setenv("FUSION_POD_IP", "10.0.0.8")
	cloud := newSessionCapabilities(":8090")
	if cloud.cloud == nil || cloud.bridge == nil {
		t.Fatalf("capabilities with a Pod IP = %+v", cloud)
	}
}

func TestNewChatAllowlistIsOffWithoutADatabase(t *testing.T) {
	t.Parallel()
	if service, err := newChatAllowlist(nil); service != nil || err != nil {
		t.Fatalf("service=%v err=%v", service, err)
	}
	if larkChatAllowlist(nil) != nil {
		t.Fatal("a missing allowlist produced a typed nil port")
	}
}

// workspaceFlowDesignFixture 记录 Action 模式解析器的绑定。
type workspaceFlowDesignFixture struct {
	err      error
	resolver bool
}

func (f *workspaceFlowDesignFixture) SetActionModeResolver(resolver assettools.ActionModeResolver) error {
	f.resolver = resolver != nil
	return f.err
}

func (*workspaceFlowDesignFixture) AuthorizeDesignSession(_ context.Context, _ identity.Principal, _ string, session workspaceagent.DesignSession) (workspaceagent.DesignSession, error) {
	return session, nil
}

type proposalRepositoryFixture struct {
	workspaceagent.ProposalRepository
}

type actionModeRepositoryFixture struct {
	workspaceagent.ActionModeRepository
}

type developmentQueryFixture struct {
	workspaceagent.DevelopmentEnvironmentQueryService
}

type employeeReaderFixture struct {
	workspaceagent.EmployeeDefinitionReader
}

func TestNewWorkspaceActionServicesReportsEachStage(t *testing.T) {
	t.Parallel()
	proposals, modes, development, employees := proposalRepositoryFixture{}, actionModeRepositoryFixture{}, developmentQueryFixture{}, employeeReaderFixture{}
	_, _, err := newWorkspaceActionServices(nil, modes, &workspaceFlowDesignFixture{}, development, employees)
	requireStartupFailure(t, err, 2, "open Workspace Agent proposal service")
	_, _, err = newWorkspaceActionServices(proposals, nil, &workspaceFlowDesignFixture{}, development, employees)
	requireStartupFailure(t, err, 2, "open Workspace Agent action mode service")
	_, _, err = newWorkspaceActionServices(proposals, modes, &workspaceFlowDesignFixture{err: errors.New("bound")}, development, employees)
	requireStartupFailure(t, err, 2, "bind governed Flow Design action mode resolver")
	_, _, err = newWorkspaceActionServices(proposals, modes, &workspaceFlowDesignFixture{}, nil, employees)
	requireStartupFailure(t, err, 2, "configure Workspace Agent Action Form receipt verifier")
	_, _, err = newWorkspaceActionServices(proposals, modes, &workspaceFlowDesignFixture{}, development, nil)
	requireStartupFailure(t, err, 2, "configure Workspace Agent employee Action Form receipt verifier")
	flowDesign := &workspaceFlowDesignFixture{}
	proposalService, modeService, err := newWorkspaceActionServices(proposals, modes, flowDesign, development, employees)
	if err != nil || proposalService == nil || modeService == nil || !flowDesign.resolver {
		t.Fatalf("action services = %v %v %v, resolver bound %v", proposalService, modeService, err, flowDesign.resolver)
	}
}

func TestNewChatWorkflowToolsReportsEachStage(t *testing.T) {
	t.Parallel()
	proposals, err := workspaceagent.NewProposalService(proposalRepositoryFixture{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = newChatWorkflowTools(workspaceDeps{}, proposals, nil, nil)
	requireStartupFailure(t, err, 2, "configure Chat Workflow task executor")
	tasks := workspaceDeps{tasks: taskcontract.Application{Tasks: workspaceTaskServiceFixture{}}}
	_, err = newChatWorkflowTools(tasks, nil, nil, nil)
	requireStartupFailure(t, err, 2, "bind Chat Workflow task executor")
	_, err = newChatWorkflowTools(tasks, proposals, nil, nil)
	requireStartupFailure(t, err, 2, "configure Chat Workflow tools")
}

func TestBindRoleMemoryFilesReportsEachStageWithoutTheCause(t *testing.T) {
	t.Parallel()
	agents := &roleAgents{}
	err := bindRoleMemoryFiles(roleDeps{}, agents)
	requireStartupFailure(t, err, 2, "configure role contribution files")
	if errors.Unwrap(err) != nil {
		t.Fatalf("the role contribution failure logs its cause: %v", err)
	}
}
