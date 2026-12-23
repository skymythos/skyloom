package agentsservice

import (
	"context"
	"errors"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/webhookconfig"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestFlowTriggerUsesCurrentPlatformPublicAddress(t *testing.T) {
	q, _ := flowTriggerFixture(t)
	publishTrigger(t, q, "w", "public-hook", automation.TriggerWebhook)
	repo := webhookconfig.NewPostgresRepository(q.Store.Pool)
	if err := repo.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	q.Service.Webhooks.ResolveBaseURL = repo.PublicBaseURL
	q.Service.Webhooks.BaseURL = "https://stale.example"
	for index, base := range []string{"https://first.example", "https://second.example", ""} {
		if _, err := repo.Save(t.Context(), base, "https://console.example", uint64(index)); err != nil {
			t.Fatal(err)
		}
		view, err := q.Service.FlowTrigger(t.Context(), flowAdmin(), "w", "public-hook")
		if err != nil || view.WebhookURL != base+"/hooks/cowork/flows/w/public-hook" {
			t.Fatalf("flow=%+v %v", view, err)
		}
		trigger := &automation.Trigger{Kind: automation.TriggerEvent, ConnectorID: "github-com", EventTypes: []string{"github.push"}}
		if err := q.Service.eventTriggerView(t.Context(), flowAdmin(), "w", trigger, &view); err != nil || view.WebhookURL != base+"/hooks/connectors/github-com" {
			t.Fatalf("connector=%+v %v", view, err)
		}
	}
	failure := errors.New("platform setting lookup failed")
	q.Service.Webhooks.ResolveBaseURL = func(context.Context) (string, error) { return "", failure }
	if _, err := q.Service.FlowTrigger(t.Context(), flowAdmin(), "w", "public-hook"); !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if err := q.Service.eventTriggerView(t.Context(), flowAdmin(), "w", &automation.Trigger{ConnectorID: "github-com"}, &FlowTriggerView{}); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}
