package application

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	capabilityregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	capabilityprovisioner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/capabilityprovisioner"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/userstate"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	sandboxruntime "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// executionResolverFake 实现任务解析函数用到的全部服务接口。字段为非 nil 的错误时对应方法失败。
type executionResolverFake struct {
	blob                                         []byte
	blobErr, principalErr, profileErr, notifyErr error
	bootstrapErr, policyErr, readErr, resolveErr error
	qualityErr, prepareErr, approveErr           error
	notificationsOff                             bool
	lock                                         toolchain.Lock
	policy                                       knowledge.QualityPolicy
	notifications                                []userstate.CreateNotificationRequest
	bound, refreshed                             int
	artifactSelection                            *artifactruntime.Selection
	preparedRequest                              capabilityprovisioner.Request
	frozenWorkspace                              string
}

func (f *executionResolverFake) Open(context.Context, string) (io.ReadCloser, capabilityregistry.Blob, error) {
	if f.blobErr != nil {
		return nil, capabilityregistry.Blob{}, f.blobErr
	}
	return io.NopCloser(bytes.NewReader(f.blob)), capabilityregistry.Blob{}, nil
}

func (f *executionResolverFake) ResolveActivePrincipal(_ context.Context, userID string) (identity.Principal, error) {
	return identity.Principal{SubjectID: userID, WorkspaceIDs: []string{"workspace-1"}}, f.principalErr
}

func (f *executionResolverFake) CanUseWorkspaceOrganization(context.Context, string) error {
	return nil
}

func (f *executionResolverFake) GetAccountProfile(context.Context, identity.Principal) (identity.AccountProfile, error) {
	return identity.AccountProfile{TaskNotifications: !f.notificationsOff}, f.profileErr
}

func (f *executionResolverFake) CreateNotification(_ context.Context, request userstate.CreateNotificationRequest) (userstate.Notification, error) {
	f.notifications = append(f.notifications, request)
	return userstate.Notification{}, f.notifyErr
}

func (f *executionResolverFake) ResolveWorkflow(context.Context, string) (sandboxsettings.Profile, error) {
	return sandboxsettings.Profile{RunnerImage: executionTestRunnerImage, ProviderInstanceID: "cluster-a", Revision: 7}, nil
}

func (f *executionResolverFake) ResolveAgents(context.Context, string) (sandboxsettings.Profile, error) {
	return sandboxsettings.Profile{}, errors.New("agents unavailable")
}

func (f *executionResolverFake) RequireRunnableTaskCluster(context.Context, string) error { return nil }

func (f *executionResolverFake) Bootstrap(context.Context, []toolchain.Release, toolchain.SourceProfile) error {
	return f.bootstrapErr
}

func (f *executionResolverFake) EnsureWorkspacePolicy(context.Context, string, []toolchain.Release, string) (toolchain.WorkspacePolicy, error) {
	return toolchain.WorkspacePolicy{}, f.policyErr
}

func (f *executionResolverFake) Resolve(context.Context, toolchain.ResolveRequest) (toolchain.Lock, error) {
	return f.lock, f.resolveErr
}

func (f *executionResolverFake) ReadFilesAtRevisionForTask(context.Context, gitconnector.ResolvedCredential, string, string, []string) (map[string][]byte, error) {
	return map[string][]byte{}, f.readErr
}

func (f *executionResolverFake) QualityPolicy(context.Context, knowledge.Principal, string) (knowledge.QualityPolicy, error) {
	return f.policy, f.qualityErr
}

func (f *executionResolverFake) BindTaskAccess(context.Context, *knowledge.TaskAccessSigner, knowledge.Principal, string, string, time.Duration, ...string) (knowledge.TaskBinding, error) {
	f.bound++
	return knowledge.TaskBinding{PolicyID: "policy-bound", SHA256: "sha-bound", AccessToken: "token"}, nil
}

func (f *executionResolverFake) RefreshTaskAccess(context.Context, *knowledge.TaskAccessSigner, knowledge.Principal, string, string, string, string, time.Duration, ...string) (knowledge.TaskBinding, error) {
	f.refreshed++
	return knowledge.TaskBinding{PolicyID: "policy-refreshed"}, nil
}

func (f *executionResolverFake) ResolveRuntime(_ context.Context, _ identity.Principal, _, _ string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	f.artifactSelection = selection
	return artifactruntime.Payload{}, nil
}

func (f *executionResolverFake) Prepare(_ context.Context, _ identity.Principal, request capabilityprovisioner.Request) (capabilityprovisioner.Result, error) {
	f.preparedRequest = request
	return capabilityprovisioner.Result{DownloadToken: "download"}, f.prepareErr
}

func (f *executionResolverFake) PrepareFrozen(_ context.Context, _ identity.Principal, workspaceID, _ string, _ sandboxruntime.CapabilityLock) (capabilityprovisioner.Result, error) {
	f.frozenWorkspace = workspaceID
	return capabilityprovisioner.Result{DownloadToken: "frozen"}, f.prepareErr
}

func (f *executionResolverFake) SaveGenerated(context.Context, flowplanner.Snapshot) (planningstore.GeneratedSnapshot, error) {
	return planningstore.GeneratedSnapshot{}, nil
}

func (f *executionResolverFake) GetGenerated(context.Context, string, string, uint64) (planningstore.GeneratedSnapshot, error) {
	return planningstore.GeneratedSnapshot{}, nil
}

func (f *executionResolverFake) ListGenerated(context.Context, string, string) ([]planningstore.GeneratedSnapshot, error) {
	return nil, nil
}

func (f *executionResolverFake) ApproveGenerated(_ context.Context, request planningstore.ApproveRequest) (planningstore.GeneratedSnapshot, error) {
	return planningstore.GeneratedSnapshot{Approved: true, Snapshot: flowplanner.Snapshot{SHA256: request.ExpectedSHA256}}, f.approveErr
}

func newExecutionResolvers(fake *executionResolverFake) taskRuntimeResolvers {
	return taskRuntimeResolvers{
		blobs: fake, accounts: fake, notifications: fake, runtimes: fake, toolchains: fake, repositories: fake,
		knowledge: fake, artifacts: fake, capabilities: fake, plans: fake, taskMountedID: "cluster-a",
	}
}

func executionPrincipalContext(userID string) context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{SubjectID: userID, WorkspaceIDs: []string{"workspace-1"}})
}

func TestTaskResolversNotifyTerminalTasksWhenTheOwnerOptsIn(t *testing.T) {
	t.Parallel()
	fake := &executionResolverFake{}
	resolvers := newExecutionResolvers(fake)
	event := remotetask.TaskTerminalNotification{TaskID: "task-1", OwnerUserID: "user-1", WorkspaceID: "workspace-1", Title: "构建", Status: remotetask.TaskFailed}
	if err := resolvers.notifyTaskTerminal(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	if len(fake.notifications) != 1 || fake.notifications[0].Kind != "task-failed" || fake.notifications[0].Title != "任务「构建」失败" || fake.notifications[0].Link != "/w/workspace-1/tasks/task-1" {
		t.Fatalf("notifications = %+v", fake.notifications)
	}
	event.Status = remotetask.TaskCompleted
	fake.profileErr = errors.New("profile unavailable")
	if err := resolvers.notifyTaskTerminal(t.Context(), event); err != nil || fake.notifications[1].Kind != "task-completed" {
		t.Fatalf("completed = %+v, %v", fake.notifications, err)
	}
	fake.profileErr, fake.notificationsOff = nil, true
	if err := resolvers.notifyTaskTerminal(t.Context(), event); err != nil || len(fake.notifications) != 2 {
		t.Fatalf("opted out = %d, %v", len(fake.notifications), err)
	}
	fake.principalErr = identity.ErrNotFound
	if err := resolvers.notifyTaskTerminal(t.Context(), event); !errors.Is(err, identity.ErrNotFound) {
		t.Fatalf("missing owner err = %v", err)
	}
}

func TestTaskResolversResolveRuntimeOnTheMountedCluster(t *testing.T) {
	t.Parallel()
	resolvers := newExecutionResolvers(&executionResolverFake{})
	selection, err := resolvers.resolveTaskRuntime(t.Context(), remotetask.CreateRequest{WorkspaceID: "workspace-1"})
	if err != nil || selection.ProviderInstanceID != "cluster-a" || selection.Revision != 7 {
		t.Fatalf("selection = %+v, %v", selection, err)
	}
	if _, err = resolvers.resolveTaskRuntime(t.Context(), remotetask.CreateRequest{RuntimeClass: "serverless"}); err == nil {
		t.Fatal("agents runtime error was ignored")
	}
}

func TestTaskResolversResolveToolchainLocks(t *testing.T) {
	t.Parallel()
	fake := &executionResolverFake{lock: toolchain.Lock{SchemaVersion: "v1"}}
	resolvers := newExecutionResolvers(fake)
	runtime := remotetask.RuntimeSelection{RunnerImage: executionTestRunnerImage}
	request := remotetask.CreateRequest{WorkspaceID: "workspace-1"}
	if lock, err := resolvers.resolveTaskToolchain(t.Context(), request, gitconnector.ResolvedCredential{}, "https://git/repo", "abc", runtime); err != nil || lock.SchemaVersion != "v1" {
		t.Fatalf("lock = %+v, %v", lock, err)
	}
	if _, err := resolvers.resolveTaskToolchain(t.Context(), request, gitconnector.ResolvedCredential{}, "https://git/repo", "abc", remotetask.RuntimeSelection{RunnerImage: "runner:latest"}); err == nil {
		t.Fatal("unpinned runner image was accepted")
	}
	fake.lock.SourceProfile.CredentialRef = "secret"
	if _, err := resolvers.resolveTaskToolchain(t.Context(), request, gitconnector.ResolvedCredential{}, "https://git/repo", "abc", runtime); err == nil {
		t.Fatal("enterprise source credential was accepted")
	}
	failures := []*error{&fake.readErr, &fake.policyErr, &fake.bootstrapErr}
	for _, failure := range failures {
		*failure = errors.New("step failed")
		if _, err := resolvers.resolveTaskToolchain(t.Context(), request, gitconnector.ResolvedCredential{}, "https://git/repo", "abc", runtime); err == nil || err.Error() != "step failed" {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestTaskResolversKeepOnlyWorkNodeQualityHooks(t *testing.T) {
	t.Parallel()
	fake := &executionResolverFake{policy: knowledge.QualityPolicy{Enabled: true, Hooks: []knowledge.QualityHook{
		{Phase: "worknode.complete", Enabled: true}, {Phase: "worknode.error", Enabled: false}, {Phase: "task.start", Enabled: true}, {Phase: "worknode.error", Enabled: true},
	}}}
	resolvers := newExecutionResolvers(fake)
	if _, err := resolvers.resolveKnowledgeQualityHooks(t.Context(), "workspace-1"); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("anonymous err = %v", err)
	}
	ctx := executionPrincipalContext("user-1")
	hooks, err := resolvers.resolveKnowledgeQualityHooks(ctx, "workspace-1")
	if err != nil || len(hooks) != 2 || hooks[0].Phase != "worknode.complete" || hooks[1].Phase != "worknode.error" || hooks[0].FailurePolicy != "continue" {
		t.Fatalf("hooks = %+v, %v", hooks, err)
	}
	fake.policy.Enabled = false
	if hooks, err = resolvers.resolveKnowledgeQualityHooks(ctx, "workspace-1"); err != nil || hooks != nil {
		t.Fatalf("disabled hooks = %+v, %v", hooks, err)
	}
	fake.qualityErr = knowledge.ErrInvalid
	if _, err = resolvers.resolveKnowledgeQualityHooks(ctx, "workspace-1"); !errors.Is(err, knowledge.ErrInvalid) {
		t.Fatalf("policy err = %v", err)
	}
}

func TestTaskResolversBindOrRefreshTaskKnowledge(t *testing.T) {
	t.Parallel()
	fake := &executionResolverFake{}
	resolvers := newExecutionResolvers(fake)
	request := remotetask.CreateRequest{CreatedByUserID: "user-1", WorkspaceID: "workspace-1"}
	if _, err := resolvers.resolveTaskKnowledge(executionPrincipalContext("user-2"), request, "task-1"); !errors.Is(err, knowledge.ErrForbidden) {
		t.Fatalf("other user err = %v", err)
	}
	resolution, err := resolvers.resolveTaskKnowledge(executionPrincipalContext("user-1"), request, "task-1")
	if err != nil || fake.bound != 1 || resolution.ProjectID != "workspace-1" || resolution.SnapshotID != "policy-bound" || resolution.AccessToken != "token" {
		t.Fatalf("bound = %+v, %v", resolution, err)
	}
	request.KnowledgeSnapshotID, request.ProjectID = "snapshot-1", "project-1"
	resolution, err = resolvers.resolveTaskKnowledge(executionPrincipalContext("user-1"), request, "task-1")
	if err != nil || fake.refreshed != 1 || resolution.ProjectID != "project-1" || resolution.SnapshotID != "policy-refreshed" {
		t.Fatalf("refreshed = %+v, %v", resolution, err)
	}
}

func TestTaskResolversAuthorizeArtifactsCreationAndFlows(t *testing.T) {
	t.Parallel()
	fake := &executionResolverFake{}
	resolvers := newExecutionResolvers(fake)
	request := remotetask.CreateRequest{CreatedByUserID: "user-1", WorkspaceID: "workspace-1"}
	if _, err := resolvers.resolveArtifactConfiguration(executionPrincipalContext("user-2"), request, "task-1", artifactruntime.Selection{}); !errors.Is(err, identity.ErrAuthenticationFailed) {
		t.Fatalf("other user err = %v", err)
	}
	if _, err := resolvers.resolveArtifactConfiguration(executionPrincipalContext("user-1"), request, "task-1", artifactruntime.Selection{EnvironmentID: "env-1"}); err != nil || fake.artifactSelection == nil || fake.artifactSelection.EnvironmentID != "env-1" {
		t.Fatalf("selection = %+v, %v", fake.artifactSelection, err)
	}
	ctx, err := resolvers.authorizeCreation(context.Background(), request)
	if principal, ok := identity.PrincipalFromContext(ctx); err != nil || !ok || principal.SubjectID != "user-1" {
		t.Fatalf("creation = %+v, %v", principal, err)
	}
	fake.principalErr = identity.ErrNotFound
	if _, err = resolvers.authorizeCreation(context.Background(), request); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("missing creator err = %v", err)
	}
	if approved, flowErr := resolvers.authorizeTaskFlow(t.Context(), flowplanner.Snapshot{SHA256: "sha"}); flowErr != nil || !approved {
		t.Fatalf("approved = %v, %v", approved, flowErr)
	}
}

func TestTaskResolversPrepareCapabilitiesForTheCreator(t *testing.T) {
	t.Parallel()
	fake := &executionResolverFake{}
	resolvers := newExecutionResolvers(fake)
	request := remotetask.CreateRequest{CreatedByUserID: "user-1", WorkspaceID: "workspace-1", FlowID: "flow-1", FlowVersion: "3"}
	if _, err := resolvers.resolveTaskCapabilities(executionPrincipalContext("user-2"), request, "task-1"); !errors.Is(err, capabilityregistry.ErrForbidden) {
		t.Fatalf("other user err = %v", err)
	}
	if _, err := resolvers.refreshTaskCapabilities(executionPrincipalContext("user-2"), request, "task-1", sandboxruntime.CapabilityLock{}); !errors.Is(err, capabilityregistry.ErrForbidden) {
		t.Fatalf("other user refresh err = %v", err)
	}
	ctx := executionPrincipalContext("user-1")
	resolution, err := resolvers.resolveTaskCapabilities(ctx, request, "task-1")
	if err != nil || resolution.DownloadToken != "download" || fake.preparedRequest.TaskID != "task-1" || fake.preparedRequest.FlowVersion != "3" {
		t.Fatalf("resolution = %+v, request = %+v, %v", resolution, fake.preparedRequest, err)
	}
	resolution, err = resolvers.refreshTaskCapabilities(ctx, request, "task-1", sandboxruntime.CapabilityLock{})
	if err != nil || resolution.DownloadToken != "frozen" || fake.frozenWorkspace != "workspace-1" {
		t.Fatalf("frozen = %+v, %v", resolution, err)
	}
	fake.prepareErr = capabilityprovisioner.ErrInvalidConfig
	if _, err = resolvers.resolveTaskCapabilities(ctx, request, "task-1"); !errors.Is(err, capabilityprovisioner.ErrInvalidConfig) {
		t.Fatalf("prepare err = %v", err)
	}
	if _, err = resolvers.refreshTaskCapabilities(ctx, request, "task-1", sandboxruntime.CapabilityLock{}); !errors.Is(err, capabilityprovisioner.ErrInvalidConfig) {
		t.Fatalf("refresh err = %v", err)
	}
}

func TestTaskResolversSelectedCLIDenialUsesTaskPermissionError(t *testing.T) {
	t.Parallel()
	resolvers := newExecutionResolvers(&executionResolverFake{})
	request := remotetask.CreateRequest{CreatedByUserID: "owner", WorkspaceID: "workspace-1", LarkConnectionID: "selected"}
	if _, err := resolvers.authorizeCreation(t.Context(), request); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("CLI denial did not use Task permission boundary: %v", err)
	}
	request.LarkConnectionID = " selected "
	if _, err := resolvers.authorizeCreation(t.Context(), request); !errors.Is(err, taskpolicy.ErrForbidden) {
		t.Fatalf("malformed selection did not fail closed: %v", err)
	}
}

func TestDurableTerminalNotificationChecksRecipientBeforeReplay(t *testing.T) {
	t.Parallel()
	fake := &executionResolverFake{}
	resolver := newExecutionResolvers(fake)
	event := remotetask.TaskTerminalNotification{WorkspaceID: "other", OwnerUserID: "u", TaskID: "task", SourceKey: "terminal:one", Status: remotetask.TaskCompleted}
	if err := resolver.notifyTaskTerminal(t.Context(), event); err != nil || len(fake.notifications) != 0 {
		t.Fatal("revoked user received notification", err)
	}
	event.WorkspaceID = "workspace-1"
	fake.profileErr = errors.New("unavailable")
	if err := resolver.notifyTaskTerminal(t.Context(), event); err == nil || len(fake.notifications) != 0 {
		t.Fatal("missing preference treated as opt-in")
	}
	fake.profileErr = nil
	if err := resolver.notifyTaskTerminal(t.Context(), event); err != nil || len(fake.notifications) != 1 || fake.notifications[0].SourceKey != event.SourceKey {
		t.Fatal("notification key lost", err)
	}
	event.Status, event.Title = remotetask.TaskCanceled, "构建"
	if err := resolver.notifyTaskTerminal(t.Context(), event); err != nil || len(fake.notifications) != 2 || fake.notifications[1].Kind != "task-canceled" || fake.notifications[1].Title != "任务「构建」已取消" {
		t.Fatalf("canceled = %+v, %v", fake.notifications, err)
	}
	fake.principalErr = identity.ErrNotFound
	if err := resolver.notifyTaskTerminal(t.Context(), event); err != nil || len(fake.notifications) != 2 {
		t.Fatalf("missing recipient scheduled for replay: %v", err)
	}
}
