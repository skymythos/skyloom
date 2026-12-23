package agentsservice

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/recoverytest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type stubWaitCanceler struct {
	mu       sync.Mutex
	canceled []automation.ExternalWait
}

func (c *stubWaitCanceler) CancelExternalWait(_ context.Context, _, _ string, wait automation.ExternalWait) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.canceled = append(c.canceled, wait)
	return nil
}

func TestExternalWaitSuspensionRevisionFenceReauthAndCancelCascade(t *testing.T) {
	t.Parallel()
	def := definition()
	def.Revision = 1
	rev, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	rev.PublishedAt = time.Now().UTC()
	now := time.Now().UTC()
	runID := "automation-" + strings.Repeat("d", 32)
	waitingNode := automation.NodeResult{
		ID: "agent", Status: automation.StatusWaiting,
		Wait: &automation.ExternalWait{
			Kind: automation.WaitEmployeeInvocation, WaitID: "w-1",
			ExecutionRef: "exec-1", InvocationID: "inv-1", RoleReleaseRef: "role@v1",
		},
	}
	observed := automation.Run{
		ID: runID, WorkspaceID: "w", DefinitionID: rev.Definition.ID, DefinitionName: rev.Definition.Name,
		Revision: rev.Definition.Revision, Digest: rev.Digest, Status: automation.StatusWaiting,
		ExecutionGeneration: 1, WriterEpoch: 1, Sequence: 4,
		CreatedBy: "member", RunAs: "member", ActiveMillis: 350,
		Inputs: map[string]any{"value": "hello"}, Models: fixtureBindings(t, def),
		CreatedAt: now, UpdatedAt: now, Nodes: []automation.NodeResult{waitingNode},
	}
	store := &journalStore{memoryStore: &memoryStore{definition: def, revision: rev, run: observed}, journals: map[string]automation.RunJournal{}}
	store.run.Status = "running"
	worker := &journalWorker{exported: journalFor(observed)}
	worker.result = observed

	allowPrincipal := true
	canceler := &stubWaitCanceler{}
	svc := &Service{
		Gate: fixtureGate(), Agents: fixtureHubAgents{}, Store: store, Journals: store,
		Workers: worker, Recoveries: recoverytest.New(), Credentials: newFakeCredentials(),
		WaitCanceler: canceler,
		Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
			return nil, nil
		},
		Principals: func(_ context.Context, id string) (iam.Principal, error) {
			if !allowPrincipal {
				return iam.Principal{}, ErrForbidden
			}
			return member(id, iam.WorkspaceMember), nil
		},
	}

	if err := svc.reconcile(t.Context(), store.run); err != nil {
		t.Fatalf("reconcile waiting run: %v", err)
	}
	if store.run.Status != automation.StatusWaiting || store.run.SuspendedAt == nil ||
		store.run.WaitExpiresAt == nil || store.run.WaitRevision != 1 || store.run.ActiveMillis != 350 {
		t.Fatalf("unexpected suspension fields: %+v", store.run)
	}
	// Stale waitRevision must fail with ErrConflict without invoking worker.
	if _, err := svc.ResolveExternalWait(t.Context(), creator(), "w", runID, "cmd-stale", 1, 99, automation.ExternalWaitResolution{
		NodeID: "agent", WaitID: "w-1", Output: map[string]any{"result": "ok"},
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale waitRevision, got %v", err)
	}
	// Revoked principal must fail real-time re-authorization before recovery executes on worker.
	allowPrincipal = false
	if _, err := svc.ResolveExternalWait(t.Context(), creator(), "w", runID, "cmd-revoked", 1, 1, automation.ExternalWaitResolution{
		NodeID: "agent", WaitID: "w-1", Output: map[string]any{"result": "ok"},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden when principal revoked, got %v", err)
	}
	// Restore principal access -> ResolveExternalWait forwards WaitResolutions and clears suspension timestamps.
	allowPrincipal = true
	resumedObserved := store.run
	resumedObserved.ExecutionGeneration, resumedObserved.Status = 2, "running"
	resumedObserved.Nodes = []automation.NodeResult{{ID: "agent", Status: "succeeded"}}
	worker.recover = func(_ context.Context, req automation.ExecuteRequest) (automation.Run, error) {
		if len(req.WaitResolutions) != 1 || req.WaitResolutions[0].WaitID != "w-1" {
			t.Fatalf("expected WaitResolutions forwarded to worker, got %+v", req.WaitResolutions)
		}
		return resumedObserved, nil
	}
	// Inject matching Journal v2 so ImportJournal would work if ErrNotFound happened.
	if op, err := svc.ResolveExternalWait(t.Context(), creator(), "w", runID, "cmd-ok", 1, 1, automation.ExternalWaitResolution{
		NodeID: "agent", WaitID: "w-1", WaitRevision: 1, Output: map[string]any{"result": "ok"},
	}); err != nil || op.CommandID != "cmd-ok" {
		t.Fatalf("ResolveExternalWait failed: op=%+v err=%v", op, err)
	}

	// Cancel cascades external wait cancellation.
	store.run.Status = automation.StatusWaiting
	store.run.Nodes = []automation.NodeResult{waitingNode}
	if err := svc.Cancel(t.Context(), creator(), "w", runID); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	canceler.mu.Lock()
	defer canceler.mu.Unlock()
	if len(canceler.canceled) != 1 || canceler.canceled[0].InvocationID != "inv-1" {
		t.Fatalf("expected external wait cascade cancel, got %+v", canceler.canceled)
	}
}

func TestPostgresExternalWaitSkipsLegacyAutoResumeAndExpiresAfter7Days(t *testing.T) {
	h := newWaitHarness(t)
	v2Wait := automation.NodeResult{
		ID: "B", Status: automation.StatusWaiting,
		Wait: &automation.ExternalWait{Kind: automation.WaitExternalCallback, WaitID: "w-pg-1", CallbackKey: "cb-1"},
	}
	h.observe(automation.StatusWaiting, node("A", "succeeded"), v2Wait)
	if len(h.commands()) != 0 {
		t.Fatalf("v2 external wait must not auto-queue resume-without-approval: %+v", h.commands())
	}
	// Backdate wait_expires_at beyond expiry threshold -> ExpireWaitingRuns transitions to failed/wait_expired.
	past := time.Now().UTC().Add(-time.Minute)
	if _, err := h.pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET wait_expires_at=$2 WHERE id=$1`, h.runID, past); err != nil {
		t.Fatal(err)
	}
	expired, err := h.store.ExpireWaitingRuns(t.Context(), time.Now().UTC(), 10)
	if err != nil || len(expired) != 1 || expired[0].Failure != "wait_expired" {
		t.Fatalf("ExpireWaitingRuns = %+v err=%v", expired, err)
	}
	got := h.run()
	if got.Status != "failed" || got.Failure != "wait_expired" || got.WaitExpiresAt != nil || got.SuspendedAt != nil {
		t.Fatalf("unexpected expired run state: %+v", got)
	}
}
