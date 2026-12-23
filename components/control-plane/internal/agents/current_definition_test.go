package agentsservice

import (
	"context"
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type currentMemoryStore struct{ memoryStore }

func (s *currentMemoryStore) SaveCurrentDefinition(_ context.Context, revision automation.Revision, expected uint64) (automation.Definition, error) {
	if expected != s.definition.Revision {
		return automation.Definition{}, ErrConflict
	}
	s.definition, s.revision = revision.AuthorView().Definition, revision
	return s.definition, nil
}

func (s *currentMemoryStore) LatestRevision(context.Context, string, string) (automation.Revision, error) {
	return s.revision, nil
}

func currentService(store Store) *Service {
	return &Service{Gate: fixtureGate(), Principals: fixturePrincipals, Agents: fixtureHubAgents{}, Store: store, Workers: &fakeWorker{}, Resolve: func(context.Context, iam.Principal, automation.Definition) ([]automation.Capability, error) {
		return nil, nil
	}}
}

func TestSaveCurrentAutomationCanRunWithoutPublish(t *testing.T) {
	store := &currentMemoryStore{}
	service := currentService(store)
	checkCurrentAutomationRun(t, service)
}

func TestPostgresSaveCurrentAutomationCanRunWithoutPublish(t *testing.T) {
	store := coworkTestStore(t)
	service := currentService(store)
	service.Lifecycle = store
	checkCurrentAutomationRun(t, service)
	first, err := store.GetRevision(t.Context(), "w", "cowork-definition", 1)
	if err != nil || first.Definition.Name != "Example" || automation.Verify(first) != nil {
		t.Fatalf("immutable revision: %#v %v", first, err)
	}
	latest, err := store.LatestRevision(t.Context(), "w", "cowork-definition")
	if err != nil || latest.Definition.Revision != 2 {
		t.Fatalf("current revision: %#v %v", latest, err)
	}
}

func checkCurrentAutomationRun(t *testing.T, service *Service) {
	t.Helper()
	p := principal(iam.WorkspaceMember)
	first, err := service.SaveCurrentFlow(t.Context(), p, definition(), 0)
	if err != nil || first.Revision != 1 || first.PublishedRevision == nil || *first.PublishedRevision != 1 {
		t.Fatalf("save: %#v %v", first, err)
	}
	run, err := service.Invoke(t.Context(), p, "w", first.ID, 0, map[string]any{"value": "a"}, "save-run")
	if err != nil || run.Status != "queued" || run.Revision != 1 {
		t.Fatalf("saved automation cannot run: %#v %v", run, err)
	}
	if service.Lifecycle != nil {
		if _, err = service.SetPaused(t.Context(), p, "w", first.ID, true); err != nil {
			t.Fatal(err)
		}
	}
	updated := definition()
	updated.Name = "Changed"
	second, err := service.SaveCurrentFlow(t.Context(), p, updated, 1)
	if err != nil || second.Revision != 2 {
		t.Fatalf("edit/save: %#v %v", second, err)
	}
	if service.Lifecycle != nil && !second.Paused {
		t.Fatal("saving resumed a paused automation")
	}
	if _, err = service.SaveCurrentFlow(t.Context(), p, updated, 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale save: %v", err)
	}
	if run.Revision != 1 || run.DefinitionName != "Example" {
		t.Fatal("editing current automation changed existing run snapshot")
	}
}

func TestPostgresSavedAutomationWebhookNeedsNoPublish(t *testing.T) {
	queue, ingress := flowTriggerFixture(t)
	def := definition()
	def.ID, def.Trigger = "saved-only", &automation.Trigger{Kind: automation.TriggerWebhook}
	saved, err := queue.Service.SaveCurrentFlow(t.Context(), flowAdmin(), def, 0)
	if err != nil {
		t.Fatal(err)
	}
	secret := flowSecret(t, queue, "w", def.ID)
	body := `{"id":"saved-webhook","occurredAt":"2026-10-07T09:00:00Z","data":{"value":"from save"}}`
	if status := postFlowHook(ingress, "/hooks/cowork/flows/w/"+def.ID, secret, body); status != 202 {
		t.Fatalf("saved webhook: %d", status)
	}
	routeAll(t, queue)
	if _, err = queue.ConsumeOne(t.Context()); err != nil {
		t.Fatal(err)
	}
	receipt, err := queue.Receipt(t.Context(), "w", "webhook:w/"+def.ID, "saved-webhook")
	if err != nil || len(receipt.Routes) != 1 || receipt.Routes[0].Status != "admitted" {
		t.Fatalf("saved webhook admission: %#v %v", receipt, err)
	}
	run, err := queue.Store.GetRun(t.Context(), "w", receipt.Routes[0].RunID)
	if err != nil || run.Revision != saved.Revision || run.Inputs["value"] != "from save" {
		t.Fatalf("saved webhook run: %#v %v", run, err)
	}
}

func TestPostgresRejectedSaveDoesNotRegisterTrigger(t *testing.T) {
	queue, _ := flowTriggerFixture(t)
	def := definition()
	def.ID, def.Trigger = "invalid-save", &automation.Trigger{Kind: automation.TriggerWebhook}
	def.Graph.WorkNodes[0].Timeout = "invalid"
	if _, err := queue.Service.SaveCurrentFlow(t.Context(), flowAdmin(), def, 0); err == nil {
		t.Fatal("invalid save succeeded")
	}
	if _, err := queue.Store.GetDefinition(t.Context(), "w", def.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("failed save persisted definition: %v", err)
	}
	subscriptions, err := queue.Subscriptions(t.Context(), "w")
	if err != nil {
		t.Fatal(err)
	}
	for _, subscription := range subscriptions {
		if subscription.DefinitionID == def.ID {
			t.Fatal("failed save registered trigger")
		}
	}
}

func TestSaveCurrentAutomationValidatesBeforeWriting(t *testing.T) {
	store := &currentMemoryStore{}
	service := currentService(store)
	invalid := definition()
	invalid.Graph.WorkNodes[0].Timeout = "not-a-duration"
	_, err := service.SaveCurrentFlow(t.Context(), principal(iam.WorkspaceMember), invalid, 0)
	if err == nil || store.definition.Revision != 0 || store.revision.Definition.Revision != 0 {
		t.Fatalf("invalid snapshot persisted: %#v %v", store.definition, err)
	}
	if _, err = service.SaveCurrentFlow(t.Context(), principal(iam.WorkspaceViewer), definition(), 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer save: %v", err)
	}
}
