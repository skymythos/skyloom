package platformconfighttp

import (
	"net/http"
	"path/filepath"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestDeveloperCLIHTTPDisablesUnavailableProfile(t *testing.T) {
	for _, failure := range []string{"protocol_changed", "model_removed"} {
		t.Run(failure, func(t *testing.T) {
			registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
			if err != nil {
				t.Fatal(err)
			}
			admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
			ctx := iam.WithPrincipal(t.Context(), admin)
			gateway := llmgateway.Gateway{ID: "platform", Name: "LLM Gateway", BaseURL: "https://gateway.example.com/v1", Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}, Models: map[string]llmgateway.Model{
				"old": {ProviderID: "compatible", ModelID: "old", Protocol: runnerv1.ModelProtocolOpenAIResponses},
				"new": {ProviderID: "compatible", ModelID: "new", Protocol: runnerv1.ModelProtocolOpenAIResponses},
			}}
			saved, err := registry.Save(ctx, llmgateway.SaveRequest{Gateway: gateway})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := registry.SetPlatform(ctx, llmgateway.SetPlatformCredentialRequest{GatewayID: "platform", APIKey: "test-only-secret"}); err != nil {
				t.Fatal(err)
			}
			if _, err := registry.ConfigureDeveloperAgentCLIProfile(ctx, llmgateway.ConfigureDeveloperAgentCLIProfileRequest{CLIID: "codex", Enabled: true, GatewayID: "platform", Model: "old"}); err != nil {
				t.Fatal(err)
			}
			old := gateway.Models["old"]
			old.Protocol = runnerv1.ModelProtocolAnthropicMessages
			gateway.Models["old"] = old
			if failure == "model_removed" {
				delete(gateway.Models, "old")
			}
			if _, err := registry.Save(ctx, llmgateway.SaveRequest{Gateway: gateway, ExpectedRevision: saved.Revision}); err != nil {
				t.Fatal(err)
			}
			handler := New(Config{LLMGateways: registry})
			path := "/api/v1/developer-agent-cliprofiles/configure"
			assertEnvelope(t, serve(handler, http.MethodPost, path, `{"cliId":"codex","enabled":false,"expectedRevision":1}`, admin, "disable"), http.StatusOK, "ok")
			profiles, err := registry.ListDeveloperAgentCLIProfiles(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, profile := range profiles {
				if profile.CLIID == "codex" && (profile.Enabled || profile.Model != "old" || profile.Revision != 2 || profile.Status != "disabled") {
					t.Fatalf("disabled profile = %#v", profile)
				}
			}
			assertEnvelope(t, serve(handler, http.MethodPost, path, `{"cliId":"codex","enabled":true,"gatewayId":"platform","model":"old","expectedRevision":2}`, admin, "invalid-enable"), http.StatusBadRequest, "http.invalid_request")
			assertEnvelope(t, serve(handler, http.MethodPost, path, `{"cliId":"codex","enabled":true,"gatewayId":"platform","model":"new","expectedRevision":2}`, admin, "repair"), http.StatusOK, "ok")
			assertEnvelope(t, serve(handler, http.MethodPost, path, `{"cliId":"codex","enabled":false,"expectedRevision":2}`, admin, "stale"), http.StatusConflict, "gateway.revision_conflict")
			assertEnvelope(t, serve(handler, http.MethodPost, path, `{"cliId":"codex","enabled":false,"expectedRevision":3,"unexpected":true}`, admin, "unknown"), http.StatusBadRequest, "http.invalid_request")
		})
	}
}

func TestDeveloperCLIHTTPDisablesAutomaticProfileWithoutModel(t *testing.T) {
	for _, hasCandidate := range []bool{true, false} {
		t.Run(map[bool]string{true: "compatible model", false: "empty catalog"}[hasCandidate], func(t *testing.T) {
			registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
			if err != nil {
				t.Fatal(err)
			}
			admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
			ctx := iam.WithPrincipal(t.Context(), admin)
			if hasCandidate {
				gateway := llmgateway.Gateway{ID: "gateway", Name: "LLM Gateway", BaseURL: "https://gateway.example/v1", Models: map[string]llmgateway.Model{
					"coding": {ProviderID: "openai", ModelID: "coding", Protocol: runnerv1.ModelProtocolOpenAIResponses},
				}}
				if _, err := registry.Save(ctx, llmgateway.SaveRequest{Gateway: gateway}); err != nil {
					t.Fatal(err)
				}
			}
			handler := New(Config{LLMGateways: registry})
			assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/developer-agent-cliprofiles/list", "", admin, "list-auto"), http.StatusOK, "ok")
			assertEnvelope(t, serve(handler, http.MethodPost, "/api/v1/developer-agent-cliprofiles/configure", `{"cliId":"codex","enabled":false,"expectedRevision":0}`, admin, "disable-auto"), http.StatusOK, "ok")
			assertEnvelope(t, serve(handler, http.MethodGet, "/api/v1/developer-agent-cliprofiles/list", "", admin, "list-disabled"), http.StatusOK, "ok")
			profiles, err := registry.ListDeveloperAgentCLIProfiles(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, profile := range profiles {
				if profile.CLIID == "codex" && (profile.Enabled || profile.Status != "disabled" || profile.Revision != 1 || profile.GatewayID != "" || profile.Model != "") {
					t.Fatalf("automatic profile was not disabled: %#v", profile)
				}
			}
		})
	}
}
