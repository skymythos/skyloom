package remotetask

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"

	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"

	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"

	runnerv1semantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestListRuntimeSnapshotsReturnsOnlyOwnedReadySnapshots(t *testing.T) {
	t.Parallel()
	coordinator := &fakeRuntimeSnapshotCoordinator{listResult: []runtimesnapshot.SnapshotRecord{
		{ID: "ready", Status: runtimesnapshot.SnapshotReady, Manifest: runtimesnapshot.Manifest{TaskID: "task-1", RuntimeGeneration: 1, ExecutionGeneration: 2}},
		{ID: "failed", Status: runtimesnapshot.SnapshotFailed, Manifest: runtimesnapshot.Manifest{TaskID: "task-1", RuntimeGeneration: 1, ExecutionGeneration: 2}},
		{ID: "other-task", Status: runtimesnapshot.SnapshotReady, Manifest: runtimesnapshot.Manifest{TaskID: "task-2", RuntimeGeneration: 1, ExecutionGeneration: 2}},
	}}
	manager := &Manager{runtimeSnapshots: coordinator, records: map[string]persistedRecord{"task-1": {TaskID: "task-1", WorkspaceID: "workspace-1"}}}
	got, err := manager.ListRuntimeSnapshots(t.Context(), "workspace-1", "task-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "ready" {
		t.Fatalf("ready snapshots = %#v", got)
	}
	if _, err := manager.ListRuntimeSnapshots(t.Context(), "other-workspace", "task-1"); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("cross-workspace list error = %v", err)
	}
}

func TestRuntimeRestoreReturnsContractErrors(t *testing.T) {
	t.Parallel()
	manager, provider, _, _, _ := newRestoreTestManager(t)
	record := manager.records["task-restore"]
	record.SandboxDeleted = false
	manager.records[record.TaskID] = record
	request := RestoreTaskRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, SnapshotID: "snapshot-ready", RequestedByUserID: "operator-1", IdempotencyKey: "restore-conflict"}
	if _, err := manager.RestoreRuntime(t.Context(), request); !errors.Is(err, taskcontract.ErrRestoreConflict) {
		t.Fatalf("live runtime restore error = %v, want contract conflict", err)
	}
	manager.runtimeSnapshots = nil
	if _, err := manager.RestoreRuntime(t.Context(), request); !errors.Is(err, taskcontract.ErrRestoreUnavailable) {
		t.Fatalf("unconfigured restore error = %v, want contract unavailable", err)
	}
	if _, err := manager.ListRuntimeSnapshots(t.Context(), record.WorkspaceID, record.TaskID); !errors.Is(err, taskcontract.ErrRestoreUnavailable) {
		t.Fatalf("unconfigured snapshots error = %v, want contract unavailable", err)
	}
	if provider.createCount != 0 {
		t.Fatal("rejected restore created a sandbox")
	}
}

func TestRestoreRuntimeReResolvesPreflightAndPublishesNewGenerationAtomically(t *testing.T) {
	t.Parallel()
	manager, provider, coordinator, runner, oldRoute := newRestoreTestManager(t)
	coordinator.beforeRestore = func() {
		manager.mu.RLock()
		record := manager.records["task-restore"]
		manager.mu.RUnlock()
		if record.Restore == nil || record.Restore.State != RestorePreparing || record.Restore.NewSandbox.TaskID == "" || record.Restore.TargetRuntimeGeneration != 2 {
			t.Fatalf("restore intent before materialization = %#v", record.Restore)
		}
	}
	snapshot, err := manager.RestoreRuntime(t.Context(), RestoreTaskRequest{WorkspaceID: "workspace-1", TaskID: "task-restore", SnapshotID: "snapshot-ready", RequestedByUserID: "operator-1", IdempotencyKey: "restore-key-1"})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.TaskID != "task-restore" || snapshot.ExecutionGeneration != 3 {
		t.Fatalf("restored snapshot = %#v", snapshot)
	}
	if provider.createCount != 1 || provider.boundTaskID != "task-restore" || !provider.sealed {
		t.Fatalf("provider create=%d bind=%q sealed=%t", provider.createCount, provider.boundTaskID, provider.sealed)
	}
	if got := provider.created.Bootstrap.Repository.BaseBranch; got != "main" {
		t.Fatalf("restored repository base branch = %q, want main", got)
	}
	env := provider.created.Bootstrap.Runtime.Env
	for _, value := range []string{"gateway", "2", "coding", "openai", "gpt", "http://gateway.example/v1", "task-restore", "http://knowledge.svc/internal/knowledge", "project-1", "knowledge-1"} {
		if !containsOrdinaryEnv(env, value) {
			t.Fatalf("restored runtime env does not contain %q: %#v", value, env)
		}
	}
	sandboxID := provider.created.SandboxID
	if provider.material["runner:"+sandboxID+":model"][runnerv1semantic.RunnerModelAPIKeyEnv] != "model-secret" || provider.material["runner:"+sandboxID+":model"]["FUSION_LLM_EGRESS_PROXY_TOKEN"] != "" || provider.material["git:"+sandboxID]["FUSION_GIT_TOKEN"] != "git-secret" || provider.material["git:"+sandboxID]["FUSION_GIT_PROXY_TOKEN"] != "" || provider.material["runner:"+sandboxID+":knowledge"]["SKYMYTHOS_CLI_TOKEN"] != "knowledge-secret" || provider.material["materializer:"+sandboxID]["FUSION_CAPABILITY_DOWNLOAD_TOKEN"] != "capability-secret" {
		t.Fatalf("restored secret lease material = %#v", provider.material)
	}
	if coordinator.restoreRequest.SnapshotID != "snapshot-ready" || coordinator.restoreRequest.TaskID != "task-restore" || coordinator.restoreRequest.RuntimeGeneration != 2 || coordinator.restoreRequest.Sandbox.TaskID == "sandbox-old" || coordinator.restoreRequest.Runner == nil {
		t.Fatalf("coordinator Restore request = %#v", coordinator.restoreRequest)
	}
	if runner.restorePreflight.TaskID != "task-restore" || runner.restorePreflight.SnapshotID != "snapshot-ready" || runner.restorePreflight.RuntimeGeneration != 2 || runner.restorePreflight.ExecutionGeneration != 3 {
		t.Fatalf("Runner RestorePreflight request = %#v", runner.restorePreflight)
	}
	manager.mu.RLock()
	record := manager.records["task-restore"]
	manager.mu.RUnlock()
	if record.RuntimeGeneration != 2 || record.SandboxDeleted || record.Sandbox.TaskID == "sandbox-old" || record.Restore == nil || record.Restore.State != RestoreReady {
		t.Fatalf("restored record = %#v", record)
	}
	oldRoute.mu.RLock()
	defer oldRoute.mu.RUnlock()
	if oldRoute.archived || oldRoute.runner == nil || oldRoute.sandbox.TaskID == "sandbox-old" {
		t.Fatalf("published route = %#v", oldRoute)
	}
	manager.mu.RLock()
	beforeAgain := manager.records["task-restore"]
	manager.mu.RUnlock()
	if beforeAgain.Restore == nil || beforeAgain.Restore.State != RestoreReady || beforeAgain.Restore.IdempotencyKey != "restore-key-1" {
		t.Fatalf("record before idempotent restore = %#v", beforeAgain)
	}

	again, err := manager.RestoreRuntime(t.Context(), RestoreTaskRequest{WorkspaceID: "workspace-1", TaskID: "task-restore", SnapshotID: "snapshot-ready", RequestedByUserID: "operator-1", IdempotencyKey: "restore-key-1"})
	if err != nil || again.TaskID != snapshot.TaskID || provider.createCount != 1 {
		t.Fatalf("idempotent restore = %#v err=%v creates=%d", again, err, provider.createCount)
	}
}

func TestRestoreRuntimePreflightFailureRetainsNewSandboxUntilTaskDeletionOrLifecycleExpiry(t *testing.T) {
	t.Parallel()
	manager, provider, _, runner, oldRoute := newRestoreTestManager(t)
	runner.restorePreflightErr = errors.New("DAG digest mismatch")
	_, err := manager.RestoreRuntime(t.Context(), RestoreTaskRequest{WorkspaceID: "workspace-1", TaskID: "task-restore", SnapshotID: "snapshot-ready", RequestedByUserID: "operator-1", IdempotencyKey: "restore-key-failed"})
	if err == nil {
		t.Fatal("RestoreRuntime() succeeded")
	}
	if provider.deleteCount != 0 {
		t.Fatalf("new Sandbox delete count = %d, want 0 after restore failure", provider.deleteCount)
	}
	oldRoute.mu.RLock()
	oldRouteChanged := !oldRoute.archived || oldRoute.sandbox.TaskID != "sandbox-old" || oldRoute.runner != nil
	oldRoute.mu.RUnlock()
	if oldRouteChanged {
		t.Fatalf("old route was changed = %#v", oldRoute)
	}
	record := manager.records["task-restore"]
	if record.Sandbox.TaskID != "sandbox-old" || !record.SandboxDeleted || record.RuntimeGeneration != 1 || record.Restore == nil || record.Restore.State != RestoreFailed || record.Restore.NewSandbox.TaskID == "" || record.Restore.TerminalAt == nil || record.Restore.RetainUntil == nil {
		t.Fatalf("failed restore record = %#v", record)
	}
	failedRestoreSandbox := record.Restore.NewSandbox
	if err := manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); err != nil {
		t.Fatalf("DeleteTask() after failed restore = %v", err)
	}
	if provider.deleteCount != 1 || provider.deletedHandle.TaskID != failedRestoreSandbox.TaskID {
		t.Fatalf("Task deletion removed %#v with %d calls; want failed restore Sandbox %#v", provider.deletedHandle, provider.deleteCount, failedRestoreSandbox)
	}
}

func TestFailedRestoreSandboxIsDeletedOnlyAfterLifecycleExpiry(t *testing.T) {
	t.Parallel()
	manager, provider, _, runner, _ := newRestoreTestManager(t)
	runner.restorePreflightErr = errors.New("DAG digest mismatch")
	_, err := manager.RestoreRuntime(t.Context(), RestoreTaskRequest{WorkspaceID: "workspace-1", TaskID: "task-restore", SnapshotID: "snapshot-ready", RequestedByUserID: "operator-1", IdempotencyKey: "restore-key-expiry"})
	if err == nil {
		t.Fatal("RestoreRuntime() succeeded")
	}
	restore := manager.records["task-restore"].Restore
	if restore == nil || restore.RetainUntil == nil || provider.deleteCount != 0 {
		t.Fatalf("failed restore retention = %#v deletes=%d", restore, provider.deleteCount)
	}
	manager.now = func() time.Time { return restore.RetainUntil.Add(time.Second) }
	manager.sweepRetention()
	if provider.deleteCount != 1 || !manager.records["task-restore"].Restore.SandboxDeleted {
		t.Fatalf("expired failed restore deletes=%d record=%#v", provider.deleteCount, manager.records["task-restore"].Restore)
	}
}

func newRestoreTestManager(t *testing.T) (*Manager, *fakeProvider, *fakeRuntimeSnapshotCoordinator, *fakeRunner, *route) {
	t.Helper()
	now := time.Date(2026, time.August, 12, 17, 0, 0, 0, time.UTC)
	broker := sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })
	provider := &fakeProvider{secretLeases: broker}
	coordinator := &fakeRuntimeSnapshotCoordinator{}
	ready := runtimesnapshot.SnapshotRecord{ID: "snapshot-ready", Status: runtimesnapshot.SnapshotReady, ManifestSHA256: strings.Repeat("a", 64), Manifest: runtimesnapshot.Manifest{TaskID: "task-restore", RuntimeGeneration: 1, ExecutionGeneration: 3, CreatedAt: now}}
	coordinator.listResult = []runtimesnapshot.SnapshotRecord{ready}
	coordinator.verifyResult = ready
	runner := &fakeRunner{snapshot: TaskSnapshot{TaskID: "task-restore", WorkspaceID: "workspace-1", Status: TaskCompleted, ExecutionGeneration: 3}}
	oldSnapshot := runner.snapshot
	oldSnapshot.Runtime.Revision = 1
	ownedOldSnapshot := testOwnedSnapshot(oldSnapshot)
	oldRoute := &route{workspaceID: "workspace-1", sandbox: sandbox.Handle{TaskID: "sandbox-old"}, last: ownedOldSnapshot, archived: true}
	capabilityDigest := strings.Repeat("f", 64)
	capabilityLock := sandbox.CapabilityLock{
		Version:       sandbox.CapabilityLockVersion,
		Skills:        []sandbox.SkillBundleLock{{ID: "public/tdd", SkillName: "tdd", Version: "1.0.0", Digest: "sha256:" + capabilityDigest, BlobRef: capabilityDigest, DownloadURL: "http://control-plane/internal/capabilities/" + capabilityDigest, EntryPoint: "SKILL.md", Required: true}},
		StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "code", Skills: []string{"public/tdd"}}},
	}
	request := CreateRequest{TaskID: "task-restore", WorkspaceID: "workspace-1", ProjectID: "project-1", KnowledgeSnapshotID: "knowledge-1", KnowledgeSnapshotSHA256: strings.Repeat("b", 64), Title: "restore", FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", CreatedByUserID: "user-1", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "coding"}, Runtime: RuntimeSelection{Revision: 1, RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("c", 64), CPURequestMillis: 250, MemoryRequestMiB: 512, CPULimitMillis: 1000, MemoryLimitMiB: 1024, MaxRetentionSeconds: 60}, Git: GitSelection{BaseRevision: strings.Repeat("d", 40)}}
	ownedRequest := testOwnedRequest(request)
	record := persistedRecord{TaskID: request.TaskID, WorkspaceID: request.WorkspaceID, SandboxID: "sandbox-old", Sandbox: oldRoute.sandbox, Request: ownedRequest, Model: ModelSelection{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Profile: "coding", ProviderID: "openai", ModelID: "gpt", Protocol: "openai-responses", ContextWindowTokens: 100000, MaxOutputTokens: 16000}, GatewayAuthority: "gateway.example:80", CapabilityLock: capabilityLock, RuntimeGeneration: 1, ActiveExecutionGeneration: 3, SnapshotID: ready.ID, SnapshotStatus: string(runtimesnapshot.SnapshotReady), SnapshotManifestSHA256: ready.ManifestSHA256, FinalSnapshot: &ownedOldSnapshot, SandboxDeleted: true}
	managerContext, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	repository := newMemoryRecordRepository(record)
	manager := &Manager{
		provider: provider, runtimeSnapshots: coordinator, repository: repository, now: func() time.Time { return now }, ctx: managerContext, cancel: cancel,
		resolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 2, CredentialRevision: 2, Model: "coding", ProviderID: "openai", ModelID: "gpt", BaseURL: "http://gateway.example/v1", Secret: "model-secret"}, nil
		},
		resolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{ConnectorID: "git", ConnectorRevision: 2, CredentialRevision: 2, Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}, Secret: "git-secret"}, nil
		},
		resolveKnowledge: func(context.Context, CreateRequest, string) (KnowledgeResolution, error) {
			return KnowledgeResolution{ProjectID: "project-1", SnapshotID: "knowledge-1", SnapshotSHA256: strings.Repeat("b", 64), AccessToken: "knowledge-secret"}, nil
		},
		refreshCapabilities: func(_ context.Context, _ CreateRequest, _ string, frozen sandbox.CapabilityLock) (CapabilityResolution, error) {
			return CapabilityResolution{Lock: frozen, DownloadToken: "capability-secret"}, nil
		},
		resolveRuntime: func(context.Context) (RuntimeSelection, error) {
			value := ownedRequest.Runtime
			value.Revision = 2
			return value, nil
		},
		dialRunnerAccess: func(sandbox.RunnerAccess, string) (runnerport.Client, error) { return runner, nil },
		tokenKey:         []byte("0123456789abcdef0123456789abcdef"), installationID: "fusion-local", templateRef: "pod-template-v1", secretLeases: broker, secretLeaseTTL: 10 * time.Minute, readyTimeout: time.Second,
		gitProxyAddress: "control-plane:8082", knowledgeBaseURL: "http://knowledge.svc/internal/knowledge", capabilityMaterializerImage: "registry.example/materializer@sha256:" + strings.Repeat("e", 64),
		routes: map[string]*route{request.TaskID: oldRoute}, records: map[string]persistedRecord{request.TaskID: record}, taskOrder: []string{request.TaskID},
	}
	return manager, provider, coordinator, runner, oldRoute
}
