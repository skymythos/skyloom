package remotetask

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type creationRecoveryProvider struct {
	*fakeProvider
	stopped map[string]bool
	handles map[string]sandbox.Handle
	failed  bool
	stopErr error
}

func (p *creationRecoveryProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (sandbox.Handle, error) {
	if h, ok := p.handles[spec.SandboxID]; ok {
		return h, nil
	}
	h, err := p.fakeProvider.Create(ctx, spec)
	if err == nil {
		h.ID = "test:" + spec.SandboxID
		p.handles[spec.SandboxID] = h
	}
	return h, err
}
func (p *creationRecoveryProvider) List(context.Context) ([]sandbox.Handle, error) {
	var hs []sandbox.Handle
	for _, h := range p.handles {
		hs = append(hs, h)
	}
	return hs, nil
}
func (p *creationRecoveryProvider) Get(ctx context.Context, h sandbox.Handle) (sandbox.Status, error) {
	if p.stopped[h.TaskID] {
		return sandbox.Status{Phase: sandbox.PhasePending, ReasonCode: "suspended"}, nil
	}
	if _, ok := p.handles[h.TaskID]; !ok {
		return sandbox.Status{}, sandbox.ErrNotFound
	}
	if p.failed {
		return sandbox.Status{Phase: sandbox.PhaseFailed}, nil
	}
	return p.fakeProvider.Get(ctx, h)
}
func (p *creationRecoveryProvider) Stop(_ context.Context, h sandbox.Handle) error {
	if p.stopErr != nil {
		return p.stopErr
	}
	p.stopped[h.TaskID] = true
	p.failed = false
	return nil
}
func (p *creationRecoveryProvider) Start(context.Context, sandbox.Handle) error { return nil }

func recoveryFixture(t *testing.T) (*Manager, *creationRecoveryProvider, *fakeRunner, *creationLease, func()) {
	t.Helper()
	now := time.Now()
	broker := sandbox.NewMemorySecretLeaseBroker(func() time.Time { return now })
	p := &creationRecoveryProvider{fakeProvider: &fakeProvider{secretLeases: broker, status: sandbox.Status{Phase: sandbox.PhaseFailed}}, stopped: map[string]bool{}, handles: map[string]sandbox.Handle{}}
	r := &fakeRunner{snapshot: TaskSnapshot{Status: TaskRunning}}
	repo := newMemoryRecordRepository()
	m, err := New(t.Context(), Config{AuthorizeCreation: allowTaskCreationForTest, ModelPolicies: allowTaskModelsForTest{}, Provider: p, Repository: repo, SecretLeases: broker, Now: func() time.Time { return now },
		ResolveModel: func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
			return llmgateway.ResolvedModel{ContextWindowTokens: 200000, MaxOutputTokens: 16000, Protocol: "openai-responses", BaseURL: "https://gateway.example/v1", Secret: "secret"}, nil
		},
		ResolveGit: testGitResolver, ResolveGitRevision: testGitRevisionResolver,
		RunnerImage: "registry.example/runner@sha256:" + strings.Repeat("a", 64), RunnerTokenKey: []byte("0123456789abcdef0123456789abcdef"),
		DialRunnerPort: func(string, string) (runnerport.Client, error) { return r, nil }})
	if err != nil {
		t.Fatal(err)
	}
	m.Close() // Tests drive the leased worker synchronously, without a background poller.
	request := CreateRequest{CreatedByUserID: "user-a", WorkspaceID: "workspace-a", Title: "recover", FlowID: "feature-delivery", FlowVersion: "1.4.2", ExecutableFlow: testExecutableFlow(), Repository: "SkyMythos-ai/fusion-harness", BaseBranch: "main"}
	hash, _ := creationRequestSHA256(request)
	_, err = repo.AcceptCreation(t.Context(), creationAcceptRequest{Record: persistedRecord{TaskID: "task-recovery", WorkspaceID: request.WorkspaceID, SandboxID: "sandbox-original", Request: request, RuntimeGeneration: 1}, RunID: "run-recovery", IdempotencyKey: "recovery", RequestSHA256: hash, InitialStep: string(CreationAccepted)})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repo.ClaimCreation(t.Context(), creationClaimRequest{WorkerID: "test", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.createTaskPipeline(t.Context(), &lease, lease.Record)
	if err == nil || !strings.Contains(err.Error(), "terminal phase") {
		t.Fatalf("initial bootstrap must fail: %v", err)
	}
	p.status = sandbox.Status{}
	return m, p, r, &lease, func() { now = now.Add(time.Hour) }
}

func TestCreationRecoveryRenewsConsumedBootstrapWithoutReplanning(t *testing.T) {
	m, p, _, lease, expire := recoveryFixture(t)
	original := lease.Record
	expire()
	p.failed = true
	_, err := m.resumeFrozenCreation(t.Context(), lease, lease.Record)
	if err != nil {
		t.Fatal(err)
	}
	got := lease.Record
	if got.SandboxID == original.SandboxID || got.RuntimeGeneration != 2 || !p.stopped[original.SandboxID] {
		t.Fatalf("replacement not retired/journaled: generation=%d history=%d", got.RuntimeGeneration, len(got.CreationRuntimeHistory))
	}
	if got.Request.FrozenAt != original.Request.FrozenAt || got.Request.Git.BaseRevision != original.Request.Git.BaseRevision || got.Creation.RunID != original.Creation.RunID {
		t.Fatal("recovery changed frozen intent")
	}
	if p.createCount != 2 {
		t.Fatalf("create count = %d", p.createCount)
	}
	if len(taskDeletionHandles(got, got.Sandbox)) != 2 {
		t.Fatal("retired runtime missing from task deletion")
	}
}

func TestCreationRecoveryNeverReplaysIndeterminateStart(t *testing.T) {
	m, p, r, lease, expire := recoveryFixture(t)
	expire()
	record := lease.Record
	record.Creation.Step = CreationStartingExecution
	m.resolveRuntime = func(context.Context) (RuntimeSelection, error) {
		v := record.Request.Runtime
		v.RunnerImage = "registry.example/runner@sha256:" + strings.Repeat("b", 64)
		return v, nil
	}
	for _, result := range []error{errors.New("runner unavailable"), runnerport.ErrTaskNotFound} {
		r.snapshotErr = result
		_, err := m.recoverCreationRuntime(t.Context(), lease, record)
		if !errors.Is(err, errCreationRecoveryIndeterminate) {
			t.Fatalf("uncertain start error = %v", err)
		}
		if len(p.stopped) != 0 || p.createCount != 1 {
			t.Fatal("uncertain execution was replaced")
		}
	}
	r.snapshotErr = nil
	got, err := m.recoverCreationRuntime(t.Context(), lease, record)
	if err != nil || got.SandboxID != record.SandboxID {
		t.Fatalf("accepted execution replaced: %v", err)
	}
}

func TestCreationRecoveryJournalsBeforeStopAndResumesSameReplacement(t *testing.T) {
	m, p, _, lease, expire := recoveryFixture(t)
	expire()
	p.failed = true
	p.stopErr = errors.New("stop response lost")
	_, err := m.resumeFrozenCreation(t.Context(), lease, lease.Record)
	if err == nil {
		t.Fatal("stop failure ignored")
	}
	candidate := lease.Record
	if candidate.SandboxID == "sandbox-original" || len(candidate.CreationRuntimeHistory) != 1 || candidate.CreationRuntimeHistory[0].Retired || p.createCount != 1 {
		t.Fatal("replacement not journaled before provider operation")
	}
	p.stopErr = nil
	_, err = m.resumeFrozenCreation(t.Context(), lease, candidate)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Record.SandboxID != candidate.SandboxID || p.createCount != 2 {
		t.Fatal("resume created a second replacement")
	}
}

func (p *creationRecoveryProvider) RetireRuntime(ctx context.Context, h sandbox.Handle) error {
	return p.Stop(ctx, h)
}

type recoveryCountingRunner struct {
	*fakeRunner
	starts   int
	startErr error
}

func (r *recoveryCountingRunner) StartExecution(ctx context.Context, request runnerport.StartExecutionRequest) (runnerport.StartExecutionResult, error) {
	r.starts++
	if r.startErr != nil {
		return runnerport.StartExecutionResult{}, r.startErr
	}
	return r.fakeRunner.StartExecution(ctx, request)
}
func TestResumeCreationReconcilesAcceptedStartWithoutReplaying(t *testing.T) {
	m, p, r, lease, _ := recoveryFixture(t)
	record := lease.Record
	record.Creation.Step = CreationStartingExecution
	counter := &recoveryCountingRunner{fakeRunner: r}
	m.dialRunnerAccess = func(sandbox.RunnerAccess, string) (runnerport.Client, error) { return counter, nil }
	id, err := m.resumeFrozenCreation(t.Context(), lease, record)
	if err != nil || id != record.TaskID {
		t.Fatalf("resume accepted start: %v", err)
	}
	if counter.starts != 0 || p.createCount != 1 {
		t.Fatal("accepted execution was replayed")
	}
	r.snapshotErr = runnerport.ErrTaskNotFound
	_, err = m.resumeFrozenCreation(t.Context(), lease, record)
	if !errors.Is(err, errCreationRecoveryIndeterminate) || counter.starts != 0 {
		t.Fatalf("ambiguous start was replayed: %v", err)
	}
}

func TestCreationRetryClearsPreviousRejectionBeforeSendingStart(t *testing.T) {
	m, _, r, lease, _ := recoveryFixture(t)
	record := lease.Record
	record.Creation.Step = CreationStartingExecution
	record.CreationStartRejected = true
	r.snapshotErr = runnerport.ErrTaskNotFound
	counter := &recoveryCountingRunner{fakeRunner: r, startErr: errors.New("start response lost")}
	m.dialRunnerAccess = func(sandbox.RunnerAccess, string) (runnerport.Client, error) { return counter, nil }
	_, err := m.resumeFrozenCreation(t.Context(), lease, record)
	if err == nil || counter.starts != 1 || lease.Record.CreationStartRejected {
		t.Fatalf("previous rejection survived new start: %v", err)
	}
	_, err = m.resumeFrozenCreation(t.Context(), lease, lease.Record)
	if !errors.Is(err, errCreationRecoveryIndeterminate) || counter.starts != 1 {
		t.Fatalf("unknown second start replayed: %v", err)
	}
}

func TestCreationRecoveryCanReplaceDeadRunnerAfterDurableManifestRejection(t *testing.T) {
	m, p, _, lease, _ := recoveryFixture(t)
	record := lease.Record
	record.Creation.Step = CreationStartingExecution
	record.CreationStartRejected = true
	p.failed = true
	_, err := m.resumeFrozenCreation(t.Context(), lease, record)
	if err != nil || lease.Record.RuntimeGeneration != 2 || lease.Record.CreationStartRejected {
		t.Fatalf("known rejection could not recover dead bootstrap: %v", err)
	}
}
