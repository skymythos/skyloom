package agentsservice

import (
	"errors"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestMemberSavesCurrentFlowWithEnvironments(t *testing.T) {
	def := twoNodeDefinition("env-a", "env-b")
	service, store := environmentService(t, def, nil, &fakeWorker{})
	service.Environments = twoEnvironments()
	service.Store = &currentMemoryStore{memoryStore: *store}
	record, err := service.SaveCurrentFlow(t.Context(), principal(iam.WorkspaceMember), def, def.Revision)
	if err != nil || record.PublishedRevision == nil || *record.PublishedRevision != def.Revision+1 {
		t.Fatalf("SaveCurrentFlow = %#v, %v", record, err)
	}
}

func TestFlowWebhookSecretFollowsResourceWriteAccess(t *testing.T) {
	def := definition()
	def.Revision = 1
	service, store := environmentService(t, def, nil, &fakeWorker{})
	store.revision = automation.Revision{Definition: def}
	store.revision.Definition.Trigger = &automation.Trigger{Kind: automation.TriggerWebhook}
	service.Store = &currentMemoryStore{memoryStore: *store}
	service.Webhooks = FlowWebhooks{RootSecret: flowRoot}
	member, err := service.FlowTrigger(t.Context(), principal(iam.WorkspaceMember), "w", def.ID)
	if err != nil || member.Secret == "" {
		t.Fatalf("member FlowTrigger = %#v, %v", member, err)
	}
	viewer, err := service.FlowTrigger(t.Context(), principal(iam.WorkspaceViewer), "w", def.ID)
	if err != nil || viewer.Secret != "" || viewer.WebhookURL != member.WebhookURL {
		t.Fatalf("viewer FlowTrigger = %#v, %v", viewer, err)
	}
	if _, err := service.FlowTrigger(t.Context(), iam.Principal{SubjectID: "foreign"}, "w", def.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign FlowTrigger = %v", err)
	}
}
