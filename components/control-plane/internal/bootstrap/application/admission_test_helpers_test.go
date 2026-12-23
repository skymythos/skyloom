package application

import (
	"context"
	"path/filepath"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

const admissionWorkspace = "11111111-1111-4111-8111-111111111111"

func admissionRegistry(t *testing.T) (*llmgateway.Registry, context.Context) {
	t.Helper()
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	if _, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
		ID: "apigo", Name: "LLM Gateway", BaseURL: "https://gateway.example.com/v1",
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
		Models:    map[string]llmgateway.Model{"luna": {ProviderID: "compatible", ModelID: "luna", Protocol: runnerv1.ModelProtocolOpenAIResponses, ContextWindowTokens: 128000, MaxOutputTokens: 8192, Pricing: llmcost.Prices{Input: 1}}},
	}}); err != nil {
		t.Fatal(err)
	}
	return registry, admin
}
