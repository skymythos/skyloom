package remotetask

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestTaskCreationReservesFrozenRequestsAndReusesSandbox(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	provider := &fakeProvider{secretLeases: broker, providerInstanceID: "fusion-agent-sandbox-local"}
	ledger := newTaskLedger()
	manager := newLedgerManager(t, provider, ledger)
	defer manager.Close()
	taskID, err := manager.createTask(t.Context(), ledgerRequest("reserve-requests"))
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := waitTaskReady(t, manager, "platform-engineering", taskID, 5*time.Second); snapshot.Status != TaskRunning {
		t.Fatalf("creation = %#v", snapshot)
	}
	record, err := manager.repository.Get(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if provider.createCount != 1 || provider.created.Resources.Requests["cpu"] != "250m" || provider.created.Resources.Limits["cpu"] != "2000m" || ledger.cpu[record.SandboxID] != 250 || ledger.memory[record.SandboxID] != 512 || ledger.instance[record.SandboxID] != "fusion-agent-sandbox-local" {
		t.Fatalf("reservation cpu=%v memory=%v instance=%v creates=%d spec=%#v", ledger.cpu, ledger.memory, ledger.instance, provider.createCount, provider.created.Resources)
	}
}

func TestLostProviderResponseDoesNotReserveUntilCreateIsObserved(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	provider := &fakeProvider{secretLeases: broker, providerInstanceID: "fusion-agent-sandbox-local", loseCreateResponseOnce: true}
	ledger := newTaskLedger()
	manager := newLedgerManager(t, provider, ledger)
	defer manager.Close()
	taskID, err := manager.createTask(t.Context(), ledgerRequest("lost-response"))
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := waitTaskReady(t, manager, "platform-engineering", taskID, 5*time.Second); snapshot.Status != TaskRunning || provider.createCount != 2 || ledger.calls != 1 {
		t.Fatalf("lost response snapshot=%#v creates=%d reserves=%d", snapshot, provider.createCount, ledger.calls)
	}
}

func TestReservationAndObservationFailuresDoNotCreateAnotherSandbox(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(time.Now)
	provider := &fakeProvider{secretLeases: broker, providerInstanceID: "fusion-agent-sandbox-local"}
	ledger := newTaskLedger()
	ledger.failOnce = true
	ledger.onFail = func() { provider.observeFailures = 1 }
	manager := newLedgerManager(t, provider, ledger)
	defer manager.Close()
	taskID, err := manager.createTask(t.Context(), ledgerRequest("retry-ledger"))
	if err != nil {
		t.Fatal(err)
	}
	if snapshot := waitTaskReady(t, manager, "platform-engineering", taskID, 8*time.Second); snapshot.Status != TaskRunning || provider.createCount != 1 || ledger.calls != 2 {
		t.Fatalf("retry snapshot=%#v creates=%d reserves=%d", snapshot, provider.createCount, ledger.calls)
	}
}

func TestReleaseFailureKeepsTheSandboxDeletionRetryable(t *testing.T) {
	provider := &fakeProvider{}
	released := 0
	fail := true
	manager := &Manager{provider: provider, releaseResources: func(context.Context, string, string) error {
		if fail {
			fail = false
			return errors.New("ledger down")
		}
		released++
		return nil
	}}
	handle := sandbox.Handle{ID: "sandbox", TaskID: "sandbox-1", ProviderInstanceID: "fusion-agent-sandbox-local"}
	if err := manager.deleteSandbox(t.Context(), handle, sandboxDeletionTaskDeleted); err == nil || provider.deleteCount != 1 || released != 0 {
		t.Fatalf("first release err=%v deletes=%d released=%d", err, provider.deleteCount, released)
	}
	if err := manager.deleteSandbox(t.Context(), handle, sandboxDeletionTaskDeleted); err != nil || released != 1 || provider.deleteCount != 2 {
		t.Fatalf("retried release err=%v deletes=%d released=%d", err, provider.deleteCount, released)
	}
}

func TestActiveTaskAllocationsUseFrozenRequestsOrStayUnattributed(t *testing.T) {
	resources := sandbox.ResourceRequirements{Requests: map[string]string{"cpu": "250m", "memory": "512Mi"}, Limits: map[string]string{"cpu": "2000m", "memory": "2048Mi"}}
	confirmed := persistedRecord{TaskID: "task-confirmed", SandboxID: "sandbox-confirmed", Sandbox: sandbox.Handle{ID: "sandbox", TaskID: "sandbox-confirmed", ProviderInstanceID: "fusion-agent-sandbox-local"}, FrozenLifecycleSpec: &sandbox.SandboxSpec{Resources: resources}, Creation: CreationState{Step: CreationDone, Status: CreationSucceeded}}
	unknown := persistedRecord{TaskID: "task-unknown", SandboxID: "sandbox-unknown", FrozenLifecycleSpec: &sandbox.SandboxSpec{Resources: resources}, Creation: CreationState{Step: CreationProvisioning, Status: CreationRunning}}
	manager := &Manager{repository: newMemoryRecordRepository(confirmed, unknown, persistedRecord{TaskID: "task-local", LocalFrozen: true, SandboxID: "sandbox-local"})}
	active, err := manager.ActiveResourceAllocations(t.Context())
	if err != nil || len(active) != 2 {
		t.Fatalf("allocations = %#v, %v", active, err)
	}
	var seenConfirmed, seenUnknown bool
	for _, item := range active {
		if item.Unattributed {
			seenUnknown = true
			continue
		}
		if item.ProviderInstanceID == "fusion-agent-sandbox-local" && item.Identity == "sandbox-confirmed" && item.CPUMillis == 250 && item.MemoryMiB == 512 {
			seenConfirmed = true
		}
	}
	if !seenConfirmed || !seenUnknown {
		t.Fatalf("allocations = %#v", active)
	}
}

func newLedgerManager(t *testing.T, provider *fakeProvider, ledger *taskLedger) *Manager {
	t.Helper()
	runner := &fakeRunner{snapshot: TaskSnapshot{Status: TaskRunning}}
	manager, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{},
		Provider: provider, Repository: newMemoryRecordRepository(), SecretLeases: provider.secretLeases,
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{Protocol: "openai-responses", ContextWindowTokens: 200000, MaxOutputTokens: 16000, BaseURL: "https://gateway.example/v1", Secret: "model-secret"}, nil
		},
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
		DialRunnerPort:       func(string, string) (runnerport.Client, error) { return runner, nil },
		CreationPollInterval: 10 * time.Millisecond,
		ReserveResources:     ledger.reserve,
	})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

func ledgerRequest(key string) CreateRequest {
	return CreateRequest{IdempotencyKey: key, CreatedByUserID: "user-a", WorkspaceID: "platform-engineering", Title: "reserve", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"}
}

func waitTaskReady(t *testing.T, manager *Manager, workspaceID, taskID string, timeout time.Duration) TaskSnapshot {
	t.Helper()
	var result TaskSnapshot
	testPollUntil(t, timeout, 10*time.Millisecond, func() bool {
		snapshot, err := manager.Snapshot(t.Context(), workspaceID, taskID)
		if err == nil && snapshot.Status != TaskCreating {
			result = snapshot
			return true
		}
		return false
	}, func() {
		snapshot, err := manager.Snapshot(t.Context(), workspaceID, taskID)
		t.Fatalf("task creation did not become ready: snapshot=%#v err=%v", snapshot, err)
	})
	return result
}

type taskLedger struct {
	mu       sync.Mutex
	failOnce bool
	onFail   func()
	calls    int
	cpu      map[string]int64
	memory   map[string]int64
	instance map[string]string
}

func newTaskLedger() *taskLedger {
	return &taskLedger{cpu: map[string]int64{}, memory: map[string]int64{}, instance: map[string]string{}}
}

func (ledger *taskLedger) reserve(_ context.Context, instanceID, identity string, cpu, memory int64) error {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	ledger.calls++
	if ledger.failOnce {
		ledger.failOnce = false
		if ledger.onFail != nil {
			ledger.onFail()
		}
		return errors.New("ledger down")
	}
	ledger.instance[identity] = instanceID
	ledger.cpu[identity] = cpu
	ledger.memory[identity] = memory
	return nil
}
