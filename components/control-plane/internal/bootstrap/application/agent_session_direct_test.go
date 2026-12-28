package application

import (
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestAgentSessionModelConfigurationUsesModelProxy(t *testing.T) {
	t.Parallel()
	proxy := managed.NewModelProxy(managed.ModelProxyConfig{InternalBaseURL: "http://cp.internal:8082"})
	models := newAgentSessionModels(proxy)
	input := native.Model{Protocol: "openai-responses", ProviderID: "openai", BaseURL: "https://gateway.example/v1", APIKey: "user-key", ModelID: "frozen-model", Identity: "frozen-identity"}
	got, closeModel, err := models.Open(t.Context(), "workspace", "conversation", "turn-1", input)
	if err != nil {
		t.Fatal(err)
	}
	if got.APIKey == "user-key" || !strings.HasPrefix(got.APIKey, "fmg_") {
		t.Fatalf("expected ephemeral fmg_ proxy token, got %q", got.APIKey)
	}
	if !strings.HasPrefix(got.BaseURL, "http://cp.internal:8082/internal/managed-llm/fmg_") {
		t.Fatalf("expected proxied base URL, got %q", got.BaseURL)
	}
	closeModel()

	rotated := input
	rotated.APIKey = "rotated-user-key"
	got2, closeModel2, err := models.Open(t.Context(), "workspace", "conversation", "turn-2", rotated)
	if err != nil {
		t.Fatal(err)
	}
	defer closeModel2()
	if got2.APIKey != got.APIKey || got2.BaseURL != got.BaseURL {
		t.Fatalf("expected stable conversation proxy channel across turns, got (%q, %q) vs (%q, %q)", got2.BaseURL, got2.APIKey, got.BaseURL, got.APIKey)
	}

	smart, closeSmart, err := models.Open(t.Context(), "workspace", "conversation", "turn-2:smart-approval", rotated)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSmart()
	if smart.APIKey == got2.APIKey || smart.BaseURL == got2.BaseURL {
		t.Fatalf("expected isolated smart-approval channel, got %q", smart.APIKey)
	}

	other, closeOther, err := models.Open(t.Context(), "workspace", "conversation-b", "turn-1", rotated)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOther()
	if other.APIKey == got2.APIKey {
		t.Fatalf("expected distinct channel per conversation, got %q", other.APIKey)
	}
}
