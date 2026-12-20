package agentsservice

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestPostgresEditingSaveKeepsCurrentSnapshotPauseAndTrigger(t *testing.T) {
	queue, _ := flowTriggerFixture(t)
	queue.Service.Lifecycle = queue.Store
	def := definition()
	def.Trigger = &automation.Trigger{Kind: automation.TriggerWebhook}
	current, err := queue.Service.SaveCurrentFlow(t.Context(), flowAdmin(), def, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = queue.Service.SetPaused(t.Context(), flowAdmin(), "w", current.ID, true); err != nil {
		t.Fatal(err)
	}
	before, err := queue.Subscriptions(t.Context(), "w")
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := queue.Store.LatestRevision(t.Context(), "w", current.ID)
	if err != nil {
		t.Fatal(err)
	}
	def.Name, def.Trigger = "Unfinished editor input", &automation.Trigger{Kind: automation.TriggerEvent}
	def.Repositories = []automation.Repository{{URL: "https://"}}
	def.Graph.WorkNodes[0].AgentRef = nil
	def.Graph.WorkNodes[0].Timeout = "half-duration"
	edited, err := queue.Service.SaveFlow(t.Context(), flowAdmin(), def, 1)
	if err != nil || edited.Revision != 2 || !edited.Paused || edited.PublishedRevision == nil || *edited.PublishedRevision != 1 {
		t.Fatalf("editor save changed lifecycle: %#v %v", edited, err)
	}
	after, err := queue.Subscriptions(t.Context(), "w")
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("editing changed trigger: %#v %#v %v", before, after, err)
	}
	latest, err := queue.Store.LatestRevision(t.Context(), "w", current.ID)
	if err != nil || !reflect.DeepEqual(frozen, latest) || automation.Verify(latest) != nil {
		t.Fatalf("editing changed runtime snapshot: %#v %v", latest, err)
	}
	if _, err = queue.Service.SaveCurrentFlow(t.Context(), flowAdmin(), def, 2); err == nil {
		t.Fatal("strict final save accepted unfinished editor input")
	}
	retained, err := queue.Store.GetDefinition(t.Context(), "w", current.ID)
	if err != nil || retained.Revision != 2 || len(retained.Repositories) != 1 || retained.Repositories[0].URL != "https://" {
		t.Fatalf("failed final save lost editor input: %#v %v", retained, err)
	}
}

func TestPostgresEditingNewTriggerDoesNotBecomeExecutable(t *testing.T) {
	queue, _ := flowTriggerFixture(t)
	def := definition()
	def.ID, def.Trigger = "draft-only-hook", &automation.Trigger{Kind: automation.TriggerWebhook}
	if _, err := queue.Service.SaveFlow(t.Context(), flowAdmin(), def, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Store.LatestRevision(t.Context(), "w", def.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("editing generated runtime snapshot: %v", err)
	}
	subscriptions, err := queue.Subscriptions(t.Context(), "w")
	if err != nil {
		t.Fatal(err)
	}
	for _, subscription := range subscriptions {
		if subscription.DefinitionID == def.ID {
			t.Fatal("editing registered webhook")
		}
	}
}

func TestEditingSaveClearsExecutionAndKeepsSourceAuthorization(t *testing.T) {
	store := &currentMemoryStore{}
	service := currentService(store)
	def := definition()
	def.RunAs, def.UpdatedBy = "foreign-actor", "foreign-actor"
	def.Graph.WorkNodes[0].RuntimeID = "injected-runtime"
	saved, err := service.SaveFlow(t.Context(), principal(iam.WorkspaceMember), def, 0)
	if err != nil || saved.RunAs != "member" || saved.UpdatedBy != "member" || saved.Graph.WorkNodes[0].Prompt != "" || saved.Graph.WorkNodes[0].Model != "" || saved.Graph.WorkNodes[0].RuntimeID != "" {
		t.Fatalf("editing trusted supplied execution metadata: %#v %v", saved, err)
	}
	if _, err = service.SaveFlow(t.Context(), principal(iam.WorkspaceViewer), def, 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("viewer: %v", err)
	}
	def.WorkspaceID = "foreign"
	if _, err = service.SaveFlow(t.Context(), principal(iam.WorkspaceMember), def, 1); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign workspace: %v", err)
	}
}

func TestEditingDefinitionEnforcesStorageBoundaries(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(*automation.Definition)
	}{
		{"empty identity", func(def *automation.Definition) { def.ID = " " }},
		{"long identity", func(def *automation.Definition) { def.ID = strings.Repeat("a", 101) }},
		{"long name", func(def *automation.Definition) { def.Name = strings.Repeat("a", 201) }},
		{"empty node identity", func(def *automation.Definition) { def.Graph.WorkNodes[0].ID = " " }},
		{"long node identity", func(def *automation.Definition) { def.Graph.WorkNodes[0].ID = strings.Repeat("a", 101) }},
		{"duplicate nodes", func(def *automation.Definition) {
			def.Graph.WorkNodes = append(def.Graph.WorkNodes, def.Graph.WorkNodes[0])
		}},
		{"too many nodes", func(def *automation.Definition) { def.Graph.WorkNodes = make([]automation.Node, 65) }},
		{"large payload", func(def *automation.Definition) { def.Description = strings.Repeat("a", 2<<20) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			def := definition()
			test.mutate(&def)
			if err := validateEditingDefinition(def); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid editor storage accepted: %v", err)
			}
		})
	}
	def := definition()
	def.Name, def.Graph.WorkNodes = "", nil
	if err := validateEditingDefinition(def); err != nil {
		t.Fatalf("unfinished name/graph rejected: %v", err)
	}
	service := &Service{}
	if _, err := service.SaveFlow(t.Context(), principal(iam.WorkspaceMember), def, 0); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("missing store: %v", err)
	}
}
