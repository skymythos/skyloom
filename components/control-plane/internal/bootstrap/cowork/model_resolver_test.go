package cowork

import (
	"errors"
	"path/filepath"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// 发布检查只准入步骤的模型，不再按注册表锁定 Skill 和 MCP。
func TestCoworkModelResolverAdmitsEveryStepModel(t *testing.T) {
	t.Parallel()
	const workspaceID = "11111111-1111-4111-8111-111111111111"
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}}
	ctx := iam.WithPrincipal(t.Context(), admin)
	if _, err = registry.Save(ctx, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
		ID: "apigo", Name: "LLM Gateway", BaseURL: "https://gateway.example.com/v1",
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
		Models: map[string]llmgateway.Model{
			"luna": {ProviderID: "compatible", ModelID: "luna", Protocol: runnerv1.ModelProtocolOpenAIResponses},
			"sol":  {ProviderID: "compatible", ModelID: "sol", Protocol: runnerv1.ModelProtocolOpenAIResponses},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(ctx, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "test-only-secret"}); err != nil {
		t.Fatal(err)
	}
	member := iam.Principal{SubjectID: "member", Status: iam.UserActive, WorkspaceIDs: []string{workspaceID}}
	if _, err = registry.SetCurrent(iam.WithPrincipal(t.Context(), member), llmgateway.SetCredentialRequest{GatewayID: "apigo", APIKey: "member-secret"}); err != nil {
		t.Fatal(err)
	}
	memberCtx := iam.WithPrincipal(t.Context(), member)
	resolve := ModelResolver(registry)
	def := automation.Definition{WorkspaceID: workspaceID, Graph: automation.Graph{WorkNodes: []automation.Node{
		{ID: "a", Model: "apigo::luna", ModelMode: "pool", FallbackModel: "apigo::sol", Capabilities: []string{"skill/0b6f2c1e-7a4d-4c1b-9f3e-2d5a6b7c8d9e@1.0.0"}},
	}}}
	locks, err := resolve(memberCtx, member, def)
	if err != nil || len(locks) != 0 {
		t.Fatal(locks, err)
	}
	for _, model := range []string{"luna", "apigo::luna::x"} {
		def.Graph.WorkNodes[0].Model = model
		if _, err = resolve(memberCtx, member, def); !errors.Is(err, agentsservice.ErrInvalid) {
			t.Fatal(model, err)
		}
	}
	def.Graph.WorkNodes[0].Model = "apigo::missing"
	if _, err = resolve(memberCtx, member, def); !errors.Is(err, agentsservice.ErrForbidden) {
		t.Fatal(err)
	}
}
