package remotetask

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/identity"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func TestTaskDiagnosticScopeNeverSubstitutesCurrentAttemptForHistory(t *testing.T) {
	snapshot := TaskSnapshot{RuntimeGeneration: 3, ExecutionGeneration: 7, WorkNodes: []StageSnapshot{{ID: "node-a", Attempt: 4, Attempts: []StageAttemptSnapshot{{Attempt: 2, Generation: 7, Failure: "old failure"}}}}}
	for _, test := range []struct {
		name    string
		target  sandboxdiagnostic.Target
		live    bool
		attempt int
	}{
		{name: "unique current node", live: true, attempt: 4},
		{name: "old attempt", target: sandboxdiagnostic.Target{WorkNodeID: "node-a", Attempt: 2}, attempt: 2},
		{name: "old runtime", target: sandboxdiagnostic.Target{Generation: 2}, attempt: 0},
		{name: "old execution", target: sandboxdiagnostic.Target{ExecutionGeneration: 6}, attempt: 0},
		{name: "wrong node", target: sandboxdiagnostic.Target{WorkNodeID: "other"}, attempt: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			target, live := selectTaskDiagnosticTarget(snapshot, test.target)
			if live != test.live || target.Attempt != test.attempt {
				t.Fatalf("target=%+v live=%v", target, live)
			}
		})
	}
	target, _ := selectTaskDiagnosticTarget(snapshot, sandboxdiagnostic.Target{WorkNodeID: "node-a", Attempt: 2})
	evidence := taskDiagnosticEvidence(snapshot, target)
	if len(evidence) != 2 || !strings.Contains(evidence[1].Text, "old failure") || strings.Contains(evidence[1].Text, `"attempt":4`) {
		t.Fatalf("history=%+v", evidence)
	}
	snapshot.WorkNodes = append(snapshot.WorkNodes, StageSnapshot{ID: "node-b", Attempt: 1})
	if _, live := selectTaskDiagnosticTarget(snapshot, sandboxdiagnostic.Target{}); live {
		t.Fatal("ambiguous node silently widened to whole Task")
	}
}

func TestDiagnosticTargetRejectsUnauthorizedCallerBeforeSnapshot(t *testing.T) {
	for _, scenario := range []string{"anonymous", "workspace denied", "different target kind"} {
		t.Run(scenario, func(t *testing.T) {
			manager, _, repository := newTaskDiagnosticEntryFixture()
			principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
			target := sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a"}
			switch scenario {
			case "anonymous":
				principal.SubjectID = ""
			case "workspace denied":
				principal.WorkspaceIDs = nil
			case "different target kind":
				target.Kind = "automation"
			}
			got, endpoint, evidence, err := manager.DiagnosticTarget(t.Context(), principal, target)
			if !errors.Is(err, ErrTaskNotFound) || got != target || endpoint != (diagnostics.Endpoint{}) || len(evidence) != 0 || repository.calls != 0 {
				t.Fatalf("target=%+v endpoint=%+v evidence=%+v reads=%d err=%v", got, endpoint, evidence, repository.calls, err)
			}
		})
	}
}

func TestDiagnosticTargetPropagatesSnapshotFailure(t *testing.T) {
	readErr := errors.New("record store unavailable")
	for _, scenario := range []struct {
		name string
		err  error
	}{
		{name: "repository failure", err: readErr},
		{name: "missing task", err: ErrTaskNotFound},
		{name: "different resource workspace", err: ErrTaskNotFound},
		{name: "runner not published", err: errRunnerNotPublished},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			manager, provider, repository := newTaskDiagnosticEntryFixture()
			target := sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a"}
			switch scenario.name {
			case "repository failure":
				repository.err = readErr
			case "missing task":
				target.ID = "missing"
			case "different resource workspace":
				target.WorkspaceID = "workspace-b"
			case "runner not published":
				manager.routes["task-a"].runner = nil
			}
			principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a", "workspace-b"}}
			got, endpoint, evidence, err := manager.DiagnosticTarget(t.Context(), principal, target)
			if !errors.Is(err, scenario.err) || got != target || endpoint != (diagnostics.Endpoint{}) || len(evidence) != 0 || repository.calls != 1 || provider.calls != 0 {
				t.Fatalf("target=%+v endpoint=%+v evidence=%+v reads=%d provider=%d err=%v", got, endpoint, evidence, repository.calls, provider.calls, err)
			}
		})
	}
}

func TestDiagnosticTargetReturnsPersistentEvidenceWithoutRestoringSandbox(t *testing.T) {
	for _, scenario := range []string{"old runtime", "old execution", "old attempt", "diagnostics disabled", "archived runtime", "provider not ready"} {
		t.Run(scenario, func(t *testing.T) {
			manager, provider, repository := newTaskDiagnosticEntryFixture()
			target := sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a", WorkNodeID: "node-a"}
			value := manager.routes["task-a"]
			switch scenario {
			case "old runtime":
				target.Generation = 2
			case "old execution":
				target.ExecutionGeneration = 6
			case "old attempt":
				target.Attempt = 2
				value.archived = true
			case "diagnostics disabled":
				manager.diagnostics = nil
			case "archived runtime":
				value.archived = true
			case "provider not ready":
				provider.status.Ready = false
			}
			principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
			got, endpoint, evidence, err := manager.DiagnosticTarget(t.Context(), principal, target)
			if err != nil || endpoint != (diagnostics.Endpoint{}) || len(evidence) == 0 || evidence[0].Source != "persisted_task_state" || !strings.Contains(evidence[0].Text, "current execution generation: 7") || repository.calls != 1 {
				t.Fatalf("target=%+v endpoint=%+v evidence=%+v reads=%d err=%v", got, endpoint, evidence, repository.calls, err)
			}
			if scenario == "old attempt" && (got.Attempt != 2 || len(evidence) != 2 || !strings.Contains(evidence[1].Text, "old failure")) {
				t.Fatalf("historical attempt was substituted: target=%+v evidence=%+v", got, evidence)
			}
			if target.Generation != 0 && got.Generation != target.Generation || target.ExecutionGeneration != 0 && got.ExecutionGeneration != target.ExecutionGeneration {
				t.Fatalf("historical generation was substituted: requested=%+v got=%+v", target, got)
			}
			wantProviderCalls := 0
			if scenario == "provider not ready" {
				wantProviderCalls = 1
			}
			if provider.calls != wantProviderCalls || provider.createCount != 0 {
				t.Fatalf("diagnostic touched unavailable runtime: reads=%d creates=%d", provider.calls, provider.createCount)
			}
		})
	}
}

func TestDiagnosticTargetResolvesCurrentNodeAndActiveRoute(t *testing.T) {
	manager, provider, repository := newTaskDiagnosticEntryFixture()
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	target := sandboxdiagnostic.Target{Kind: "task", ID: "task-a", WorkspaceID: "workspace-a"}
	got, endpoint, evidence, err := manager.DiagnosticTarget(t.Context(), principal, target)
	want := target
	want.Generation, want.ExecutionGeneration, want.WorkNodeID, want.Attempt = 3, 7, "node-a", 4
	if err != nil || got != want || endpoint.ManagementURL != "http://10.244.0.8:8081" || endpoint.Identity != (sandboxidentity.Identity{Kind: "task", ID: "task-a", Generation: 3}) {
		t.Fatalf("target=%+v endpoint=%+v err=%v", got, endpoint, err)
	}
	if len(evidence) != 2 || evidence[1].Source != "persisted_worknode_attempt" || !strings.Contains(evidence[1].Text, "current failure") || repository.calls != 1 || provider.calls != 1 || provider.createCount != 0 {
		t.Fatalf("evidence=%+v reads=%d provider=%+v", evidence, repository.calls, provider)
	}
}

type diagnosticEntryRepository struct {
	*memoryRecordRepository
	calls int
	err   error
}

func (r *diagnosticEntryRepository) Get(ctx context.Context, taskID string) (persistedRecord, error) {
	r.calls++
	if r.err != nil {
		return persistedRecord{}, r.err
	}
	return r.memoryRecordRepository.Get(ctx, taskID)
}

func newTaskDiagnosticEntryFixture() (*Manager, *diagnosticEntryProvider, *diagnosticEntryRepository) {
	snapshot := TaskSnapshot{TaskID: "task-a", WorkspaceID: "workspace-a", Status: TaskRunning, RuntimeGeneration: 3, ExecutionGeneration: 7,
		WorkNodes: []StageSnapshot{{ID: "node-a", Attempt: 4, Failure: "current failure", Attempts: []StageAttemptSnapshot{{Attempt: 2, Generation: 7, Failure: "old failure"}}}}}
	repository := &diagnosticEntryRepository{memoryRecordRepository: newMemoryRecordRepository(persistedRecord{TaskID: "task-a", WorkspaceID: "workspace-a", RuntimeGeneration: 3, ActiveExecutionGeneration: 7})}
	provider := &diagnosticEntryProvider{fakeProvider: &fakeProvider{status: sandbox.Status{Phase: sandbox.PhaseRunning, Ready: true, PodIP: "10.244.0.8"}}}
	manager := &Manager{repository: repository, provider: provider, diagnostics: &diagnostics.Service{}, records: map[string]persistedRecord{}, routes: map[string]*route{
		"task-a": {workspaceID: "workspace-a", sandbox: sandbox.Handle{ID: "sandbox-a"}, last: snapshot, runner: &fakeRunner{snapshot: snapshot}},
	}}
	return manager, provider, repository
}

type diagnosticEntryProvider struct {
	*fakeProvider
	calls int
}

func (p *diagnosticEntryProvider) Get(ctx context.Context, handle sandbox.Handle) (sandbox.Status, error) {
	p.calls++
	return p.fakeProvider.Get(ctx, handle)
}

type diagnosticProvider struct {
	sandbox.Provider
	status sandbox.Status
	calls  int
	onGet  func()
}

func (p *diagnosticProvider) Get(context.Context, sandbox.Handle) (sandbox.Status, error) {
	p.calls++
	if p.onGet != nil {
		p.onGet()
	}
	return p.status, nil
}

func TestTaskDiagnosticRechecksExecutionGenerationAfterProviderQuery(t *testing.T) {
	provider := &diagnosticProvider{status: sandbox.Status{Ready: true, PodIP: "10.244.0.8"}}
	manager := &Manager{provider: provider, records: map[string]persistedRecord{"task-a": {TaskID: "task-a", RuntimeGeneration: 3, ActiveExecutionGeneration: 7}}, routes: map[string]*route{"task-a": {sandbox: sandbox.Handle{ID: "sandbox-a"}}}}
	provider.onGet = func() {
		manager.mu.Lock()
		defer manager.mu.Unlock()
		record := manager.records["task-a"]
		record.ActiveExecutionGeneration++
		manager.records["task-a"] = record
	}
	target := sandboxdiagnostic.Target{ID: "task-a", Generation: 3, ExecutionGeneration: 7}
	if endpoint := manager.liveDiagnosticEndpoint(t.Context(), target); endpoint.ManagementURL != "" {
		t.Fatal("provider response escaped execution generation fence")
	}
	if provider.calls != 1 {
		t.Fatalf("provider calls=%d", provider.calls)
	}
}

func TestTaskDiagnosticRejectsNonpositiveStoredGenerations(t *testing.T) {
	for _, generation := range []int{-1, 0} {
		snapshot := TaskSnapshot{RuntimeGeneration: generation, ExecutionGeneration: 1, WorkNodes: []StageSnapshot{{ID: "node-a", Attempt: 1}}}
		if _, current := selectTaskDiagnosticTarget(snapshot, sandboxdiagnostic.Target{}); current {
			t.Fatalf("accepted runtime generation %d", generation)
		}
		if _, valid := positiveDiagnosticGeneration(generation); valid {
			t.Fatalf("converted invalid generation %d", generation)
		}
	}
}

func TestTaskDiagnosticEndpointRequiresFreshLiveIPAndGeneration(t *testing.T) {
	provider := &diagnosticProvider{status: sandbox.Status{Ready: true, PodIP: "10.244.0.8"}}
	manager := &Manager{provider: provider, records: map[string]persistedRecord{"task-a": {TaskID: "task-a", RuntimeGeneration: 3, ActiveExecutionGeneration: 7}}, routes: map[string]*route{"task-a": {sandbox: sandbox.Handle{ID: "sandbox-a"}}}}
	target := sandboxdiagnostic.Target{ID: "task-a", Generation: 3, ExecutionGeneration: 7}
	endpoint := manager.liveDiagnosticEndpoint(t.Context(), target)
	if endpoint.ManagementURL != "http://10.244.0.8:8081" || endpoint.Identity.Generation != 3 {
		t.Fatalf("endpoint=%+v", endpoint)
	}
	target.Generation = 2
	if endpoint = manager.liveDiagnosticEndpoint(t.Context(), target); endpoint.ManagementURL != "" || provider.calls != 1 {
		t.Fatal("old generation queried live provider")
	}
	target.Generation = 3
	target.ExecutionGeneration = 6
	if endpoint = manager.liveDiagnosticEndpoint(t.Context(), target); endpoint.ManagementURL != "" || provider.calls != 1 {
		t.Fatal("old execution generation queried live provider")
	}
	target.ExecutionGeneration = 7
	provider.status.PodIP = "service.namespace.svc"
	if endpoint = manager.liveDiagnosticEndpoint(t.Context(), target); endpoint.ManagementURL != "" {
		t.Fatal("DNS discovery replaced authoritative IP")
	}
	provider.status.PodIP = "10.244.0.9"
	manager.routes["task-a"].deleting = true
	if endpoint = manager.liveDiagnosticEndpoint(t.Context(), target); endpoint.ManagementURL != "" {
		t.Fatal("deleting runtime was exposed")
	}
}
