package remotetask

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"
	"time"

	customconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	modelpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/policy"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/recoverytest"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1semantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func testOwnedRequest(value CreateRequest) CreateRequest {
	return value
}

func testOwnedSnapshot(value TaskSnapshot) TaskSnapshot {
	return value
}

func testPollUntil(t *testing.T, timeout, interval time.Duration, check func() bool, onTimeout func()) {
	t.Helper()
	if check() {
		return
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if check() {
				return
			}
		case <-timer.C:
			if check() {
				return
			}
			onTimeout()
			return
		}
	}
}

func waitTaskCreation(t *testing.T, manager *Manager, workspaceID, taskID string) TaskSnapshot {
	t.Helper()
	var result TaskSnapshot
	testPollUntil(t, 5*time.Second, 10*time.Millisecond, func() bool {
		snapshot, err := manager.Snapshot(t.Context(), workspaceID, taskID)
		if err == nil && snapshot.Status != TaskCreating {
			result = snapshot
			return true
		}
		return false
	}, func() {
		snapshot, err := manager.Snapshot(t.Context(), workspaceID, taskID)
		t.Fatalf("task creation did not become terminal/ready: snapshot=%#v err=%v", snapshot, err)
	})
	return result
}

func TestWaitReadyFailsImmediatelyWhenSandboxTerminates(t *testing.T) {
	provider := &fakeProvider{status: sandbox.Status{Phase: sandbox.PhaseFailed}}
	manager := &Manager{provider: provider, readyTimeout: time.Second}
	started := time.Now()
	_, err := manager.waitReady(t.Context(), sandbox.Handle{TaskID: "sandbox-failed"}, "runner-token")
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("waitReady() error = %v, want terminal failed phase", err)
	}
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		t.Fatalf("waitReady() took %s after terminal Sandbox status", elapsed)
	}
}

func TestSnapshotReturnsFrozenViewWhenRunnerIsRetired(t *testing.T) {
	manager := &Manager{}
	frozen := TaskSnapshot{TaskID: "task-terminal", WorkspaceID: "platform-engineering", Status: TaskFailed}
	value := &route{workspaceID: frozen.WorkspaceID, last: frozen}

	snapshot, err := manager.snapshot(t.Context(), value, frozen.WorkspaceID, frozen.TaskID)
	if err != nil || snapshot.TaskID != frozen.TaskID || snapshot.Status != TaskFailed {
		t.Fatalf("snapshot() = %#v, %v", snapshot, err)
	}
}

func TestCreateTaskAcceptsBeforeBlockedProviderAndIsIdempotent(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	providerStarted := make(chan struct{})
	releaseProvider := make(chan struct{})
	provider := &fakeProvider{secretLeases: broker, onCreate: func() {
		select {
		case <-providerStarted:
		default:
			close(providerStarted)
		}
		<-releaseProvider
	}}
	runner := &fakeRunner{snapshot: TaskSnapshot{Status: TaskRunning}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, Repository: newMemoryRecordRepository(), SecretLeases: broker,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: func(_ context.Context, _ string, _ string, requested *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			if requested == nil || requested.ConnectorID != "github-selected" || requested.ConnectorRevision != 0 || requested.CredentialRevision != 0 {
				t.Fatalf("requested Git connector = %#v", requested)
			}
			return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{ConnectorID: requested.ConnectorID, ConnectorRevision: 3, CredentialRevision: 4, Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Secret: "approved-git-secret"}, nil
		}, ResolveGitRevision: testGitRevisionResolver,
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	request := CreateRequest{IdempotencyKey: "ui-submit-42", CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", Title: "async", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Git: GitSelection{ConnectorID: "github-selected"}, Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"}
	started := time.Now()
	taskID, err := manager.createTask(t.Context(), request)
	if err != nil || time.Since(started) > 100*time.Millisecond {
		t.Fatalf("Accept() = %q, %v after %s", taskID, err, time.Since(started))
	}
	select {
	case <-providerStarted:
	case <-time.After(time.Second):
		t.Fatal("creation worker did not reach Provider")
	}
	if snapshot, err := manager.Snapshot(t.Context(), request.WorkspaceID, taskID); err != nil || snapshot.Status != TaskCreating || snapshot.RuntimeAvailable || snapshot.Git.ConnectorID != "github-selected" {
		t.Fatalf("accepted snapshot = %#v, %v", snapshot, err)
	}
	replayCtx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: request.CreatedByUserID, WorkspaceIDs: []string{request.WorkspaceID}})
	replayedID, err := manager.createTask(replayCtx, request)
	if err != nil || replayedID != taskID {
		t.Fatalf("idempotent Accept() = %q, %v; want %q", replayedID, err, taskID)
	}
	conflicting := request
	conflicting.Title = "different intent"
	if _, err := manager.createTask(replayCtx, conflicting); !errors.Is(err, ErrTaskCreationConflict) {
		t.Fatalf("conflicting Accept() error = %v", err)
	}
	close(releaseProvider)
	if snapshot := waitTaskCreation(t, manager, request.WorkspaceID, taskID); snapshot.Status != TaskRunning || snapshot.Creation == nil || snapshot.Creation.Status != CreationSucceeded || snapshot.Creation.Phase != CreationPhaseDone || snapshot.Creation.CompletedAt == nil {
		t.Fatalf("completed async creation history = %#v", snapshot)
	}
}

func TestDeleteTaskRemovesFailedCreationWithoutRuntimeRoute(t *testing.T) {
	now := time.Date(2026, 8, 15, 7, 0, 0, 0, time.UTC)
	taskID := "task-failed-capability"
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	repository := newMemoryRecordRepository(persistedRecord{
		Revision: 1, TaskID: taskID, WorkspaceID: "platform-engineering", SandboxID: "sandbox-failed-capability",
		Request:  CreateRequest{TaskID: taskID, CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", Title: "failed creation", Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"},
		Creation: CreationState{RunID: "creation-failed-capability", Status: CreationFailed, Step: CreationFreezing, Attempts: 1, AcceptedAt: now, UpdatedAt: now, CompletedAt: &now, Failure: &persistedCreationFailure{Code: "capability_not_found", Step: CreationFreezing, Message: "capability blob not found"}},
	})
	provider := &fakeProvider{secretLeases: broker}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, Repository: repository, SecretLeases: broker,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()

	if snapshot, err := manager.Snapshot(t.Context(), "platform-engineering", taskID); err != nil || snapshot.Status != TaskFailed || snapshot.Creation == nil || snapshot.Creation.Failure == nil {
		t.Fatalf("failed creation snapshot = %#v, error = %v", snapshot, err)
	}
	if _, exists := manager.routes[taskID]; exists {
		t.Fatalf("failed creation unexpectedly published a Runtime route")
	}
	if err := manager.Delete(t.Context(), "another-workspace", taskID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("cross-workspace DeleteTask() error = %v, want %v", err, ErrTaskNotFound)
	}
	if _, err := repository.Get(t.Context(), taskID); err != nil {
		t.Fatalf("cross-workspace deletion changed repository record: %v", err)
	}

	if err := manager.Delete(t.Context(), "platform-engineering", taskID); err != nil {
		t.Fatalf("DeleteTask() error = %v", err)
	}
	if provider.deleteCount != 0 {
		t.Fatalf("Provider.Delete() calls = %d, want 0 before Sandbox creation", provider.deleteCount)
	}
	if _, err := repository.Get(t.Context(), taskID); !errors.Is(err, errRecordNotFound) {
		t.Fatalf("deleted repository record error = %v, want %v", err, errRecordNotFound)
	}
}

func TestDeleteTaskUsesPersistedSandboxHandleWithoutRuntimeRoute(t *testing.T) {
	record := persistedRecord{
		Revision: 1, TaskID: "task-failed-after-sandbox", WorkspaceID: "platform-engineering", SandboxID: "sandbox-failed-after-sandbox",
		Sandbox:  sandbox.Handle{ID: "kubernetes:fusion/runner", TaskID: "sandbox-failed-after-sandbox"},
		Creation: CreationState{Status: CreationFailed, Step: CreationWaitingRunner},
	}
	provider := &fakeProvider{}
	manager := &Manager{
		provider: provider, repository: newMemoryRecordRepository(record), ctx: t.Context(),
		records: map[string]persistedRecord{record.TaskID: record}, routes: map[string]*route{},
	}

	if err := manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); err != nil {
		t.Fatalf("DeleteTask() error = %v", err)
	}
	if provider.deleteCount != 1 || provider.deletedHandle.ID != record.Sandbox.ID {
		t.Fatalf("Provider.Delete() calls = %d, handle = %#v", provider.deleteCount, provider.deletedHandle)
	}
}

func TestDeleteTaskPreservesWorkspaceObservabilityRun(t *testing.T) {
	record := persistedRecord{
		Revision: 1, TaskID: "task-observable", WorkspaceID: "platform-engineering", SandboxID: "sandbox-observable",
		Request:  CreateRequest{TaskID: "task-observable", WorkspaceID: "platform-engineering", Title: "Observable task", Repository: "SkyMythos-ai/fusion-harness"},
		Creation: CreationState{Status: CreationFailed, Step: CreationWaitingRunner},
	}
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	manager := &Manager{provider: &fakeProvider{}, repository: newMemoryRecordRepository(record), observabilityRuns: runs, ctx: t.Context(), records: map[string]persistedRecord{record.TaskID: record}, routes: map[string]*route{}}
	var hookWorkspace, hookTask string
	manager.SetTaskDeletedHook(func(_ context.Context, workspaceID, taskID string) error {
		hookWorkspace, hookTask = workspaceID, taskID
		return nil
	})

	if err := manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); err != nil {
		t.Fatal(err)
	}
	if hookWorkspace != record.WorkspaceID || hookTask != record.TaskID {
		t.Fatalf("SetTaskDeletedHook got (%q, %q), want (%q, %q)", hookWorkspace, hookTask, record.WorkspaceID, record.TaskID)
	}
	values, err := manager.ListObservabilityRuns(t.Context(), record.WorkspaceID)
	if err != nil || len(values) != 1 || values[0].TaskID != record.TaskID || values[0].DeletedAt == nil {
		t.Fatalf("runs after Task deletion = %#v, %v", values, err)
	}
	if _, err := manager.Snapshot(t.Context(), record.WorkspaceID, record.TaskID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("GetTask() error = %v, want %v", err, ErrTaskNotFound)
	}
}

func TestDeleteTaskRejectsRunningCreationWithoutRuntimeRoute(t *testing.T) {
	record := persistedRecord{
		Revision: 1, TaskID: "task-creating", WorkspaceID: "platform-engineering", SandboxID: "sandbox-creating",
		Creation: CreationState{Status: CreationRunning, Step: CreationProvisioning},
	}
	provider := &fakeProvider{}
	repository := newMemoryRecordRepository(record)
	manager := &Manager{
		provider: provider, repository: repository, ctx: t.Context(),
		records: map[string]persistedRecord{record.TaskID: record}, routes: map[string]*route{},
	}

	if err := manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); err == nil {
		t.Fatal("DeleteTask() succeeded while creation was running")
	}
	if provider.deleteCount != 0 {
		t.Fatalf("Provider.Delete() calls = %d, want 0", provider.deleteCount)
	}
	if _, err := repository.Get(t.Context(), record.TaskID); err != nil {
		t.Fatalf("running creation record changed: %v", err)
	}
}

func TestDeleteTaskCancelsQueuedCreationBeforeRemovingRecord(t *testing.T) {
	record := persistedRecord{
		TaskID: "task-queued-delete", WorkspaceID: "platform-engineering", SandboxID: "sandbox-queued-delete",
		Request:  CreateRequest{WorkspaceID: "platform-engineering", CreatedByUserID: "user-a", Title: "queued delete"},
		Creation: CreationState{RunID: "creation-queued-delete", Status: CreationQueued, Step: CreationAccepted},
	}
	hash, err := creationRequestSHA256(record.Request)
	if err != nil {
		t.Fatal(err)
	}
	repository := newMemoryRecordRepository()
	accepted, err := repository.AcceptCreation(t.Context(), creationAcceptRequest{
		Record: record, RunID: record.Creation.RunID, IdempotencyKey: "idem-queued-delete", RequestSHA256: hash, InitialStep: string(CreationAccepted),
	})
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{
		provider: &fakeProvider{}, repository: repository, creationRepository: repository, ctx: t.Context(),
		records: map[string]persistedRecord{record.TaskID: accepted.Record}, routes: map[string]*route{},
	}

	if err = manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); err != nil {
		t.Fatalf("DeleteTask() error = %v", err)
	}
	if _, err = repository.Get(t.Context(), record.TaskID); !errors.Is(err, errRecordNotFound) {
		t.Fatalf("deleted queued record error = %v, want %v", err, errRecordNotFound)
	}
	if _, err = repository.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "worker-after-delete", LeaseTTL: time.Minute}); !errors.Is(err, errCreationJobUnavailable) {
		t.Fatalf("deleted creation job was claimable: %v", err)
	}
}

func TestCreationWorkerReconcilesLostProviderResponseWithFrozenSpec(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	provider := &fakeProvider{secretLeases: broker, loseCreateResponseOnce: true}
	runner := &fakeRunner{snapshot: TaskSnapshot{Status: TaskRunning}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, Repository: newMemoryRecordRepository(), SecretLeases: broker,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
		DialRunnerPort:       func(string, string) (runnerport.Client, error) { return runner, nil },
		CreationPollInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	taskID, err := manager.createTask(t.Context(), CreateRequest{IdempotencyKey: "lost-provider-response", CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", Title: "recover", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := waitTaskCreation(t, manager, "platform-engineering", taskID); snapshot.Status != TaskRunning || provider.createCount != 2 {
		t.Fatalf("reconciled creation = %#v creates=%d", snapshot, provider.createCount)
	}
	record, err := manager.repository.Get(t.Context(), taskID)
	if err != nil || record.FrozenLifecycleSpec == nil || record.FrozenLifecycleSpec.SandboxID != provider.created.SandboxID {
		t.Fatalf("frozen recovery record = %#v, %v", record.FrozenLifecycleSpec, err)
	}
}

func TestRuntimeBootstrapOmitsGitCredentialBindingForAnonymousRepository(t *testing.T) {
	manager := &Manager{tokenKey: []byte("test-token-key")}
	pricing := llmcost.Freeze("gateway@2/coding", llmcost.Prices{Input: 1, Output: 2})
	material, err := manager.runtimeBootstrap("workspace-1", "task-1", "sandbox-1", 1, "runner-token", llmgateway.ResolvedModel{Secret: "model-secret", Pricing: pricing}, gitconnector.ResolvedCredential{Anonymous: true}, KnowledgeResolution{}, CapabilityResolution{}, toolchain.Lock{}, "workflow", "flow-1", "run-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := material.git["FUSION_GIT_TOKEN"]; exists {
		t.Fatalf("anonymous Git material must not contain a credential binding: %#v", material.git)
	}
	if len(material.git) != 0 {
		t.Fatalf("anonymous Git material must not contain proxy credentials: %#v", material.git)
	}
	for _, variable := range material.environment {
		if variable.Name == "FUSION_TASK_EGRESS_PROXY_ADDRESS" || variable.Name == "FUSION_TASK_EGRESS_PROXY_TASK" {
			t.Fatalf("task bootstrap must not inject an egress proxy: %#v", material.environment)
		}
	}
	if _, exists := material.model["FUSION_LLM_EGRESS_PROXY_TOKEN"]; exists {
		t.Fatalf("task model material must contain only the direct Gateway credential: %#v", material.model)
	}
	var injectedPricing llmcost.Snapshot
	for _, variable := range material.environment {
		if variable.Name == "FUSION_TASK_MODEL_PRICING_JSON" {
			if err := json.Unmarshal([]byte(variable.Value), &injectedPricing); err != nil {
				t.Fatal(err)
			}
		}
	}
	if injectedPricing != pricing {
		t.Fatalf("frozen pricing injection = %#v, want %#v", injectedPricing, pricing)
	}
}

func TestManagerCreatesAnonymousRepositorySandboxWithoutGitLease(t *testing.T) {
	t.Parallel()
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	provider := &fakeProvider{secretLeases: broker}
	runner := &fakeRunner{snapshot: TaskSnapshot{Status: TaskRunning}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, Repository: newMemoryRecordRepository(), SecretLeases: broker,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{Anonymous: true}, nil
		},
		ResolveGitRevision: testGitRevisionResolver,
		RunnerImage:        "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	taskID, err := manager.createTask(t.Context(), CreateRequest{IdempotencyKey: "anonymous-repository", CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", Title: "anonymous", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := waitTaskCreation(t, manager, "platform-engineering", taskID); snapshot.Status != TaskRunning {
		t.Fatalf("anonymous task creation = %#v", snapshot)
	}
	if provider.created.Bootstrap.Repository.GitLease != nil {
		t.Fatalf("anonymous repository received Git lease: %#v", provider.created.Bootstrap.Repository.GitLease)
	}
}

func TestPublishConfigUsesDirectGitOrigin(t *testing.T) {
	t.Parallel()
	manager := &Manager{gitProxyAddress: "control-plane.fusion.svc:8082", tokenKey: []byte("test-token-key")}
	config := manager.publishConfig(gitconnector.ResolvedCredential{Selection: gitconnector.Selection{Provider: gitconnector.ProviderGitHub}, Secret: "git-secret", BaseURL: "https://github.com", APIBaseURL: "https://api.github.com"})
	if config.GitToken != "git-secret" || config.Provider != "github" || config.BaseURL != "https://github.com" || config.APIBaseURL != "https://api.github.com" {
		t.Fatalf("direct Git publish config = %#v", config)
	}
	if config.ProxyAddress != "" || config.ProxyUser != "" || config.ProxyToken != "" {
		t.Fatalf("direct Git publish config contains proxy credentials: %#v", config)
	}
}

func TestManagerCreatesSandboxAndRoutesTaskOperations(t *testing.T) {
	t.Parallel()
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	repository := newMemoryRecordRepository()
	provider := &fakeProvider{secretLeases: broker, runnerAccess: sandbox.RunnerAccess{Mode: sandbox.RunnerAccessRelay, Endpoint: "http://provider-relay:8088/runners", RouteID: "route-42", Generation: 3}}
	runner := &fakeRunner{taskID: "task-remote", snapshot: TaskSnapshot{TaskID: "task-remote", WorkspaceID: "platform-engineering", Status: TaskRunning}}
	now := time.Date(2026, 8, 11, 1, 0, 0, 0, time.UTC)
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{
				GatewayID: "company", GatewayRevision: 3, CredentialRevision: 4, Model: "coding", ProviderID: "openai", ModelID: "gpt-5", ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: runnerv1semantic.ModelProtocolOpenAIResponses, BaseURL: "http://ai-gateway.tidemind:8080/v1", Secret: "top-secret",
			}, nil
		},
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), ReadyTimeout: time.Second, Repository: repository,
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver, GitProxyAddress: "control-plane.fusion.svc:8082", SecretLeases: broker,
		ResolveTaskRuntime: func(context.Context) (RuntimeSelection, error) {
			return RuntimeSelection{Revision: 7, RunnerImage: "registry.example/fusion@sha256:" + strings.Repeat("b", 64), CPURequestMillis: 500, MemoryRequestMiB: 1024, CPULimitMillis: 3000, MemoryLimitMiB: 4096, MaxRetentionSeconds: 7200}, nil
		},
		ResolveSandbox: func(_ context.Context, request sandboxcatalog.MatchRequest, runtime RuntimeSelection) (sandboxcatalog.Selection, error) {
			if request.WorkspaceID != "platform-engineering" || request.Platform != "linux/"+goruntime.GOARCH {
				t.Fatalf("Sandbox match request = %#v", request)
			}
			reference, digest, ok := strings.Cut(runtime.RunnerImage, "@")
			if !ok {
				t.Fatalf("runtime image is not digest pinned: %q", runtime.RunnerImage)
			}
			return sandboxcatalog.Selection{ProviderID: "fusion-agent-sandbox", ProviderRevision: 2, InstanceID: "fusion-agent-sandbox-local", InstanceRevision: 3, ProtocolVersion: sandboxcatalog.ProtocolVersion, Template: sandboxcatalog.TemplateRef{ID: "fusion-runner", Version: "1.0.0"}, Artifact: sandboxcatalog.RuntimeArtifactRef{Kind: sandboxcatalog.ArtifactOCIImage, Reference: reference, Digest: digest, Platform: "linux/" + goruntime.GOARCH}, RunnerAccessMode: sandboxcatalog.RunnerAccessDirect, Capacity: sandboxcatalog.CapacityAvailable, PolicyRevision: 4, Reasons: []string{"workspace-policy"}}, nil
		},
		Now:                         func() time.Time { return now },
		CapabilityMaterializerImage: "registry.example/fusion/capability-materializer@sha256:" + strings.Repeat("c", 64),
		KnowledgeBaseURL:            "http://fusion-control-plane.fusion.svc:8080/internal/knowledge",
		OTLPExporterEndpoint:        "http://fusion-otel-collector.fusion.svc:4318",
		OTLPExporterProtocol:        "http/protobuf",
		OTELMetricExportInterval:    "5000",
		ResolveTaskKnowledge: func(_ context.Context, request CreateRequest, taskID string) (KnowledgeResolution, error) {
			if request.ProjectID != "" || request.WorkspaceID != "platform-engineering" || taskID == "" || request.KnowledgeSnapshotID != "" {
				t.Fatalf("knowledge resolution input = %#v / %q", request, taskID)
			}
			return KnowledgeResolution{ProjectID: request.WorkspaceID, SnapshotID: "release-set-frozen", SnapshotSHA256: strings.Repeat("d", 64), AccessToken: "knowledge-token"}, nil
		},
		PlanTaskFlow: func(ctx context.Context, request CreateRequest, taskID string) (flowplanner.Snapshot, error) {
			service, _ := flowplanner.New(flowplanner.Config{Agent: remotePlannerAgent{proposal: flowplanner.Proposal{Source: flowplanner.Source{Kind: flowplanner.SourceGenerated}, Explanation: "task-specific", Confidence: 0.95, Risk: flowplanner.RiskLow, WorkNodes: []flowspec.WorkNode{{ID: "code", Title: "Code", Kind: flowspec.WorkNodeGenerated, Prompt: "Implement", Model: "coding", Outputs: []string{"patch"}, Skills: []string{"tdd"}}}}}})
			return service.Plan(ctx, flowplanner.Request{TaskID: taskID, WorkspaceID: request.WorkspaceID, Intent: request.Title, Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}, Skills: []string{"tdd"}, ExecutionCapabilities: request.ExecutionCapabilities}})
		},
		ResolveTaskCapabilities: func(_ context.Context, request CreateRequest, taskID string) (CapabilityResolution, error) {
			if request.WorkspaceID != "platform-engineering" || taskID == "" {
				t.Fatalf("capability resolution input = %#v / %q", request, taskID)
			}
			return CapabilityResolution{DownloadToken: "download-token", Lock: sandbox.CapabilityLock{
				Version:       sandbox.CapabilityLockVersion,
				Skills:        []sandbox.SkillBundleLock{{ID: "public/tdd", SkillName: "tdd", Version: "1.0.0", Digest: "sha256:" + strings.Repeat("a", 64), BlobRef: strings.Repeat("a", 64), DownloadURL: "http://fusion-control-plane.fusion.svc:8080/internal/capabilities/" + strings.Repeat("a", 64), EntryPoint: "SKILL.md", Required: true}},
				StageProfiles: []sandbox.StageCapabilityProfile{{WorkNodeID: "code", Skills: []string{"public/tdd"}}},
			}}, nil
		},
		ResolveSelectedConnector: func(context.Context, string, string, string) (customconnector.SelectedConnection, sandbox.SecretMaterial, error) {
			t.Fatal("task without Connector selection resolved a credential")
			return customconnector.SelectedConnection{}, nil, nil
		},
		DialRunnerAccessPort: func(access sandbox.RunnerAccess, token string) (runnerport.Client, error) {
			if access.Mode != sandbox.RunnerAccessRelay || access.Endpoint != "http://provider-relay:8088/runners" || access.RouteID != "route-42" || access.Generation != 3 || token == "" {
				t.Fatalf("dial access=%#v token=%q", access, token)
			}
			return runner, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	request := CreateRequest{
		WorkspaceID: "platform-engineering", Title: "real task", FlowID: "intelligent", FlowVersion: "auto",
		Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", ModelRef: llmgateway.ModelRef{GatewayID: "company", Model: "coding"}, CreatedByUserID: "user-a",
	}
	taskID, err := manager.createTask(t.Context(), request)
	if err != nil || taskID == "" {
		t.Fatalf("Create() = %q, %v", taskID, err)
	}
	if snapshot := waitTaskCreation(t, manager, request.WorkspaceID, taskID); snapshot.Status != TaskRunning {
		t.Fatalf("created task status = %s, creation = %#v, failure = %#v", snapshot.Status, snapshot.Creation, snapshot.Creation.Failure)
	}
	frozenRuntime, err := manager.RuntimeSnapshot(t.Context(), request.WorkspaceID, taskID)
	if err != nil || frozenRuntime.Selection == nil || frozenRuntime.Selection.InstanceID != "fusion-agent-sandbox-local" || frozenRuntime.SandboxSpecDigest == "" {
		t.Fatalf("RuntimeSnapshot() = %#v, %v", frozenRuntime, err)
	}
	payload, _ := json.Marshal(provider.created)
	if strings.Contains(string(payload), "top-secret") || strings.Contains(string(payload), "custom-oauth-secret") || provider.material["runner:"+provider.created.SandboxID+":model"][runnerv1semantic.RunnerModelAPIKeyEnv] != "top-secret" {
		t.Fatalf("SandboxSpec secret boundary = %s / %#v", payload, provider.material)
	}
	if _, exists := provider.material["runner:"+provider.created.SandboxID+":connectors"]; exists {
		t.Fatalf("custom Connector lease projection = %#v", provider.material)
	}
	if provider.created.Bootstrap.Runtime.Image != "registry.example/fusion@sha256:"+strings.Repeat("b", 64) || provider.created.Resources.Requests["cpu"] != "500m" || provider.created.Resources.Limits["memory"] != "4096Mi" || provider.created.RuntimeRevision != 7 {
		t.Fatalf("runtime profile assembly = %#v", provider.created)
	}
	if len(provider.created.Bootstrap.AccessPorts) != 0 {
		t.Fatalf("unexpected native SSH access ports: %#v", provider.created.Bootstrap.AccessPorts)
	}
	manifest := mustExecutionManifest(t, runner.created)
	if manifest.Spec.Task.Sandbox.Services.CodeServer.Port != 13337 || manifest.Spec.Task.Sandbox.Services.Terminal.Port != 17681 {
		t.Fatalf("runner developer services = %#v", manifest.Spec.Task.Sandbox.Services)
	}
	if provider.material["materializer:"+provider.created.SandboxID]["FUSION_CAPABILITY_DOWNLOAD_TOKEN"] != "download-token" || provider.created.Bootstrap.Capabilities.Skills[0].SkillName != "tdd" || provider.created.Bootstrap.CapabilityMaterializerImage != "registry.example/fusion/capability-materializer@sha256:"+strings.Repeat("c", 64) {
		t.Fatalf("capability assembly = %#v", provider.created)
	}
	if provider.material["runner:"+provider.created.SandboxID+":knowledge"]["SKYMYTHOS_CLI_TOKEN"] != "knowledge-token" || !containsOrdinaryEnv(provider.created.Bootstrap.Runtime.Env, "release-set-frozen") {
		t.Fatalf("knowledge assembly = %#v / %#v", provider.material, provider.created.Bootstrap.Runtime.Env)
	}
	if !containsOrdinaryEnv(provider.created.Bootstrap.Runtime.Env, "http://fusion-otel-collector.fusion.svc:4318") || !containsOrdinaryEnv(provider.created.Bootstrap.Runtime.Env, "http/protobuf") || !containsOrdinaryEnv(provider.created.Bootstrap.Runtime.Env, "5000") || provider.created.Bootstrap.Network.EgressPolicy != sandbox.EgressAllowAll {
		t.Fatalf("OTLP bootstrap = %#v / %#v", provider.created.Bootstrap.Runtime.Env, provider.created.Bootstrap.Network)
	}
	if strings.Contains(string(runner.created.ManifestYAML), "release-set-frozen") {
		t.Fatalf("Runner Manifest must use knowledge-query instead of Knowledge Snapshot: %s", runner.created.ManifestYAML)
	}
	if manifest.Spec.Flow.Source.Name != "generated" || len(manifest.Spec.Flow.WorkNodes) == 0 {
		t.Fatalf("runner received no frozen generated Flow = %#v", runner.created)
	}
	persistedRecords, err := repository.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	waitTaskCreation(t, manager, "platform-engineering", taskID)
	persisted, _ := json.Marshal(persistedRecords)
	if strings.Contains(string(persisted), "knowledge-token") || !strings.Contains(string(persisted), "release-set-frozen") || !strings.Contains(string(persisted), `"sandboxSpec"`) || !strings.Contains(string(persisted), `"policyRevision":4`) {
		t.Fatalf("persisted knowledge boundary = %s", persisted)
	}
	if !provider.sealed {
		t.Fatal("task Secret was not sealed after runner readiness")
	}
	if !containsOrdinaryEnv(provider.created.Bootstrap.Runtime.Env, "http://ai-gateway.tidemind:8080/v1") || provider.material["runner:"+provider.created.SandboxID+":model"][runnerv1semantic.RunnerModelAPIKeyEnv] == "" || provider.material["runner:"+provider.created.SandboxID+":model"]["FUSION_LLM_EGRESS_PROXY_TOKEN"] != "" {
		t.Fatalf("task model assembly = %#v / %#v", provider.created.Bootstrap.Runtime.Env, provider.material)
	}
	if provider.material["git:"+provider.created.SandboxID]["FUSION_GIT_TOKEN"] != "approved-git-secret" || provider.material["git:"+provider.created.SandboxID]["FUSION_GIT_PROXY_TOKEN"] != "" || provider.created.Bootstrap.Repository.BaseBranch != request.BaseBranch || provider.created.Bootstrap.Repository.BaseRevision != strings.Repeat("e", 40) {
		t.Fatalf("approved Git assembly = %#v / %#v", provider.material, provider.created.Bootstrap.Repository)
	}
	if strings.Contains(string(runner.created.ManifestYAML), strings.Repeat("e", 40)) || manifest.Spec.Task.Repository.BaseBranch != "main" {
		t.Fatalf("Runner Manifest contains resolved commit or lost base branch: %s", runner.created.ManifestYAML)
	}
	if provider.boundTaskID != taskID || provider.boundWorkspaceID != request.WorkspaceID {
		t.Fatalf("Bind() = %q/%q", provider.boundWorkspaceID, provider.boundTaskID)
	}
	manager.mu.RLock()
	createdHandle := manager.records[taskID].Sandbox
	manager.mu.RUnlock()
	provider.listed = []sandbox.Handle{createdHandle}
	runtimes, err := manager.ListRuntimeInstances(t.Context(), request.WorkspaceID)
	if err != nil || len(runtimes) != 1 || runtimes[0].TaskID != taskID || runtimes[0].State != "running" || !runtimes[0].Ready {
		t.Fatalf("ListRuntimeInstances() = %#v, %v", runtimes, err)
	}
	snapshot, err := manager.Snapshot(t.Context(), request.WorkspaceID, taskID)
	if err != nil || snapshot.TaskID != taskID {
		t.Fatalf("Snapshot() = %#v, %v", snapshot, err)
	}
	if err := manager.QueueMessage(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: request.CreatedByUserID, WorkspaceIDs: []string{request.WorkspaceID}}), request.WorkspaceID, taskID, "code", "continue"); err != nil || runner.queued != "continue" {
		t.Fatalf("QueueMessage() = %v queued=%q", err, runner.queued)
	}
	if err := manager.PauseTask(t.Context(), request.WorkspaceID, taskID, "user-a"); err != nil {
		t.Fatal(err)
	} else if _, ok := runner.applied.Command.(runnerport.PauseCommand); !ok || runner.applied.RequestedByUserID != "user-a" {
		t.Fatalf("pause command = %#v", runner.applied)
	}
	if err := manager.CancelTask(t.Context(), request.WorkspaceID, taskID, "user-a", "operator request"); err != nil {
		t.Fatal(err)
	} else if command, ok := runner.applied.Command.(runnerport.CancelCommand); !ok || command.Reason != "operator request" || runner.applied.RequestedByUserID != "user-a" {
		t.Fatalf("cancel command = %#v", runner.applied)
	}
	runner.snapshot.Status = TaskCompleted
	terminal, err := manager.Snapshot(t.Context(), request.WorkspaceID, taskID)
	if err != nil || terminal.Status != TaskCompleted || provider.retainUntil.Sub(provider.terminalAt) != 2*time.Hour {
		t.Fatalf("terminal retention = %#v / %v / %s", terminal, err, provider.retainUntil.Sub(provider.terminalAt))
	}
	manager.mu.RLock()
	retainedRecord := manager.records[taskID]
	retainedRoute := manager.routes[taskID]
	manager.mu.RUnlock()
	manager.now = func() time.Time { return provider.retainUntil.Add(time.Second) }
	manager.archiveExpired(taskID, retainedRoute, retainedRecord)
	archived, err := manager.Snapshot(t.Context(), request.WorkspaceID, taskID)
	if err != nil || !provider.deleted || archived.Status != TaskCompleted || archived.Runtime.Revision != 7 {
		t.Fatalf("archived snapshot = %#v deleted=%v err=%v", archived, provider.deleted, err)
	}
}

func TestCapabilityMaterializerImageFor(t *testing.T) {
	t.Parallel()
	configured := "registry.example/fusion/capability-materializer@sha256:" + strings.Repeat("c", 64)
	if got := capabilityMaterializerImageFor(sandbox.CapabilityLock{}, configured); got != "" {
		t.Fatalf("materializer image without Skill capabilities = %q, want empty", got)
	}
	lock := sandbox.CapabilityLock{Skills: []sandbox.SkillBundleLock{{ID: "public/tdd"}}}
	if got := capabilityMaterializerImageFor(lock, configured); got != configured {
		t.Fatalf("materializer image with Skill capabilities = %q, want %q", got, configured)
	}
}

func TestManagerFreezesToolchainAfterGitRevisionAndBeforeSandboxCreate(t *testing.T) {
	provider := &fakeProvider{}
	runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering", Status: TaskRunning}}
	revisionFrozen := false
	resolverCalled := false
	lock := testToolchainLock()
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{}, Provider: provider, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
		return llmgateway.ResolvedModel{GatewayID: "company", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "gpt-5", ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "secret"}, nil
	}, RunnerImage: "registry.example/runner@" + lock.Components[0].RunnerImageDigest, RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: newMemoryRecordRepository(), ResolveGit: testGitResolver, ResolveGitRevision: func(context.Context, gitconnector.ResolvedCredential, string, string) (string, error) {
		revisionFrozen = true
		return lock.RepositoryRevision, nil
	}, ResolveTaskToolchain: func(_ context.Context, _ CreateRequest, _ gitconnector.ResolvedCredential, _ string, revision string, _ RuntimeSelection) (toolchain.Lock, error) {
		if !revisionFrozen || revision != lock.RepositoryRevision {
			t.Fatalf("toolchain resolved before frozen revision")
		}
		resolverCalled = true
		return lock, nil
	}, DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	provider.onCreate = func() {
		if !resolverCalled {
			t.Fatal("sandbox created before toolchain resolver")
		}
	}
	taskID, err := manager.createTask(t.Context(), CreateRequest{CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", FlowID: "test-flow", FlowVersion: "1.0.0", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", ModelRef: llmgateway.ModelRef{GatewayID: "company", Model: "coding"}})
	if err != nil {
		t.Fatal(err)
	}
	waitTaskCreation(t, manager, "platform-engineering", taskID)
	if digest, _ := provider.created.Bootstrap.Toolchain.Digest(); digest == "" {
		t.Fatal("sandbox did not receive toolchain lock")
	}
	snapshot, err := manager.RuntimeSnapshot(t.Context(), "platform-engineering", taskID)
	if err != nil || snapshot.ToolchainDigest == "" {
		t.Fatalf("runtime=%+v err=%v", snapshot, err)
	}
	record, err := manager.repository.(*memoryRecordRepository).record(taskID)
	data, _ := json.Marshal(record)
	if err != nil || !strings.Contains(string(data), LockSchemaMarker()) {
		t.Fatalf("persisted lock missing: %v", err)
	}
}

func LockSchemaMarker() string { return toolchain.LockSchemaVersion }
func testToolchainLock() toolchain.Lock {
	digest := "sha256:" + strings.Repeat("a", 64)
	components := []toolchain.Component{}
	for _, item := range []struct {
		kind        toolchain.Kind
		id, version string
	}{{toolchain.Java, "java-approved", "21.0.11"}, {toolchain.Go, "go-approved", "1.26.5"}, {toolchain.Rust, "rust-approved", "1.89.0"}, {toolchain.Python, "python-approved", "3.13.15"}, {toolchain.NodeJS, "nodejs-approved", "24.19.0"}, {toolchain.Maven, "maven-approved", "3.9.11"}, {toolchain.Gradle, "gradle-approved", "9.0.0"}} {
		components = append(components, toolchain.Component{Kind: item.kind, ReleaseID: item.id, Version: item.version, Platform: "linux/arm64", RunnerImageDigest: digest})
	}
	endpoints := map[toolchain.Kind]string{}
	for _, component := range components {
		endpoints[component.Kind] = "https://packages.example/" + string(component.Kind)
	}
	return toolchain.Lock{SchemaVersion: toolchain.LockSchemaVersion, RepositoryRevision: strings.Repeat("e", 40), PolicyRevision: 1, Platform: "linux/arm64", Components: components, SourceProfile: toolchain.FrozenSourceProfile{ID: "enterprise", Revision: 1, Endpoints: endpoints}}
}

type remotePlannerAgent struct{ proposal flowplanner.Proposal }

func (agent remotePlannerAgent) Propose(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
	return agent.proposal, nil
}

func TestDefaultRunnerAccessDialerAcceptsGRPCRelayRoute(t *testing.T) {
	provider := &fakeProvider{runnerAccess: sandbox.RunnerAccess{Mode: sandbox.RunnerAccessRelay, Endpoint: "https://relay.example", RouteID: "route_42", Generation: 1}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{}, nil
		},
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver, RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: newMemoryRecordRepository(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	runner, err := manager.dialRunnerAccess(provider.runnerAccess, "token")
	if err != nil {
		t.Fatal(err)
	}
	if runner == nil {
		t.Fatal("relay dialer returned nil Runner V1 client")
	}
	closeRunner(runner)
}

func TestManagerRebuildsWithFreshRuntimeSelectionsAndDeletesOriginalTask(t *testing.T) {
	t.Parallel()
	for _, rebuilder := range []string{"user-a", "user-b"} {
		t.Run(rebuilder, func(t *testing.T) {
			provider := &fakeProvider{}
			runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering", Status: TaskRunning}}
			resolveCalls := 0
			repository := newMemoryRecordRepository()
			manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
				Provider: provider,
				ResolveModel: func(_ context.Context, userID string, _ llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
					resolveCalls++
					return llmgateway.ResolvedModel{GatewayID: "company", GatewayRevision: uint64(resolveCalls), CredentialRevision: uint64(resolveCalls), Model: "coding", ProviderID: "openai", ModelID: "gpt-5", ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret-" + userID}, nil
				},
				RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), ReadyTimeout: time.Second, Repository: repository,
				ResolveGit: func(_ context.Context, userID, _ string, _ *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
					selection := gitconnector.Selection{ConnectorID: "github", ConnectorRevision: uint64(resolveCalls), CredentialRevision: uint64(resolveCalls), Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}
					return gitconnector.ResolvedCredential{Selection: selection, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Secret: "git-secret-" + userID}, nil
				},
				ResolveGitRevision: testGitRevisionResolver,
				ResolveTaskRuntime: func(context.Context) (RuntimeSelection, error) {
					return RuntimeSelection{Revision: uint64(resolveCalls), RunnerImage: "registry.example/fusion@sha256:" + strings.Repeat("b", 64), CPURequestMillis: 500, MemoryRequestMiB: 1024, CPULimitMillis: 2000, MemoryLimitMiB: 2048, MaxRetentionSeconds: 3600}, nil
				},
				KnowledgeBaseURL: "http://fusion-control-plane.fusion.svc:8080/internal/knowledge",
				ResolveTaskKnowledge: func(_ context.Context, request CreateRequest, _ string) (KnowledgeResolution, error) {
					return KnowledgeResolution{ProjectID: request.ProjectID, SnapshotID: fmt.Sprintf("snapshot-%d", resolveCalls), SnapshotSHA256: strings.Repeat(fmt.Sprintf("%x", resolveCalls), 64), AccessToken: "knowledge-secret"}, nil
				},
				ResolveTaskPersonalMemory: func(_ context.Context, _ CreateRequest, _ string) (PersonalMemorySnapshot, error) {
					return PersonalMemorySnapshot{SnapshotID: fmt.Sprintf("personal-snapshot-%d", resolveCalls), SHA256: strings.Repeat(fmt.Sprintf("%x", resolveCalls), 64), Entries: []PersonalMemoryEntrySnapshot{{MemoryID: "memory-a", Revision: uint64(resolveCalls), Category: "preference", Title: "Language", Content: "Use Chinese."}}}, nil
				},
				ResolveTaskProjectMemory: func(_ context.Context, request CreateRequest, _ string) (ProjectMemorySnapshot, error) {
					return ProjectMemorySnapshot{SnapshotID: fmt.Sprintf("project-snapshot-%d", resolveCalls), SHA256: strings.Repeat(fmt.Sprintf("%x", resolveCalls), 64), UserID: request.CreatedByUserID, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID, Entries: []ProjectMemoryEntrySnapshot{{MemoryID: "project-rule", Revision: uint64(resolveCalls), Title: "Rule", Content: "Verify."}}}, nil
				},
				DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			defer manager.Close()

			originalID, err := manager.createTask(t.Context(), CreateRequest{
				WorkspaceID: "platform-engineering", ProjectID: "project-a", Title: "rebuild me", FlowID: "feature-delivery", FlowVersion: "1.4.2",
				ExecutableFlow: testExecutableFlow(),
				Repository:     "SkyMythos-ai/fusion-harness", BaseBranch: "main", ModelRef: llmgateway.ModelRef{GatewayID: "company", Model: "coding"}, CreatedByUserID: "user-a",
				Documents: []TaskDocument{{Kind: "prd", Title: "PRD", Source: "Git", URI: "https://example.com/prd", Version: "v1"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			waitTaskCreation(t, manager, "platform-engineering", originalID)
			rebuiltID, err := manager.Rebuild(t.Context(), "platform-engineering", originalID, rebuilder)
			if err != nil {
				t.Fatal(err)
			}
			waitTaskCreation(t, manager, "platform-engineering", rebuiltID)
			if rebuiltID == originalID || resolveCalls != 4 {
				t.Fatalf("Rebuild() = %q after %d resolutions, original %q", rebuiltID, resolveCalls, originalID)
			}
			manager.mu.RLock()
			rebuiltRecord := manager.records[rebuiltID]
			_, originalExists := manager.records[originalID]
			manager.mu.RUnlock()
			if !originalExists || rebuiltRecord.Request.CreatedByUserID != rebuilder || rebuiltRecord.Request.Runtime.Revision != 4 || rebuiltRecord.Request.Git.CredentialRevision != 4 || rebuiltRecord.Request.KnowledgeSnapshotID != "snapshot-4" || rebuiltRecord.Request.PersonalMemory.SnapshotID != "personal-snapshot-4" || rebuiltRecord.Request.PersonalMemory.Entries[0].Revision != 4 || rebuiltRecord.Request.ProjectMemory.SnapshotID != "project-snapshot-4" || rebuiltRecord.Request.ProjectMemory.UserID != rebuilder || len(rebuiltRecord.Request.Documents) != 1 {
				t.Fatalf("rebuilt record = %#v originalExists=%t", rebuiltRecord, originalExists)
			}
			if err := manager.Delete(t.Context(), "platform-engineering", originalID); err != nil {
				t.Fatal(err)
			}
			if provider.deleteCount != 1 {
				t.Fatalf("provider Delete() calls = %d, want 1", provider.deleteCount)
			}
			if _, err := manager.Snapshot(t.Context(), "platform-engineering", originalID); !errors.Is(err, ErrTaskNotFound) {
				t.Fatalf("deleted Snapshot() error = %v", err)
			}
			page, listErr := manager.List(t.Context(), taskcontract.ListQuery{WorkspaceID: "platform-engineering", Page: 1, Size: 100})
			if listErr != nil {
				t.Fatal(listErr)
			}
			remaining := page.Tasks
			if len(remaining) != 1 || remaining[0].TaskID != rebuiltID {
				t.Fatalf("remaining tasks = %#v", remaining)
			}
			persistedRecords, err := repository.List(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			persisted, _ := json.Marshal(persistedRecords)
			if strings.Contains(string(persisted), originalID) || !strings.Contains(string(persisted), rebuiltID) {
				t.Fatalf("persisted routes = %s", persisted)
			}
		})
	}
}

func TestObserveTerminalAtomicallyEnqueuesSuccessfulWorkflowMemoryContribution(t *testing.T) {
	now := time.Date(2026, 8, 24, 9, 0, 0, 0, time.UTC)
	record := persistedRecord{Revision: 1, TaskID: "task-memory", WorkspaceID: "workspace-a", SandboxID: "sandbox-a", ActiveExecutionGeneration: 2, Request: CreateRequest{CreatedByUserID: "user-a", ProjectID: "project-a", FlowID: "feature-delivery", Runtime: RuntimeSelection{MaxRetentionSeconds: 3600}}}
	repository := newMemoryRecordRepository(record)
	content := []byte(`{"apiVersion":"fusion.io/v1alpha1","kind":"MemoryContribution","summary":"Verified rollback."}`)
	runner := &fakeRunner{stageFiles: map[string]runnerport.StageFileChunk{"deliver\x00outputs/memory-contribution.json": {WorkNodeID: "deliver", Scope: runnerport.StageFileArtifacts, Path: "outputs/memory-contribution.json", SizeBytes: int64(len(content)), Digest: "sha256:memory", Content: content, EOF: true}}}
	manager := &Manager{provider: &fakeProvider{}, repository: repository, now: func() time.Time { return now }, ctx: t.Context(), records: map[string]persistedRecord{record.TaskID: record}}
	snapshot := TaskSnapshot{TaskID: record.TaskID, CreatedByUserID: "user-a", WorkspaceID: record.WorkspaceID, ProjectID: "project-a", FlowID: "feature-delivery", Status: TaskCompleted, ExecutionGeneration: 2, WorkNodes: []StageSnapshot{{ID: "deliver", Status: StageCompleted, Attempt: 1, Artifacts: []ArtifactSnapshot{{Name: "memory-contribution.json", Path: "memory-contribution.json", Size: int64(len(content)), SHA256: "sha256:memory"}}}}}

	manager.observeTerminal(t.Context(), record.TaskID, sandbox.Handle{TaskID: record.SandboxID}, runner, snapshot)
	manager.observeTerminal(t.Context(), record.TaskID, sandbox.Handle{TaskID: record.SandboxID}, runner, snapshot)

	if len(repository.contributions) != 1 {
		t.Fatalf("contributions = %#v", repository.contributions)
	}
	for _, delivery := range repository.contributions {
		if delivery.TaskID != record.TaskID || delivery.ProjectID != "project-a" || delivery.ExecutionGeneration != 2 || len(delivery.Artifacts) != 1 || string(delivery.Artifacts[0].Content) != string(content) {
			t.Fatalf("delivery = %#v", delivery)
		}
	}
}

func TestRestartStageNormalizesToResumeAndRefreshesLatestPersonalGitCredentialWithoutPersistingSecret(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{}
	runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering", Status: TaskRunning}}
	resolveCalls := 0
	repository := newMemoryRecordRepository()
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, Recoveries: recoverytest.New(),
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "gpt", ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: func(_ context.Context, userID, repository string, selection *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			resolveCalls++
			if userID != "user-a" || (selection != nil && (selection.ConnectorID != "company-git" || selection.ConnectorRevision != 3)) {
				t.Fatalf("ResolveGit(%q, %q, %#v), want latest user credential", userID, repository, selection)
			}
			connectorRevision := uint64(resolveCalls)
			if selection != nil {
				connectorRevision = selection.ConnectorRevision
			}
			return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{ConnectorID: "company-git", ConnectorRevision: connectorRevision, CredentialRevision: uint64(resolveCalls), Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}, APIBaseURL: "https://api.github.com", Secret: fmt.Sprintf("git-secret-%d", resolveCalls)}, nil
		},
		ResolveGitRevision: testGitRevisionResolver,
		RunnerImage:        "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), ReadyTimeout: time.Second, Repository: repository,
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := manager.createTask(t.Context(), CreateRequest{WorkspaceID: "platform-engineering", Title: "restart", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "coding"}, CreatedByUserID: "user-a"})
	if err != nil {
		t.Fatal(err)
	}
	waitTaskCreation(t, manager, "platform-engineering", taskID)
	runner.snapshot = TaskSnapshot{TaskID: taskID, WorkspaceID: "platform-engineering", Status: TaskFailed, WorkNodes: []StageSnapshot{{ID: "code", Status: StageFailed, Attempt: 1}}}
	if err := manager.RestartStage(t.Context(), ResumeStageInput{WorkspaceID: "platform-engineering", TaskID: taskID, WorkNodeID: "code", CreatedByUserID: "operator", CommandID: "restart-fixed"}); err != nil {
		t.Fatal(err)
	}
	if resolveCalls != 4 || runner.resume.Git.ConnectorRevision != 3 || runner.resume.Git.CredentialRevision != 4 || runner.resume.Publish.GitToken != "git-secret-4" || runner.resume.WorkNodeID != "code" || runner.resume.Directive != nil {
		t.Fatalf("normalized resume request = %#v, legacy restart = %#v, resolveCalls=%d", runner.resume, runner.restart, resolveCalls)
	}
	if runner.applied.RequestedByUserID != "operator" || runner.applied.IdempotencyKey != "restart-fixed" {
		t.Fatalf("restart caller identity changed: %+v", runner.applied)
	}
	if runner.restart.WorkNodeID != "" {
		t.Fatalf("legacy restart command must not be sent: %#v", runner.restart)
	}
	persistedRecord, err := repository.record(taskID)
	if err != nil {
		t.Fatal(err)
	}
	persisted, _ := json.Marshal(persistedRecord)
	if strings.Contains(string(persisted), "git-secret-") {
		t.Fatalf("route state leaked credential: %s", persisted)
	}
}

func TestPublishMergeRequestRefreshesCurrentGitCredentialWithoutPersistingSecret(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{}
	runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering", Status: TaskRunning}, publishResult: runnerport.MergeRequest{Provider: "github", Branch: "fusion/task", URL: "https://github.example/SkyMythos-ai/fusion-harness/pull/42", Number: 42}}
	resolveCalls := 0
	repository := newMemoryRecordRepository()
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "gpt", ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: func(_ context.Context, userID, repository string, selection *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			resolveCalls++
			if userID != "user-a" || selection != nil {
				t.Fatalf("ResolveGit(%q, %q, %#v), want current user credential", userID, repository, selection)
			}
			return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{ConnectorID: "company-git", ConnectorRevision: uint64(resolveCalls), CredentialRevision: uint64(resolveCalls), Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}, APIBaseURL: "https://api.github.com", Secret: fmt.Sprintf("git-secret-%d", resolveCalls)}, nil
		},
		ResolveGitRevision: testGitRevisionResolver,
		RunnerImage:        "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), ReadyTimeout: time.Second, Repository: repository,
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	taskID, err := manager.createTask(t.Context(), CreateRequest{WorkspaceID: "platform-engineering", Title: "publish", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "coding"}, CreatedByUserID: "user-a"})
	if err != nil {
		t.Fatal(err)
	}
	waitTaskCreation(t, manager, "platform-engineering", taskID)
	runner.snapshot = TaskSnapshot{TaskID: taskID, WorkspaceID: "platform-engineering", Status: TaskCompleted}
	result, err := manager.PublishMergeRequest(t.Context(), "platform-engineering", taskID, "user-a")
	if err != nil || result.Number != 42 {
		t.Fatalf("PublishMergeRequest() = %#v, %v", result, err)
	}
	if resolveCalls != 3 || runner.publishRequest.Publish.GitToken != "git-secret-3" || runner.publishRequest.Publish.Provider != "github" {
		t.Fatalf("publish request = %#v, resolveCalls=%d", runner.publishRequest, resolveCalls)
	}
	persistedRecord, err := repository.record(taskID)
	if err != nil {
		t.Fatal(err)
	}
	persisted, _ := json.Marshal(persistedRecord)
	if strings.Contains(string(persisted), "git-secret-") {
		t.Fatalf("route state leaked credential: %s", persisted)
	}
}

func TestResumeStageBuildsContentAddressedDirectiveAndClearsRetention(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{}
	runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering", Status: TaskRunning}}
	repository := newMemoryRecordRepository()
	manager, err := New(t.Context(), Config{Recoveries: recoverytest.New(), AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "gpt", ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{Selection: gitconnector.Selection{ConnectorID: "company-git", ConnectorRevision: 2, CredentialRevision: 2, Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}, Secret: "git-secret"}, nil
		},
		ResolveGitRevision: testGitRevisionResolver,
		RunnerImage:        "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), ReadyTimeout: time.Second, Repository: repository,
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := manager.createTask(t.Context(), CreateRequest{WorkspaceID: "platform-engineering", Title: "resume", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main", ModelRef: llmgateway.ModelRef{GatewayID: "gateway", Model: "coding"}, CreatedByUserID: "user-a"})
	if err != nil {
		t.Fatal(err)
	}
	waitTaskCreation(t, manager, "platform-engineering", taskID)
	deadline := time.Now().UTC().Add(time.Hour)
	manager.mu.Lock()
	record := manager.records[taskID]
	record.TerminalAt = &deadline
	record.RetainUntil = &deadline
	manager.records[taskID] = record
	manager.mu.Unlock()
	if err := manager.ResumeStage(t.Context(), ResumeStageInput{WorkspaceID: "platform-engineering", TaskID: taskID, WorkNodeID: "code", CreatedByUserID: "operator-a", Text: "优先修复并发问题", Markdown: "# 纠正\n\n补齐竞态测试。", Filename: "correction.md"}); err != nil {
		t.Fatal(err)
	}
	directive := runner.resume.Directive
	if directive == nil || directive.CreatedBy != "operator-a" || directive.TargetWorkNodeID != "code" || directive.TextSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(directive.Text))) || directive.MarkdownSHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(directive.Markdown))) {
		t.Fatalf("resume directive = %#v", directive)
	}
	manager.mu.RLock()
	record = manager.records[taskID]
	manager.mu.RUnlock()
	if record.TerminalAt != nil || record.RetainUntil != nil {
		t.Fatalf("resume retained stale deletion deadline: %#v", record)
	}
	persistedRecord, err := repository.record(taskID)
	if err != nil {
		t.Fatal(err)
	}
	persisted, _ := json.Marshal(persistedRecord)
	if strings.Contains(string(persisted), "git-secret") {
		t.Fatalf("route state leaked credential: %s", persisted)
	}
}

func TestCompletionApprovalPortMapsCallerIdempotencyAndGeneration(t *testing.T) {
	runner := &fakeRunner{snapshot: TaskSnapshot{TaskID: "task-approval", WorkspaceID: "payments", ExecutionGeneration: 4}}
	manager := &Manager{routes: map[string]*route{"task-approval": {workspaceID: "payments", runner: runner}}}
	err := manager.DecideCompletionApproval(t.Context(), taskcontract.CompletionApprovalInput{
		WorkspaceID: "payments", TaskID: "task-approval", ApprovalID: "approval-1",
		RequestedByUserID: "reviewer-1", IdempotencyKey: "decision-1",
		ExpectedExecutionGeneration: 4, Decision: taskcontract.CompletionApprovalApprove,
	})
	if err != nil {
		t.Fatal(err)
	}
	command, ok := runner.applied.Command.(runnerport.ApprovalDecisionCommand)
	if !ok || command.ApprovalID != "approval-1" || command.ExpectedExecutionGeneration != 4 || command.Decision != runnerport.ApprovalApprove {
		t.Fatalf("approval command = %#v", runner.applied.Command)
	}
	if runner.applied.RequestedByUserID != "reviewer-1" || runner.applied.IdempotencyKey != "decision-1" {
		t.Fatalf("approval envelope = %#v", runner.applied)
	}
}

func TestRetentionPersistsFinalSnapshotBeforeDeletingSandbox(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 12, 13, 0, 0, 0, time.UTC)
	deadline := now.Add(-time.Second)
	record := persistedRecord{
		TaskID: "task-archive", WorkspaceID: "workspace-1", SandboxID: "sandbox-1",
		Request:                   testOwnedRequest(CreateRequest{Runtime: RuntimeSelection{MaxRetentionSeconds: 60}}),
		ActiveExecutionGeneration: 2, RetentionExecutionGeneration: 2, RetainUntil: &deadline,
	}
	provider := &fakeProvider{}
	repository := newMemoryRecordRepository(record)
	provider.beforeDelete = func() {
		got, err := repository.record(record.TaskID)
		if err != nil {
			t.Fatalf("read deletion intent: %v", err)
		}
		if got.FinalSnapshot == nil || got.FinalSnapshot.ExecutionGeneration != 2 || !got.DeletionPending || got.SandboxDeleted {
			t.Fatalf("state before provider Delete = %#v", got)
		}
	}
	manager := &Manager{
		provider: provider, repository: repository, now: func() time.Time { return now }, ctx: t.Context(),
		records: map[string]persistedRecord{record.TaskID: record},
	}
	value := &route{sandbox: sandbox.Handle{TaskID: "sandbox-1"}, last: testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, ExecutionGeneration: 2})}
	manager.archiveExpired(record.TaskID, value, record)
	if provider.deleteCount != 1 {
		t.Fatalf("provider Delete calls = %d, want 1", provider.deleteCount)
	}
	got, err := repository.record(record.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.SandboxDeleted || got.DeletionPending || got.FinalSnapshot == nil {
		t.Fatalf("state after provider Delete = %#v", got)
	}
}

func TestFailedTaskRetainsSandboxUntilLifecycleExpiry(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 16, 2, 0, 0, 0, time.UTC)
	record := persistedRecord{
		Revision: 1, TaskID: "task-failed-retained", WorkspaceID: "workspace-1", SandboxID: "sandbox-failed-retained",
		Request:                   testOwnedRequest(CreateRequest{Runtime: RuntimeSelection{MaxRetentionSeconds: 60}}),
		Creation:                  CreationState{Status: CreationSucceeded},
		ActiveExecutionGeneration: 1,
	}
	terminal := testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskFailed, ExecutionGeneration: 1, RuntimeAvailable: true})
	handle := sandbox.Handle{ID: "kubernetes:fusion/task-failed-retained", TaskID: record.SandboxID}
	provider := &fakeProvider{}
	repository := newMemoryRecordRepository(record)
	runner := &fakeRunner{snapshot: terminal}
	manager := &Manager{
		provider: provider, repository: repository, now: func() time.Time { return now }, ctx: t.Context(),
		records: map[string]persistedRecord{record.TaskID: record}, taskOrder: []string{record.TaskID},
		routes: map[string]*route{record.TaskID: {workspaceID: record.WorkspaceID, sandbox: handle, runner: runner, last: terminal}},
	}

	manager.observeTerminal(t.Context(), record.TaskID, handle, runner, terminal)
	retained := manager.records[record.TaskID]
	if provider.deleteCount != 0 || retained.TerminalAt == nil || retained.RetainUntil == nil {
		t.Fatalf("failed Task retention = %#v, deletes=%d", retained, provider.deleteCount)
	}
	now = now.Add(59 * time.Second)
	manager.sweepRetention()
	if provider.deleteCount != 0 {
		t.Fatalf("failed Task deleted before lifecycle expiry: %d", provider.deleteCount)
	}
	now = now.Add(2 * time.Second)
	manager.sweepRetention()
	if provider.deleteCount != 1 || !manager.records[record.TaskID].SandboxDeleted {
		t.Fatalf("lifecycle expiry delete=%d record=%#v", provider.deleteCount, manager.records[record.TaskID])
	}
}

func TestSweepRetentionSkipsTaskCreationBeforeRunnerPublication(t *testing.T) {
	record := persistedRecord{
		TaskID: "task-creating", WorkspaceID: "workspace-1", SandboxID: "sandbox-creating",
		Request:  testOwnedRequest(CreateRequest{Runtime: RuntimeSelection{MaxRetentionSeconds: 60}}),
		Creation: CreationState{Status: CreationRunning, Step: CreationProvisioning},
	}
	manager := &Manager{
		provider: &fakeProvider{}, repository: newMemoryRecordRepository(record), now: time.Now, ctx: t.Context(),
		records: map[string]persistedRecord{record.TaskID: record}, taskOrder: []string{record.TaskID},
		routes: map[string]*route{
			record.TaskID: {workspaceID: record.WorkspaceID, sandbox: sandbox.Handle{TaskID: record.SandboxID}, last: initialSnapshot(record)},
		},
	}

	manager.sweepRetention()

	if got := manager.records[record.TaskID]; got.Creation.Status != CreationRunning || got.TerminalAt != nil || got.RetainUntil != nil {
		t.Fatalf("sweepRetention() changed creating Task = %#v", got)
	}
}

func TestSnapshotRejectsRouteBeforeRunnerPublication(t *testing.T) {
	record := persistedRecord{
		TaskID: "task-creating", WorkspaceID: "workspace-1", SandboxID: "sandbox-creating",
		Creation: CreationState{Status: CreationRunning, Step: CreationProvisioning},
	}
	manager := &Manager{
		provider: &fakeProvider{}, now: time.Now,
		records: map[string]persistedRecord{record.TaskID: record},
	}
	value := &route{workspaceID: record.WorkspaceID, sandbox: sandbox.Handle{TaskID: record.SandboxID}, last: initialSnapshot(record)}

	if _, err := manager.snapshot(t.Context(), value, record.WorkspaceID, record.TaskID); err == nil {
		t.Fatal("snapshot() succeeded before Runner publication")
	}
}

func TestRetentionDoesNotDeleteWhenDeletionIntentCannotBePersisted(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 12, 13, 0, 0, 0, time.UTC)
	deadline := now.Add(-time.Second)
	record := persistedRecord{TaskID: "task-archive", WorkspaceID: "workspace-1", SandboxID: "sandbox-1", RetainUntil: &deadline, ActiveExecutionGeneration: 1, RetentionExecutionGeneration: 1}
	provider := &fakeProvider{}
	repository := newMemoryRecordRepository(record)
	repository.saveErr = errors.New("database unavailable")
	manager := &Manager{provider: provider, repository: repository, now: func() time.Time { return now }, ctx: t.Context(), records: map[string]persistedRecord{record.TaskID: record}}
	value := &route{sandbox: sandbox.Handle{TaskID: "sandbox-1"}, last: testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, ExecutionGeneration: 1})}
	manager.archiveExpired(record.TaskID, value, record)
	if provider.deleteCount != 0 {
		t.Fatalf("provider Delete calls = %d, want 0", provider.deleteCount)
	}
	if got := manager.records[record.TaskID]; got.DeletionPending || got.FinalSnapshot != nil || got.SandboxDeleted {
		t.Fatalf("failed persistence changed in-memory record = %#v", got)
	}
}

func TestRetentionDoesNotDeleteUsingAnOlderExecutionGeneration(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 12, 13, 0, 0, 0, time.UTC)
	deadline := now.Add(-time.Second)
	record := persistedRecord{
		TaskID: "task-resumed", WorkspaceID: "workspace-1", SandboxID: "sandbox-1", RetainUntil: &deadline,
		ActiveExecutionGeneration: 2, RetentionExecutionGeneration: 1,
	}
	provider := &fakeProvider{}
	manager := &Manager{provider: provider, repository: newMemoryRecordRepository(record), now: func() time.Time { return now }, ctx: t.Context(), records: map[string]persistedRecord{record.TaskID: record}}
	value := &route{sandbox: sandbox.Handle{TaskID: "sandbox-1"}, last: testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, ExecutionGeneration: 1})}
	manager.archiveExpired(record.TaskID, value, record)
	if provider.deleteCount != 0 {
		t.Fatalf("provider Delete calls = %d, want 0", provider.deleteCount)
	}
}

func TestTerminalCaptureIsVerifiedBeforeDeletingSandbox(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 12, 14, 0, 0, 0, time.UTC)
	provider := &fakeProvider{}
	coordinator := &fakeRuntimeSnapshotCoordinator{}
	managerContext, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	record := persistedRecord{TaskID: "task-snapshot", WorkspaceID: "workspace-1", SandboxID: "sandbox-1", ActiveExecutionGeneration: 2, Request: testOwnedRequest(CreateRequest{Runtime: RuntimeSelection{MaxRetentionSeconds: 60}})}
	manager := &Manager{provider: provider, runtimeSnapshots: coordinator, repository: newMemoryRecordRepository(record), now: func() time.Time { return now }, ctx: managerContext, cancel: cancel, records: map[string]persistedRecord{record.TaskID: record}}
	handle := sandbox.Handle{TaskID: "sandbox-1", ProviderID: "kubernetes"}
	terminal := testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, ExecutionGeneration: 2})
	coordinator.captureResult = runtimesnapshot.SnapshotRecord{Status: runtimesnapshot.SnapshotReady, ManifestSHA256: "manifest-2", Manifest: runtimesnapshot.Manifest{TaskID: record.TaskID, RuntimeGeneration: 1, ExecutionGeneration: 2}}
	coordinator.verifyResult = coordinator.captureResult
	manager.observeTerminal(t.Context(), record.TaskID, handle, &fakeRunner{}, terminal)
	manager.wg.Wait()

	coordinator.mu.Lock()
	capture := coordinator.captureRequest
	coordinator.mu.Unlock()
	if capture.TaskID != record.TaskID || capture.WorkspaceID != record.WorkspaceID || capture.Sandbox.TaskID != handle.TaskID || capture.ExecutionGeneration != 2 || capture.SnapshotID == "" {
		t.Fatalf("Capture request = %#v", capture)
	}
	if capture.Runner == nil {
		t.Fatal("Capture request omitted the source Runner")
	}
	if got := manager.records[record.TaskID]; got.SnapshotStatus != string(runtimesnapshot.SnapshotReady) || got.SnapshotManifestSHA256 != "manifest-2" || got.RetentionExecutionGeneration != 2 {
		t.Fatalf("captured record = %#v", got)
	}

	now = now.Add(61 * time.Second)
	value := &route{sandbox: handle, last: terminal}
	manager.archiveExpired(record.TaskID, value, manager.records[record.TaskID])
	if provider.deleteCount != 1 || coordinator.verifyCount != 1 {
		t.Fatalf("delete=%d verify=%d", provider.deleteCount, coordinator.verifyCount)
	}
}

func TestRetentionFailsClosedWhenReadySnapshotVerificationFails(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 12, 15, 0, 0, 0, time.UTC)
	deadline := now.Add(-time.Second)
	provider := &fakeProvider{}
	coordinator := &fakeRuntimeSnapshotCoordinator{verifyErr: errors.New("manifest blob is unavailable")}
	record := persistedRecord{
		TaskID: "task-snapshot", WorkspaceID: "workspace-1", SandboxID: "sandbox-1",
		ActiveExecutionGeneration: 2, RetentionExecutionGeneration: 2, RetainUntil: &deadline,
		SnapshotID: "snapshot-2", SnapshotStatus: string(runtimesnapshot.SnapshotReady), SnapshotManifestSHA256: "manifest-2",
	}
	manager := &Manager{provider: provider, runtimeSnapshots: coordinator, repository: newMemoryRecordRepository(record), now: func() time.Time { return now }, ctx: t.Context(), records: map[string]persistedRecord{record.TaskID: record}}
	value := &route{sandbox: sandbox.Handle{TaskID: "sandbox-1"}, last: testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, ExecutionGeneration: 2})}
	manager.archiveExpired(record.TaskID, value, record)
	if provider.deleteCount != 0 || coordinator.verifyCount != 1 {
		t.Fatalf("delete=%d verify=%d", provider.deleteCount, coordinator.verifyCount)
	}
	got := manager.records[record.TaskID]
	if got.SnapshotStatus != string(runtimesnapshot.SnapshotFailed) || got.SnapshotRetryCount != 1 || got.SnapshotRetryAt == nil || got.SnapshotFailure == "" || got.DeletionPending {
		t.Fatalf("verification failure record = %#v", got)
	}
}

func TestRetentionFailsClosedWhenRuntimeCaptureFails(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 12, 16, 0, 0, 0, time.UTC)
	provider := &fakeProvider{}
	coordinator := &fakeRuntimeSnapshotCoordinator{captureErr: errors.New("object upload failed")}
	managerContext, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	record := persistedRecord{TaskID: "task-capture-failed", WorkspaceID: "workspace-1", SandboxID: "sandbox-1", ActiveExecutionGeneration: 1, Request: testOwnedRequest(CreateRequest{Runtime: RuntimeSelection{MaxRetentionSeconds: 1}})}
	manager := &Manager{provider: provider, runtimeSnapshots: coordinator, repository: newMemoryRecordRepository(record), now: func() time.Time { return now }, ctx: managerContext, records: map[string]persistedRecord{record.TaskID: record}}
	terminal := testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskFailed, ExecutionGeneration: 1})
	manager.observeTerminal(t.Context(), record.TaskID, sandbox.Handle{TaskID: "sandbox-1"}, &fakeRunner{}, terminal)
	manager.wg.Wait()
	now = now.Add(2 * time.Second)
	value := &route{sandbox: sandbox.Handle{TaskID: "sandbox-1"}, last: terminal}
	manager.archiveExpired(record.TaskID, value, manager.records[record.TaskID])
	if provider.deleteCount != 0 || coordinator.verifyCount != 0 {
		t.Fatalf("delete=%d verify=%d", provider.deleteCount, coordinator.verifyCount)
	}
	got := manager.records[record.TaskID]
	if got.SnapshotStatus != string(runtimesnapshot.SnapshotFailed) || got.SnapshotRetryCount != 1 || got.SnapshotFailure == "" {
		t.Fatalf("capture failure record = %#v", got)
	}
}

func TestRetentionWithSnapshotCoordinatorFailsClosedUntilReadyAndVerified(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, time.August, 12, 13, 0, 0, 0, time.UTC)
	deadline := now.Add(-time.Second)
	record := persistedRecord{TaskID: "task-snapshot", WorkspaceID: "workspace-1", SandboxID: "sandbox-1", RetainUntil: &deadline, ActiveExecutionGeneration: 2, RetentionExecutionGeneration: 2, SnapshotID: "snapshot-1", SnapshotStatus: string(runtimesnapshot.SnapshotFailed)}
	provider := &fakeProvider{}
	coordinator := &fakeRuntimeSnapshots{}
	manager := &Manager{provider: provider, runtimeSnapshots: coordinator, repository: newMemoryRecordRepository(record), now: func() time.Time { return now }, ctx: t.Context(), records: map[string]persistedRecord{record.TaskID: record}}
	value := &route{sandbox: sandbox.Handle{TaskID: "sandbox-1"}, last: testOwnedSnapshot(TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted, ExecutionGeneration: 2})}
	manager.archiveExpired(record.TaskID, value, record)
	if provider.deleteCount != 0 || coordinator.verifyCalls != 0 {
		t.Fatalf("failed snapshot allowed deletion: deletes=%d verifies=%d", provider.deleteCount, coordinator.verifyCalls)
	}
	record = manager.records[record.TaskID]
	record.SnapshotStatus = string(runtimesnapshot.SnapshotReady)
	record.SnapshotManifestSHA256 = strings.Repeat("a", 64)
	manager.records[record.TaskID] = record
	coordinator.verified = runtimesnapshot.SnapshotRecord{ID: record.SnapshotID, Status: runtimesnapshot.SnapshotReady, ManifestSHA256: record.SnapshotManifestSHA256, Manifest: runtimesnapshot.Manifest{TaskID: record.TaskID, RuntimeGeneration: 1, ExecutionGeneration: 2}}
	manager.archiveExpired(record.TaskID, value, record)
	if provider.deleteCount != 1 || coordinator.verifyCalls != 1 {
		t.Fatalf("ready snapshot deletion = %d verifies=%d", provider.deleteCount, coordinator.verifyCalls)
	}
}

type fakeRuntimeSnapshots struct {
	verified    runtimesnapshot.SnapshotRecord
	verifyErr   error
	verifyCalls int
}

func (*fakeRuntimeSnapshots) Capture(context.Context, CaptureRuntimeRequest) (runtimesnapshot.SnapshotRecord, error) {
	return runtimesnapshot.SnapshotRecord{}, errors.New("not configured in this test")
}

func (coordinator *fakeRuntimeSnapshots) VerifyReady(context.Context, string) (runtimesnapshot.SnapshotRecord, error) {
	coordinator.verifyCalls++
	return coordinator.verified, coordinator.verifyErr
}

func (*fakeRuntimeSnapshots) ListReady(context.Context, string, string) ([]runtimesnapshot.SnapshotRecord, error) {
	return nil, nil
}

func (*fakeRuntimeSnapshots) Restore(context.Context, RestoreRuntimeMaterialRequest) error {
	return errors.New("not configured in this test")
}

func TestManagerRecoversBoundSandboxRoute(t *testing.T) {
	t.Parallel()
	record := persistedRecord{
		TaskID: "task-existing", WorkspaceID: "platform-engineering", SandboxID: "sandbox-1",
		Request: testOwnedRequest(CreateRequest{TaskID: "task-existing", WorkspaceID: "platform-engineering", Title: "existing", FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"}),
		Sandbox: sandbox.Handle{ID: "kubernetes:fusion/fusion-task-sandbox-1", TaskID: "sandbox-1", Endpoint: "http://runner:8081", PublicTaskID: "task-existing", WorkspaceID: "platform-engineering"},
	}
	repository := newMemoryRecordRepository(record)
	provider := &fakeProvider{listed: []sandbox.Handle{{
		ID: "kubernetes:fusion/fusion-task-sandbox-1", TaskID: "sandbox-1", Endpoint: "http://runner:8081", PublicTaskID: "task-existing", WorkspaceID: "platform-engineering",
	}}}
	runner := &fakeRunner{snapshot: TaskSnapshot{TaskID: "task-existing", WorkspaceID: "platform-engineering"}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{}, nil
		},
		RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: repository,
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := waitTaskCreation(t, manager, "platform-engineering", "task-existing"); snapshot.Status == TaskCreating {
		t.Fatalf("recovered Snapshot() = %#v", snapshot)
	}
}

func TestManagerRecoveryDoesNotDeleteSandboxWithoutTaskDeletionOrLifecycleExpiry(t *testing.T) {
	t.Parallel()
	handle := sandbox.Handle{
		ID:           "kubernetes:fusion/fusion-task-unbound",
		TaskID:       "sandbox-unbound",
		PublicTaskID: "task-failed-before-handle-persistence",
		WorkspaceID:  "platform-engineering",
	}
	provider := &fakeProvider{listed: []sandbox.Handle{handle}}
	manager := &Manager{
		provider: provider,
		ctx:      t.Context(),
		records:  map[string]persistedRecord{},
		routes:   map[string]*route{},
	}

	if err := manager.recover(t.Context()); err != nil {
		t.Fatalf("recover() error = %v", err)
	}
	if provider.deleteCount != 0 {
		t.Fatalf("Provider.Delete() calls = %d, want 0 without Task deletion or lifecycle expiry", provider.deleteCount)
	}
}

func TestManagerMarksTaskFailedWhenSandboxDisappears(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{getErr: sandbox.ErrNotFound}
	runner := &fakeRunner{
		taskID: "task-lost",
		snapshot: TaskSnapshot{
			TaskID: "task-lost", WorkspaceID: "platform-engineering", Status: TaskRunning,
			WorkNodes: []StageSnapshot{{ID: "understand", Status: StageRunning}, {ID: "delivery", Status: StagePending}},
		},
	}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "secret"}, nil
		},
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), ReadyTimeout: time.Second, Repository: newMemoryRecordRepository(),
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	provider.getErr = nil
	taskID, err := manager.createTask(t.Context(), CreateRequest{CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", FlowID: "test-flow", FlowVersion: "1.0.0", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitTaskCreation(t, manager, "platform-engineering", taskID)
	runner.snapshotErr = errors.New("runner connection refused")
	provider.getErr = sandbox.ErrNotFound

	snapshot, err := manager.Snapshot(t.Context(), "platform-engineering", taskID)
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	if snapshot.Status != TaskFailed || snapshot.WorkNodes[0].Status != StageRunning || snapshot.WorkNodes[1].Status != StagePending {
		t.Fatalf("lost sandbox snapshot = %#v", snapshot)
	}
}

func TestLostTaskRemainsFailedAfterControlPlaneRestart(t *testing.T) {
	t.Parallel()
	record := persistedRecord{
		TaskID: "task-lost", WorkspaceID: "platform-engineering", SandboxID: "sandbox-lost", Lost: true,
		Request: testOwnedRequest(CreateRequest{TaskID: "task-lost", WorkspaceID: "platform-engineering", Title: "lost", FlowID: "feature-delivery", FlowVersion: "1.4.2", Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"}),
		Sandbox: sandbox.Handle{TaskID: "sandbox-lost"},
	}
	repository := newMemoryRecordRepository(record)
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: &fakeProvider{}, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{}, nil
		},
		RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: repository,
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		DialRunnerPort: func(string, string) (runnerport.Client, error) {
			return nil, errors.New("must not dial a lost Sandbox")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := waitTaskCreation(t, manager, record.WorkspaceID, record.TaskID)
	if snapshot.Status != TaskFailed {
		t.Fatalf("recovered lost Snapshot() = %#v", snapshot)
	}
}

func TestGitProxyAllowsOnlyFrozenTaskRepository(t *testing.T) {
	t.Parallel()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		connection, acceptErr := echo.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		_, _ = io.Copy(connection, connection)
	}()
	manager := &Manager{tokenKey: []byte("0123456789abcdef0123456789abcdef"), routes: map[string]*route{
		"task-1": {sandbox: sandbox.Handle{TaskID: "sandbox-1"}, repositoryHost: echo.Addr().String(), gatewayHost: "llm.example:443"},
	}}
	proxy := httptest.NewServer(http.HandlerFunc(manager.ServeGitProxy))
	t.Cleanup(proxy.Close)
	proxyURL, _ := net.ResolveTCPAddr("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	connection, err := net.DialTCP("tcp", nil, proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	auth := base64.StdEncoding.EncodeToString([]byte("task-1:" + manager.gitProxyToken("sandbox-1")))
	_, _ = fmt.Fprintf(connection, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n\r\n", echo.Addr(), echo.Addr(), auth)
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT = %#v, %v", response, err)
	}
	_ = response.Body.Close()
	_, _ = connection.Write([]byte("ping"))
	reply := make([]byte, 4)
	if _, err := io.ReadFull(reader, reply); err != nil || string(reply) != "ping" {
		t.Fatalf("tunnel reply = %q, %v", reply, err)
	}

	request := httptest.NewRequest(http.MethodConnect, "http://proxy", nil)
	request.Host = "attacker.example:443"
	request.Header.Set("Proxy-Authorization", "Basic "+auth)
	recorder := httptest.NewRecorder()
	manager.ServeGitProxy(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("attacker authority status = %d", recorder.Code)
	}
	llmAuth := base64.StdEncoding.EncodeToString([]byte("task-1:" + manager.llmEgressToken("sandbox-1")))
	request.Host = echo.Addr().String()
	request.Header.Set("Proxy-Authorization", "Basic "+llmAuth)
	llmRecorder := httptest.NewRecorder()
	manager.ServeGitProxy(llmRecorder, request)
	if llmRecorder.Code != http.StatusForbidden {
		t.Fatalf("LLM credential reached repository authority: %d", llmRecorder.Code)
	}
}

func TestTaskEgressProxyAllowsOnlyFrozenRemoteMCPForCapabilityToken(t *testing.T) {
	t.Parallel()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		connection, acceptErr := echo.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		_, _ = io.Copy(connection, connection)
	}()
	remote := sandbox.RemoteMCPLock{ID: "public/jira", URL: "https://" + echo.Addr().String() + "/mcp"}
	manager := &Manager{
		tokenKey: []byte("0123456789abcdef0123456789abcdef"),
		routes:   map[string]*route{"task-1": {sandbox: sandbox.Handle{TaskID: "sandbox-1"}, repositoryHost: "git.example:443", gatewayHost: "llm.example:443"}},
		records:  map[string]persistedRecord{"task-1": {TaskID: "task-1", CapabilityLock: sandbox.CapabilityLock{RemoteMCP: []sandbox.RemoteMCPLock{remote}}}},
	}
	proxy := httptest.NewServer(http.HandlerFunc(manager.ServeGitProxy))
	t.Cleanup(proxy.Close)
	proxyURL, _ := net.ResolveTCPAddr("tcp", strings.TrimPrefix(proxy.URL, "http://"))
	connection, err := net.DialTCP("tcp", nil, proxyURL)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	auth := base64.StdEncoding.EncodeToString([]byte("task-1:" + manager.mcpEgressToken("sandbox-1", remote.ID)))
	_, _ = fmt.Fprintf(connection, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n\r\n", echo.Addr(), echo.Addr(), auth)
	reader := bufio.NewReader(connection)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodConnect})
	if err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("MCP CONNECT = %#v, %v", response, err)
	}
	_ = response.Body.Close()
	_, _ = connection.Write([]byte("ping"))
	reply := make([]byte, 4)
	if _, err := io.ReadFull(reader, reply); err != nil || string(reply) != "ping" {
		t.Fatalf("MCP tunnel reply = %q, %v", reply, err)
	}

	request := httptest.NewRequest(http.MethodConnect, "http://proxy", nil)
	request.Host = "attacker.example:443"
	request.Header.Set("Proxy-Authorization", "Basic "+auth)
	recorder := httptest.NewRecorder()
	manager.ServeGitProxy(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("MCP credential reached attacker authority: %d", recorder.Code)
	}
}

func TestTaskEgressProxyForwardsOnlyFrozenHTTPGateway(t *testing.T) {
	t.Parallel()
	var receivedAuthorization string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		receivedAuthorization = request.Header.Get("Proxy-Authorization")
		if request.Method != http.MethodPost || request.URL.RequestURI() != "/v1/responses?stream=true" {
			t.Fatalf("upstream request = %s %s", request.Method, request.URL.RequestURI())
		}
		body, _ := io.ReadAll(request.Body)
		if string(body) != `{"model":"fixture"}` {
			t.Fatalf("upstream body = %q", body)
		}
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(http.StatusCreated)
		_, _ = writer.Write([]byte(`{"id":"response-1"}`))
	}))
	t.Cleanup(upstream.Close)
	parsedUpstream, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{tokenKey: []byte("0123456789abcdef0123456789abcdef"), routes: map[string]*route{
		"task-1": {sandbox: sandbox.Handle{TaskID: "sandbox-1"}, repositoryHost: "github.com:443", gatewayHost: canonicalAuthority(parsedUpstream)},
	}}
	auth := base64.StdEncoding.EncodeToString([]byte("task-1:" + manager.llmEgressToken("sandbox-1")))
	request := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/responses?stream=true", strings.NewReader(`{"model":"fixture"}`))
	request.Header.Set("Proxy-Authorization", "Basic "+auth)
	recorder := httptest.NewRecorder()
	manager.ServeGitProxy(recorder, request)
	if recorder.Code != http.StatusCreated || recorder.Body.String() != `{"id":"response-1"}` || receivedAuthorization != "" {
		t.Fatalf("forwarded response = %d %q, proxy authorization = %q", recorder.Code, recorder.Body.String(), receivedAuthorization)
	}

	request = httptest.NewRequest(http.MethodPost, "http://attacker.example/v1/responses", nil)
	request.Header.Set("Proxy-Authorization", "Basic "+auth)
	recorder = httptest.NewRecorder()
	manager.ServeGitProxy(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("attacker HTTP authority status = %d", recorder.Code)
	}

	gitAuth := base64.StdEncoding.EncodeToString([]byte("task-1:" + manager.gitProxyToken("sandbox-1")))
	request = httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/responses", nil)
	request.Header.Set("Proxy-Authorization", "Basic "+gitAuth)
	recorder = httptest.NewRecorder()
	manager.ServeGitProxy(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("Git credential reached HTTP gateway: %d", recorder.Code)
	}
}

func TestDefaultOpenSourceAuthoritiesAreExplicitAndAuditable(t *testing.T) {
	t.Parallel()
	for _, authority := range []string{"repo.maven.apache.org:443", "services.gradle.org:443", "proxy.golang.org:443", "static.crates.io:443", "files.pythonhosted.org:443", "registry.npmjs.org:443"} {
		if !publicOpenSourceAuthority(authority) {
			t.Fatalf("publicOpenSourceAuthority(%q) = false", authority)
		}
	}
	if publicOpenSourceAuthority("attacker.example:443") || publicOpenSourceAuthority("repo.maven.apache.org:80") {
		t.Fatal("unexpected authority entered the public open-source allow-list")
	}
}

func TestTaskNetworkIntentAllowsDirectEgress(t *testing.T) {
	t.Parallel()
	intent := taskNetworkIntent()
	if intent.EgressPolicy != sandbox.EgressAllowAll || len(intent.AllowedHosts) != 0 {
		t.Fatalf("task direct-egress network intent = %#v", intent)
	}
}

func TestManagerDoesNotSendGitCredentialToUnapprovedHost(t *testing.T) {
	t.Parallel()
	provider := &fakeProvider{}
	runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering", Status: TaskRunning}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "secret"}, nil
		},
		RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: newMemoryRecordRepository(),
		ResolveGit: func(context.Context, string, string, *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
			return gitconnector.ResolvedCredential{}, gitconnector.ErrNotFound
		}, DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := manager.createTask(t.Context(), CreateRequest{CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", Repository: "https://attacker.example/repository.git", BaseBranch: "main"})
	if !errors.Is(err, taskcontract.ErrTaskCredentialsRequired) || taskID != "" {
		t.Fatalf("unapproved repository was accepted: task=%q error=%v", taskID, err)
	}
	if provider.created.SandboxID != "" {
		t.Fatal("unapproved repository host received the deployment Git credential")
	}
}

func TestManagerRetainsSandboxWhenCheckpointPersistenceFails(t *testing.T) {
	t.Parallel()
	repository := newMemoryRecordRepository()
	provider := &fakeProvider{onCreate: func() {
		repository.saveErr = errors.New("database unavailable")
	}}
	runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering"}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "secret"}, nil
		},
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: repository,
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := manager.createTask(t.Context(), CreateRequest{CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", FlowID: "test-flow", FlowVersion: "1.0.0", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"})
	if err != nil {
		t.Fatalf("Accept() error=%v", err)
	}
	time.Sleep(100 * time.Millisecond)
	record, recordErr := repository.record(taskID)
	if recordErr != nil || record.Creation.Step != CreationProvisioning || provider.deleted {
		t.Fatalf("durable fenced record=%#v error=%v deleted=%v", record.Creation, recordErr, provider.deleted)
	}
}

func TestManagerSubscribeForwardsRemoteBacklogAndEvents(t *testing.T) {
	t.Parallel()
	events := make(chan runnerport.Event, 1)
	events <- runnerport.Event{TaskID: "remote-task", Sequence: 10, Type: runnerport.EventAgentSession, WorkNodeID: "code", Attempt: 2, Session: &runnerport.SessionEvent{SchemaVersion: 1, EventType: "session.assistant_message", SessionID: "session-1", Message: "replayed", AgentName: "Codex", DataJSON: []byte(`{"kind":"message"}`)}}
	close(events)
	runner := &fakeRunner{snapshot: TaskSnapshot{WorkspaceID: "platform-engineering", Status: TaskRunning}, subscription: runnerport.Subscription{ID: "sub-1", CurrentSequence: 9, Events: events}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: &fakeProvider{}, ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{GatewayRevision: 1, ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "secret"}, nil
		},
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"), Repository: newMemoryRecordRepository(),
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return runner, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	taskID, err := manager.createTask(t.Context(), CreateRequest{CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", FlowID: "test-flow", FlowVersion: "1.0.0", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	waitTaskCreation(t, manager, "platform-engineering", taskID)
	subscription, err := manager.Subscribe(t.Context(), "platform-engineering", taskID, 0)
	if err != nil || len(subscription.Backlog) != 0 {
		t.Fatalf("Subscribe() = %#v, %v", subscription, err)
	}
	if event := <-subscription.Events; event.Seq != 10 || event.Type != "session.assistant_message" || event.SessionID != "session-1" || event.Message != "replayed" || string(event.Data) != `{"kind":"message"}` {
		t.Fatalf("forwarded session event = %#v", event)
	}
}

func containsOrdinaryEnv(values []sandbox.EnvVar, secret string) bool {
	for _, value := range values {
		if strings.Contains(value.Value, secret) {
			return true
		}
	}
	return false
}

func testGitResolver(_ context.Context, _ string, repositoryURL string, frozen *gitconnector.Selection) (gitconnector.ResolvedCredential, error) {
	selection := gitconnector.Selection{ConnectorID: "github-com", ConnectorRevision: 1, CredentialRevision: 1, Provider: gitconnector.ProviderGitHub, RepositoryAuthority: "github.com:443"}
	if frozen != nil {
		selection = *frozen
	}
	return gitconnector.ResolvedCredential{Selection: selection, BaseURL: "https://github.com", APIBaseURL: "https://api.github.com", Secret: "approved-git-secret"}, nil
}

func testGitRevisionResolver(context.Context, gitconnector.ResolvedCredential, string, string) (string, error) {
	return strings.Repeat("e", 40), nil
}

type fakeProvider struct {
	created                sandbox.SandboxSpec
	secretLeases           sandbox.SecretLeaseBroker
	material               map[string]map[string]string
	listed                 []sandbox.Handle
	boundTaskID            string
	boundWorkspaceID       string
	deleted                bool
	deletedHandle          sandbox.Handle
	deleteCount            int
	sealed                 bool
	getErr                 error
	onCreate               func()
	createCount            int
	terminalAt             time.Time
	retainUntil            time.Time
	beforeDelete           func()
	runnerAccess           sandbox.RunnerAccess
	status                 sandbox.Status
	loseCreateResponseOnce bool
	lostCreateDigest       string
	lostCreateHandle       sandbox.Handle
	providerInstanceID     string
	observeFailures        int
}

type fakeRuntimeSnapshotCoordinator struct {
	mu             sync.Mutex
	captureRequest CaptureRuntimeRequest
	captureResult  runtimesnapshot.SnapshotRecord
	captureErr     error
	verifyResult   runtimesnapshot.SnapshotRecord
	verifyErr      error
	verifyCount    int
	listResult     []runtimesnapshot.SnapshotRecord
	restoreRequest RestoreRuntimeMaterialRequest
	restoreErr     error
	beforeRestore  func()
}

func (coordinator *fakeRuntimeSnapshotCoordinator) Capture(_ context.Context, request CaptureRuntimeRequest) (runtimesnapshot.SnapshotRecord, error) {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	coordinator.captureRequest = request
	result := coordinator.captureResult
	result.ID = request.SnapshotID
	return result, coordinator.captureErr
}

func (coordinator *fakeRuntimeSnapshotCoordinator) VerifyReady(_ context.Context, snapshotID string) (runtimesnapshot.SnapshotRecord, error) {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	coordinator.verifyCount++
	result := coordinator.verifyResult
	if result.ID == "" {
		result.ID = snapshotID
	}
	return result, coordinator.verifyErr
}

func (coordinator *fakeRuntimeSnapshotCoordinator) ListReady(context.Context, string, string) ([]runtimesnapshot.SnapshotRecord, error) {
	coordinator.mu.Lock()
	defer coordinator.mu.Unlock()
	return append([]runtimesnapshot.SnapshotRecord(nil), coordinator.listResult...), nil
}

func (coordinator *fakeRuntimeSnapshotCoordinator) Restore(_ context.Context, request RestoreRuntimeMaterialRequest) error {
	coordinator.mu.Lock()
	coordinator.restoreRequest = request
	beforeRestore := coordinator.beforeRestore
	err := coordinator.restoreErr
	coordinator.mu.Unlock()
	if beforeRestore != nil {
		beforeRestore()
	}
	return err
}

func (provider *fakeProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	provider.createCount++
	digest, digestErr := spec.SpecDigest()
	if digestErr != nil {
		return sandbox.Handle{}, digestErr
	}
	if provider.lostCreateHandle.TaskID != "" {
		if provider.lostCreateDigest != string(digest) {
			return sandbox.Handle{}, errors.New("different spec for existing sandbox")
		}
		return provider.lostCreateHandle, nil
	}
	provider.created = spec
	provider.material = make(map[string]map[string]string)
	if provider.secretLeases != nil {
		seen := make(map[string]bool)
		references := append([]sandbox.SecretLeaseRef(nil), spec.Bootstrap.SecretLeases...)
		if spec.Bootstrap.Repository.GitLease != nil {
			references = append(references, *spec.Bootstrap.Repository.GitLease)
		}
		for _, reference := range references {
			if seen[reference.LeaseID] {
				continue
			}
			seen[reference.LeaseID] = true
			material, err := provider.secretLeases.Exchange(ctx, reference, reference.Audience)
			if err != nil {
				return sandbox.Handle{}, err
			}
			provider.material[reference.Audience] = make(map[string]string, len(material))
			for key, value := range material {
				provider.material[reference.Audience][key] = string(value)
			}
		}
	}
	if provider.onCreate != nil {
		provider.onCreate()
	}
	handle := sandbox.Handle{ID: "kubernetes:fusion/runner", TaskID: spec.SandboxID, Endpoint: "http://runner:8081", RunnerAccess: provider.runnerAccess, ProviderInstanceID: provider.providerInstanceID}
	if provider.loseCreateResponseOnce {
		provider.loseCreateResponseOnce = false
		provider.lostCreateDigest = string(digest)
		provider.lostCreateHandle = handle
		return sandbox.Handle{}, errors.New("provider response lost after durable create")
	}
	return handle, nil
}

func (provider *fakeProvider) Get(context.Context, sandbox.Handle) (sandbox.Status, error) {
	if provider.observeFailures > 0 {
		provider.observeFailures--
		return sandbox.Status{}, errors.New("sandbox observation timed out")
	}
	if provider.getErr != nil {
		return sandbox.Status{}, provider.getErr
	}
	if provider.status.Phase != "" {
		return provider.status, nil
	}
	return sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, Endpoint: "http://runner:8081", RunnerAccess: provider.runnerAccess}, nil
}
func (provider *fakeProvider) List(context.Context) ([]sandbox.Handle, error) {
	return append([]sandbox.Handle(nil), provider.listed...), nil
}
func (provider *fakeProvider) Bind(_ context.Context, _ sandbox.Handle, taskID, workspaceID string) error {
	provider.boundTaskID, provider.boundWorkspaceID = taskID, workspaceID
	return nil
}
func (provider *fakeProvider) Delete(_ context.Context, handle sandbox.Handle) error {
	if provider.beforeDelete != nil {
		provider.beforeDelete()
	}
	provider.deleted = true
	provider.deletedHandle = handle
	provider.deleteCount++
	return nil
}
func (provider *fakeProvider) SealSecrets(context.Context, sandbox.Handle) error {
	provider.sealed = true
	return nil
}
func (provider *fakeProvider) MarkRetention(_ context.Context, _ sandbox.Handle, terminalAt, retainUntil time.Time) error {
	provider.terminalAt, provider.retainUntil = terminalAt, retainUntil
	return nil
}

type fakeRunner struct {
	taskID           string
	snapshot         TaskSnapshot
	queued           string
	snapshotErr      error
	subscription     runnerport.Subscription
	created          runnerport.FrozenExecutionSpec
	publish          runnerport.PublishConfig
	publishRequest   runnerport.PublishMergeRequestRequest
	publishResult    runnerport.MergeRequest
	publishErr       error
	restart          runnerport.RestartStageCommand
	resume           runnerport.ResumeStageCommand
	applied          runnerport.ApplyCommandRequest
	restorePreflight struct {
		WorkspaceID, TaskID, SnapshotID        string
		RuntimeGeneration, ExecutionGeneration int
	}
	restorePreflightErr error
	stageFiles          map[string]runnerport.StageFileChunk
}

func (*fakeRunner) Health(context.Context) error { return nil }
func (runner *fakeRunner) StartExecution(_ context.Context, request runnerport.StartExecutionRequest) (runnerport.StartExecutionResult, error) {
	runner.created = request.Spec
	runner.publish = request.Publish
	manifest, err := executionmanifest.DecodeStrict(request.Spec.ManifestYAML, request.Spec.ManifestSHA256)
	if err != nil {
		return runnerport.StartExecutionResult{}, err
	}
	runner.taskID = manifest.Metadata.TaskID
	runner.snapshot.TaskID = manifest.Metadata.TaskID
	runner.snapshot.WorkspaceID = manifest.Metadata.WorkspaceID
	return runnerport.StartExecutionResult{TaskID: runner.taskID, ExecutionGeneration: 1}, nil
}
func (runner *fakeRunner) GetExecution(context.Context, runnerport.ExecutionScope) (runnerport.Execution, error) {
	return fakePortExecution(runner.snapshot), runner.snapshotErr
}
func (runner *fakeRunner) WatchExecution(context.Context, runnerport.WatchExecutionRequest) (runnerport.Subscription, error) {
	if runner.subscription.Events != nil {
		return runner.subscription, nil
	}
	return runnerport.Subscription{ID: "fake", Events: make(chan runnerport.Event)}, nil
}
func (runner *fakeRunner) ApplyCommand(_ context.Context, request runnerport.ApplyCommandRequest) (runnerport.Execution, error) {
	runner.applied = request
	switch command := request.Command.(type) {
	case runnerport.SendMessageCommand:
		runner.queued = command.Message
	case runnerport.RestartStageCommand:
		runner.restart = command
	case runnerport.ResumeStageCommand:
		runner.resume = command
		result := fakePortExecution(runner.snapshot)
		result.TaskID = request.TaskID
		result.WorkspaceID = request.WorkspaceID
		result.ExecutionGeneration = command.ExpectedExecutionGeneration + 1
		result.RuntimeGeneration = uint64(command.ExpectedRuntimeGeneration)
		result.Checkpoint = testResumeCheckpoint()
		return result, nil
	}
	return fakePortExecution(runner.snapshot), nil
}
func (*fakeRunner) ReadEventContent(context.Context, runnerport.ReadEventContentRequest) (runnerport.EventContentChunk, error) {
	return runnerport.EventContentChunk{}, nil
}
func (*fakeRunner) ListStageFiles(context.Context, runnerport.ListStageFilesRequest) (runnerport.StageFileList, error) {
	return runnerport.StageFileList{}, nil
}
func (runner *fakeRunner) ReadStageFile(_ context.Context, request runnerport.ReadStageFileRequest) (runnerport.StageFileChunk, error) {
	if value, exists := runner.stageFiles[request.WorkNodeID+"\x00"+request.Path]; exists {
		return value, nil
	}
	return runnerport.StageFileChunk{}, nil
}
func (*fakeRunner) ReadTaskDiff(context.Context, runnerport.ReadTaskDiffRequest) (runnerport.TaskDiffChunk, error) {
	return runnerport.TaskDiffChunk{}, runnerport.ErrStageFilesUnavailable
}
func (runner *fakeRunner) PublishMergeRequest(_ context.Context, request runnerport.PublishMergeRequestRequest) (runnerport.MergeRequest, error) {
	runner.publishRequest = request
	if runner.publishErr != nil {
		return runnerport.MergeRequest{}, runner.publishErr
	}
	if runner.publishResult.Number > 0 {
		return runner.publishResult, nil
	}
	return runnerport.MergeRequest{}, runnerport.ErrInvalidRequest
}
func (*fakeRunner) ExportRuntime(context.Context, runnerport.ExportRuntimeRequest) (runnerport.ExportedRuntime, error) {
	return runnerport.ExportedRuntime{}, runnerport.ErrRuntimeArchiveInvalid
}
func (*fakeRunner) ImportRuntime(context.Context, runnerport.ImportRuntimeRequest) (runnerport.RuntimeArchiveManifest, error) {
	return runnerport.RuntimeArchiveManifest{}, runnerport.ErrRuntimeArchiveInvalid
}
func (runner *fakeRunner) VerifyRuntimeRestore(_ context.Context, request runnerport.VerifyRuntimeRestoreRequest) (runnerport.Execution, error) {
	runner.restorePreflight.WorkspaceID = request.WorkspaceID
	runner.restorePreflight.TaskID = request.TaskID
	runner.restorePreflight.SnapshotID = request.SnapshotID
	runner.restorePreflight.RuntimeGeneration = int(request.RuntimeGeneration)
	runner.restorePreflight.ExecutionGeneration = int(request.ExecutionGeneration)
	return fakePortExecution(runner.snapshot), runner.restorePreflightErr
}
func (*fakeRunner) Close() error { return nil }

func fakePortExecution(snapshot TaskSnapshot) runnerport.Execution {
	result := runnerport.Execution{TaskID: snapshot.TaskID, WorkspaceID: snapshot.WorkspaceID, Status: runnerport.ExecutionStatus(snapshot.Status), RuntimeGeneration: uint64(snapshot.RuntimeGeneration), ExecutionGeneration: uint64(snapshot.ExecutionGeneration)}
	for _, worknode := range snapshot.WorkNodes {
		result.WorkNodes = append(result.WorkNodes, runnerport.WorkNode{ID: worknode.ID, Status: runnerport.StageStatus(worknode.Status), Attempt: uint32(worknode.Attempt), FailureMessage: worknode.Failure})
	}
	return result
}

func allowTaskCreationForTest(ctx context.Context, request CreateRequest) (context.Context, error) {
	return iam.WithPrincipal(ctx, iam.Principal{SubjectID: request.CreatedByUserID, WorkspaceIDs: []string{request.WorkspaceID}}), nil
}

type allowTaskModelsForTest struct{}

func (allowTaskModelsForTest) ListModelPolicies(context.Context, iam.Principal, string) ([]modelpolicy.ModelPolicy, error) {
	return nil, nil
}
