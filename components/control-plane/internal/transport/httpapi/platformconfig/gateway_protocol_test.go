package platformconfighttp

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

func TestGatewaySavesCapabilitiesWithoutModelDefaults(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{LLMGateways: registry})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	input := `{"gateway":{"id":"platform","name":"Gateway","baseUrl":"https://gateway.example","models":[{"logicalName":"coding","providerId":"compatible","modelId":"model","contextWindowTokens":32768,"maxOutputTokens":4096,"supportedProtocols":["openai-chat-completions","openai-responses","anthropic-messages"]}]},"expectedRevision":0}`
	result := serve(handler, http.MethodPost, "/api/v1/llm-gateway/save", input, admin, "save-capabilities")
	envelope := assertEnvelope(t, result, http.StatusCreated, "ok")
	encoded, err := json.Marshal(envelope.Data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"protocol":"anthropic-messages"`) || strings.Contains(string(encoded), "defaultRuntimeId") {
		t.Fatalf("unexpected model defaults: %s", encoded)
	}
	items := serve(handler, http.MethodGet, "/api/v1/model/list-available", "", admin, "")
	assertEnvelope(t, items, http.StatusOK, "ok")
	if strings.Contains(items.Body.String(), "defaultRuntimeId") || !strings.Contains(items.Body.String(), "openai-responses") {
		t.Fatalf("available capabilities were not preserved: %s", items.Body.String())
	}
}

func TestGatewaySavesPreferredRuntimeAndKeepsLegacyDefaultIgnored(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{LLMGateways: registry})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	input := `{"gateway":{"id":"platform","name":"Gateway","baseUrl":"https://gateway.example","models":[{"logicalName":"coding","providerId":"compatible","modelId":"model","contextWindowTokens":32768,"maxOutputTokens":4096,"supportedProtocols":["openai-responses"],"preferredRuntimeId":"codex","defaultRuntimeId":"pi"}]},"expectedRevision":0}`
	result := serve(handler, http.MethodPost, "/api/v1/llm-gateway/save", input, admin, "save-preferred-runtime")
	envelope := assertEnvelope(t, result, http.StatusCreated, "ok")
	encoded, err := json.Marshal(envelope.Data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"preferredRuntimeId":"codex"`) || strings.Contains(string(encoded), "defaultRuntimeId") {
		t.Fatalf("unexpected model runtime projection: %s", encoded)
	}
}

func TestGatewayRejectsIncompatiblePreferredRuntime(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{LLMGateways: registry})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	input := `{"gateway":{"id":"platform","name":"Gateway","baseUrl":"https://gateway.example","models":[{"logicalName":"coding","providerId":"compatible","modelId":"model","contextWindowTokens":32768,"maxOutputTokens":4096,"supportedProtocols":["anthropic-messages"],"preferredRuntimeId":"codex"}]},"expectedRevision":0}`
	result := serve(handler, http.MethodPost, "/api/v1/llm-gateway/save", input, admin, "reject-preferred-runtime")
	assertEnvelope(t, result, http.StatusUnprocessableEntity, "gateway.invalid_models")
}

func TestGatewayRejectsExplicitEmptyCapabilitiesWithLegacyProtocol(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	handler := New(Config{LLMGateways: registry})
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	input := `{"gateway":{"id":"platform","name":"Gateway","baseUrl":"https://gateway.example","models":[{"logicalName":"coding","providerId":"compatible","modelId":"model","contextWindowTokens":32768,"maxOutputTokens":4096,"protocol":"openai-responses","supportedProtocols":[]}]},"expectedRevision":0}`
	result := serve(handler, http.MethodPost, "/api/v1/llm-gateway/save", input, admin, "empty-capabilities")
	assertEnvelope(t, result, http.StatusUnprocessableEntity, "gateway.invalid_models")
	gateways, err := registry.ListAdmin(iam.WithPrincipal(t.Context(), admin))
	if err != nil || len(gateways) != 0 {
		t.Fatalf("invalid save persisted a gateway: %#v, %v", gateways, err)
	}
}

func TestGatewayRejectsMissingModelCapacityBeforeWrite(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin}
	input := `{"gateway":{"id":"platform","name":"Gateway","baseUrl":"https://gateway.example","catalogType":"new-api","models":[{"logicalName":"coding","providerId":"compatible","modelId":"provider/model","supportedProtocols":["openai-chat-completions"]}]},"expectedRevision":0}`
	result := serve(New(Config{LLMGateways: registry}), http.MethodPost, "/api/v1/llm-gateway/save", input, admin, "reject-capacity")
	assertEnvelope(t, result, http.StatusUnprocessableEntity, "gateway.invalid_models")
	for _, field := range []string{"provider/model", "contextWindowTokens", "maxOutputTokens"} {
		if !strings.Contains(result.Body.String(), field) {
			t.Fatalf("missing %s in %s", field, result.Body.String())
		}
	}
	if _, err = registry.GetAdmin(iam.WithPrincipal(t.Context(), admin), "platform"); !errors.Is(err, llmgateway.ErrNotFound) {
		t.Fatalf("invalid request unexpectedly persisted a Gateway: %v", err)
	}
}
