package connectorevents

import (
	"errors"
	"net/http"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestGlobalReadinessAcrossWorkspaces(t *testing.T) {
	sources := fakeSources{sources: []ConnectorSource{{ID: "github-com", Provider: "github", Enabled: true}}}
	evidence := verifiedEvidence(t, "w")
	store := &memorySettings{values: map[string]agentsservice.ConnectorWebhookSettings{"github-com": {Enabled: true}}}
	h := New(Config{Sources: sources, Evidence: evidence, Settings: store, RootSecret: testRootSecret})
	for _, workspace := range []string{"w", "other"} {
		p := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{workspace}, Memberships: []iam.Membership{{WorkspaceID: workspace, Role: iam.WorkspaceMember}}}
		got := serveAPI(t, h, p, http.MethodGet, PathPrefix+"connectors?workspaceId="+workspace)
		if got.Code != 200 || envelopeData(t, got)["connectors"].([]any)[0].(map[string]any)["ready"] != true {
			t.Fatalf("workspace %s: %d %s", workspace, got.Code, got.Body)
		}
	}
	h.config.RootSecret = "different-root-secret-for-testing-123"
	got := serveAPI(t, h, workspaceMember(), http.MethodGet, PathPrefix+"connectors?workspaceId=w")
	if item := envelopeData(t, got)["connectors"].([]any)[0].(map[string]any); item["reason"] != ConnectorReasonNotConfigured {
		t.Fatalf("rotation: %v", item)
	}
	store.values["github-com"] = agentsservice.ConnectorWebhookSettings{}
	got = serveAPI(t, h, workspaceMember(), http.MethodGet, PathPrefix+"connectors?workspaceId=w")
	if item := envelopeData(t, got)["connectors"].([]any)[0].(map[string]any); item["reason"] != ConnectorReasonWebhookDisabled {
		t.Fatalf("disabled: %v", item)
	}
	store.err = errors.New("database failure")
	got = serveAPI(t, h, workspaceMember(), http.MethodGet, PathPrefix+"connectors?workspaceId=w")
	if got.Code != 503 {
		t.Fatalf("read failure: %d", got.Code)
	}
}
