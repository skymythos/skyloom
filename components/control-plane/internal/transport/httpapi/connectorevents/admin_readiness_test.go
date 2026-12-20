package connectorevents

import (
	"net/http"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
)

func TestAdminReadinessAndService(t *testing.T) {
	store := &memorySettings{values: map[string]agentsservice.ConnectorWebhookSettings{}}
	evidence := verifiedEvidence(t, "w")
	verification := evidence.byKey[agentsservice.GlobalConnectorEventScope+"\x00github-com"]
	verification.VerifiedAt = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	evidence.byKey[agentsservice.GlobalConnectorEventScope+"\x00github-com"] = verification
	h := New(Config{Connectors: defaultLookup(), Settings: store, Evidence: evidence, RootSecret: testRootSecret, ListenAddress: "127.0.0.1:8081", PublicBaseURL: "https://hooks.example"})
	target := PathPrefix + "admin-get?connectorId=github-com"
	got := serveAPI(t, h, platformOperator(), http.MethodGet, target)
	if data := envelopeData(t, got); data["reason"] != ConnectorReasonWebhookDisabled {
		t.Fatalf("disabled: %v", data)
	}
	store.values["github-com"] = agentsservice.ConnectorWebhookSettings{Enabled: true, Revision: 1}
	got = serveAPI(t, h, platformOperator(), http.MethodGet, target)
	if data := envelopeData(t, got); data["ready"] != true || data["verifiedAt"] != "2026-01-02T03:04:05Z" {
		t.Fatalf("ready: %v", data)
	}
	h.config.RootSecret = ""
	got = serveAPI(t, h, platformOperator(), http.MethodGet, target)
	if data := envelopeData(t, got); data["reason"] != ConnectorReasonNotConfigured || data["secret"] != nil {
		t.Fatalf("missing root: %v", data)
	}
	got = serveAPI(t, h, platformOperator(), http.MethodGet, PathPrefix+"service")
	if data := envelopeData(t, got); got.Code != 200 || data["listenAddress"] != "127.0.0.1:8081" || data["publicBaseUrl"] != "https://hooks.example" {
		t.Fatalf("service: %d %v", got.Code, data)
	}
}
