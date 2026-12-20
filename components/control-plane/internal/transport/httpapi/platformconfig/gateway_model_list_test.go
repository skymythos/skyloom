package platformconfighttp

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestModelListProjectsGatewayAndModelBaseURLsWithoutCredentials(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", PlatformRole: iam.PlatformRoleAdmin})
	_, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
		ID: "platform", Name: "Custom Gateway", BaseURL: "https://gateway.example/v1",
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
		Models:    map[string]llmgateway.Model{"coding": {ProviderID: "compatible", ModelID: "coding", IconBrand: "qwen", Protocol: runnerv1.ModelProtocolOpenAIResponses, BaseURL: "https://model.example/v1"}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "platform", APIKey: "test-only-secret"}); err != nil {
		t.Fatal(err)
	}

	handler := New(Config{LLMGateways: registry, Models: denyingTaskModelAuthorizer{}})
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"workspace-a"}}
	recorder := serve(handler, http.MethodGet, "/api/v1/model/list-available", "", member, "")
	envelope := assertEnvelope(t, recorder, http.StatusOK, "ok")
	items, ok := envelope.Data.([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("model list = %#v, want one item for an ordinary member", envelope.Data)
	}
	item, ok := items[0].(map[string]any)
	if !ok || item["gatewayBaseUrl"] != "https://gateway.example/v1" || item["baseUrl"] != "https://model.example/v1" || item["iconBrand"] != "qwen" {
		t.Fatalf("projected model = %#v, want distinct gateway and model URLs", items[0])
	}
	if recorder.Body.String() == "" || strings.Contains(recorder.Body.String(), "test-only-secret") {
		t.Fatalf("model list leaked credential or returned empty body: %s", recorder.Body.String())
	}

	workspaceList := serve(handler, http.MethodGet, "/api/v1/model/list-available?workspaceId=workspace-a", "", member, "")
	workspaceEnvelope := assertEnvelope(t, workspaceList, http.StatusOK, "ok")
	if filtered, ok := workspaceEnvelope.Data.([]any); !ok || len(filtered) != 0 {
		t.Fatalf("workspace model list = %#v, want unauthorized model filtered", workspaceEnvelope.Data)
	}
	assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/model/list-available?workspaceId=workspace-b", "", member, ""), http.StatusForbidden, "auth.forbidden")
}

type denyingTaskModelAuthorizer struct{}

func (denyingTaskModelAuthorizer) AuthorizeTaskModel(context.Context, iam.Principal, string, string, string) error {
	return errors.New("model access denied")
}
