package agentsservice

import (
	"context"
	"errors"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type memoryStore struct {
	Store
	definition  automation.Definition
	revision    automation.Revision
	run         automation.Run
	key, digest string
}

func (s *memoryStore) SaveDefinition(_ context.Context, d automation.Definition, expected uint64) (automation.Definition, error) {
	if expected != s.definition.Revision {
		return automation.Definition{}, ErrConflict
	}
	s.definition = d
	return d, nil
}
func (s *memoryStore) GetDefinition(context.Context, string, string) (automation.Definition, error) {
	return s.definition, nil
}
func (s *memoryStore) Publish(_ context.Context, r automation.Revision) (automation.Revision, error) {
	s.revision = r
	return r, nil
}
func (s *memoryStore) GetRevision(context.Context, string, string, uint64) (automation.Revision, error) {
	return s.revision, nil
}
func (s *memoryStore) CreateRun(_ context.Context, r automation.Run, key, digest string) (automation.Run, error) {
	if s.key == key {
		if s.digest != digest {
			return automation.Run{}, ErrConflict
		}
		return s.run, nil
	}
	s.run = r
	s.key = key
	s.digest = digest
	return r, nil
}
func (s *memoryStore) GetRun(context.Context, string, string) (automation.Run, error) {
	return s.run, nil
}
func (s *memoryStore) UpdateRun(_ context.Context, r automation.Run, _ string, _ uint64) error {
	s.run = r
	return nil
}

func (s *memoryStore) RequestCancellation(_ context.Context, workspace, id string, at time.Time) error {
	if s.run.WorkspaceID != workspace || s.run.ID != id {
		return ErrNotFound
	}
	if s.run.Status == "queued" || s.run.Status == "running" {
		s.run.Status = "canceling"
		s.run.UpdatedAt = at
	}
	return nil
}

type fakeWorker struct {
	err     error
	result  automation.Run
	starts  int
	request automation.ExecuteRequest
}

func (r *fakeWorker) Start(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
	r.starts++
	r.request = request
	return r.result, r.err
}
func (r *fakeWorker) Get(context.Context, string, string) (automation.Run, error) {
	return r.result, r.err
}
func (r *fakeWorker) Recover(_ context.Context, request automation.ExecuteRequest) (automation.Run, error) {
	r.request = request
	return r.result, r.err
}
func (r *fakeWorker) Cancel(context.Context, string, string) (automation.Run, error) {
	return r.result, r.err
}
func principal(role iam.WorkspaceRole) iam.Principal {
	return iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}, Memberships: []iam.Membership{{WorkspaceID: "w", Role: role}}}
}
func definition() automation.Definition {
	def := automation.Definition{ID: "cowork-definition", WorkspaceID: "w", Name: "Example", ExecutionClass: "job", Activation: "manual", Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "agent", Name: "Agent", Prompt: "Return JSON", Model: "gateway::model", ModelMode: "fixed", Timeout: "1m", Retries: "0", Inputs: []automation.Field{{Name: "value", Type: "string", Required: true}}}}}}
	return fixtureHubDefinition(def)
}
func TestIndependentDefinitionPublicationAndIdempotentInvocation(t *testing.T) {
	store := &memoryStore{}
	worker := &fakeWorker{}
	resolves := 0
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: worker, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		resolves++
		return nil, nil
	}}
	p := principal(iam.WorkspaceMember)
	saved, err := service.Save(t.Context(), p, definition(), 0)
	if err != nil || saved.Revision != 1 {
		t.Fatal(saved, err)
	}
	if _, err = service.Save(t.Context(), p, definition(), 0); !errors.Is(err, ErrConflict) {
		t.Fatal("stale draft accepted", err)
	}
	frozen, err := service.Publish(t.Context(), p, "w", saved.ID, 1)
	if err != nil || automation.Verify(frozen) != nil {
		t.Fatal(frozen, err)
	}
	if _, err = service.Publish(t.Context(), p, "w", saved.ID, 0); !errors.Is(err, ErrConflict) {
		t.Fatal("stale publication accepted")
	}
	first, err := service.Invoke(t.Context(), p, "w", saved.ID, 1, map[string]any{"value": "a"}, "event-1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Invoke(t.Context(), p, "w", saved.ID, 1, map[string]any{"value": "a"}, "event-1")
	if err != nil || first.ID != second.ID || worker.starts != 0 {
		t.Fatal("invocation bypassed durable queue or lost idempotency", err)
	}
	if _, err = service.Invoke(t.Context(), p, "w", saved.ID, 1, map[string]any{"value": "different"}, "event-1"); !errors.Is(err, ErrConflict) {
		t.Fatal("conflicting event payload accepted", err)
	}
	if resolves != 4 {
		t.Fatal("permissions must be resolved at publication and invocation", resolves)
	}
	if err = service.Cancel(t.Context(), p, "w", first.ID); err != nil || store.run.Status != "canceling" {
		t.Fatal(store.run, err)
	}
}
func TestViewerAndCrossWorkspaceCannotMutateOrResolve(t *testing.T) {
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		t.Fatal("unauthorized capability resolution")
		return nil, nil
	}}
	for _, p := range []iam.Principal{principal(iam.WorkspaceViewer), {SubjectID: "outsider", WorkspaceIDs: []string{"other"}}} {
		if _, err := service.Save(t.Context(), p, definition(), 0); !errors.Is(err, ErrForbidden) {
			t.Fatal(err)
		}
		if _, err := service.Check(t.Context(), p, definition()); !errors.Is(err, ErrForbidden) {
			t.Fatal(err)
		}
		if _, err := service.Invoke(t.Context(), p, "w", "definition", 1, nil, "key"); !errors.Is(err, ErrForbidden) {
			t.Fatal(err)
		}
	}
}
func TestReconcilerRetriesOnlyTransientWorkerFailures(t *testing.T) {
	for _, failure := range []error{ErrInvalid, ErrForbidden, ErrConflict, ErrNotFound, ErrUnavailable} {
		t.Run(failure.Error(), func(t *testing.T) {
			service, store, worker, _ := credentialFixture(t)
			invokeFixture(t, service)
			worker.err = failure
			err := service.reconcile(t.Context(), store.run)
			if errors.Is(failure, ErrUnavailable) {
				if err == nil || store.run.Status != "queued" {
					t.Fatal("transient failure not retried")
				}
			} else if err != nil || store.run.Status != "failed" {
				t.Fatal("permanent rejection stuck in queue", err)
			}
		})
	}
}

func TestInvocationPassesCurrentIdentityIntoBackgroundResolution(t *testing.T) {
	store := &memoryStore{}
	d := definition()
	d.Revision = 1
	store.revision, _ = automation.Freeze(d, nil)
	p := principal(iam.WorkspaceMember)
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{}, Resolve: func(ctx context.Context, want iam.Principal, _ automation.Definition) ([]automation.Capability, error) {
		got, ok := iam.PrincipalFromContext(ctx)
		if !ok || got.SubjectID != want.SubjectID {
			t.Fatal("background principal not propagated")
		}
		return nil, nil
	}}
	if _, err := service.invokeDirect(t.Context(), p, "w", d.ID, 1, map[string]any{"value": "test"}, "event", nil); err != nil {
		t.Fatal(err)
	}
}

func TestCancellationReconcilesWorkerEvidence(t *testing.T) {
	for _, status := range []string{"canceling", "canceled", "succeeded", "failed"} {
		t.Run(status, func(t *testing.T) {
			original := automation.Run{ID: "run", WorkspaceID: "w", Digest: "frozen", Status: "canceling"}
			observed := original
			observed.Status = status
			observed.Failure = "worker evidence"
			observed.Nodes = []automation.NodeResult{{ID: "node", Status: "succeeded", Output: map[string]any{"value": "done"}}}
			store := &memoryStore{run: original}
			service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{result: observed}}
			if err := service.reconcile(t.Context(), original); err != nil {
				t.Fatal(err)
			}
			if store.run.Status != status || store.run.Failure != observed.Failure || len(store.run.Nodes) != 1 {
				t.Fatalf("lost Worker cancellation outcome: %#v", store.run)
			}
		})
	}
}

func TestCancellationRejectsUnverifiedOutcomes(t *testing.T) {
	original := automation.Run{ID: "run", WorkspaceID: "w", Digest: "frozen", Status: "canceling"}
	for _, tc := range []struct {
		name   string
		result automation.Run
		err    error
	}{
		{name: "transport timeout", err: ErrUnavailable},
		{name: "missing worker", err: ErrNotFound},
		{name: "wrong run", result: automation.Run{ID: "other", WorkspaceID: "w", Digest: "frozen", Status: "canceled"}},
		{name: "wrong workspace", result: automation.Run{ID: "run", WorkspaceID: "other", Status: "canceled"}},
		{name: "wrong digest", result: automation.Run{ID: "run", WorkspaceID: "w", Digest: "other", Status: "canceled"}},
		{name: "empty digest on success", result: automation.Run{ID: "run", WorkspaceID: "w", Status: "succeeded"}},
		{name: "running acknowledgement", result: automation.Run{ID: "run", WorkspaceID: "w", Digest: "frozen", Status: "running"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryStore{run: original}
			service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{result: tc.result, err: tc.err}}
			if err := service.reconcile(t.Context(), original); err == nil || store.run.Status != "canceling" {
				t.Fatalf("unverified cancellation committed: %#v, %v", store.run, err)
			}
		})
	}
	t.Run("pre-dispatch tombstone", func(t *testing.T) {
		store := &memoryStore{run: original}
		service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{result: automation.Run{ID: "run", WorkspaceID: "w", Status: "canceled"}}}
		if err := service.reconcile(t.Context(), original); err != nil || store.run.Status != "canceled" || store.run.Digest != "frozen" {
			t.Fatal(store.run, err)
		}
	})
}

func TestSaveRefusesAScheduleThatPublicationWouldRefuse(t *testing.T) {
	service := Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: &memoryStore{}}
	p := principal(iam.WorkspaceMember)
	for _, trigger := range []*automation.Trigger{
		{Kind: automation.TriggerSchedule, Cron: "0 9 * * MON", Timezone: "UTC"},
		{Kind: automation.TriggerSchedule, Cron: "0 9 * * *", Timezone: "Mars/Olympus"},
		{Kind: automation.TriggerWebhook, Cron: "0 9 * * *"},
	} {
		def := definition()
		def.Trigger = trigger
		if _, err := service.Save(t.Context(), p, def, 0); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v was saved: %v", trigger, err)
		}
	}
	def := definition()
	def.Trigger = &automation.Trigger{Kind: automation.TriggerSchedule, Cron: "*/15 9-18 * * 1-5", Timezone: "Asia/Shanghai"}
	if _, err := service.Save(t.Context(), p, def, 0); err != nil {
		t.Fatal(err)
	}
}

func TestSaveDropsRemovedApprovalWithoutMutatingFrozenInput(t *testing.T) {
	def := definition()
	def.Graph.WorkNodes[0].Approval = &automation.Approval{When: "start", Approvers: []string{"old-approver"}}
	store := &memoryStore{}
	service := Service{Store: store, Agents: fixtureHubAgents{}}
	got, err := service.Save(t.Context(), principal(iam.WorkspaceMember), def, 0)
	if err != nil || got.Graph.WorkNodes[0].Approval != nil {
		t.Fatal(got, err)
	}
	if def.Graph.WorkNodes[0].Approval == nil {
		t.Fatal("caller history was mutated")
	}
}
