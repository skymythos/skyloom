package cowork

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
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

// 全部运行都按流程所在工作区准入：复用平台密钥，缺失时拒绝执行。
// 人和服务用户使用同一条规则，人不需要个人网关凭据。
func TestCoworkModelAdmissionRequiresPlatformCredential(t *testing.T) {
	t.Parallel()
	registry, admin := admissionRegistry(t)
	reference := llmgateway.ModelRef{GatewayID: "apigo", Model: "luna"}
	// 缺少平台密钥时不准入，已有工作区密钥也不能替代。
	if err := admitModel(t.Context(), registry, admissionWorkspace, reference); !errors.Is(err, agentsservice.ErrModelCredential) {
		t.Fatalf("admitted without any credential: %v", err)
	}
	if _, err := registry.SetWorkspace(admin, llmgateway.SetWorkspaceCredentialRequest{WorkspaceID: admissionWorkspace, GatewayID: "apigo", APIKey: "workspace-only"}); err != nil {
		t.Fatal(err)
	}
	if err := admitModel(t.Context(), registry, admissionWorkspace, reference); !errors.Is(err, agentsservice.ErrModelCredential) {
		t.Fatalf("admitted with only a workspace credential: %v", err)
	}
	if _, err := registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "test-only-platform"}); err != nil {
		t.Fatal(err)
	}
	resolved, err := registry.ResolveWorkspaceModel(t.Context(), admissionWorkspace, reference)
	if err != nil || resolved.Secret != "test-only-platform" {
		t.Fatalf("platform credential not reused: %v", err)
	}
	resolve := ModelResolver(registry)
	human := iam.Principal{SubjectID: "a04deae4", Status: iam.UserActive, WorkspaceIDs: []string{admissionWorkspace}}
	service := iam.Principal{SubjectID: "d2b54bb8", Kind: iam.UserKindService, Status: iam.UserActive, WorkspaceIDs: []string{admissionWorkspace}}
	def := automation.Definition{WorkspaceID: admissionWorkspace, Graph: automation.Graph{WorkNodes: []automation.Node{{ID: "a", Model: "apigo::luna"}}}}
	for _, principal := range []iam.Principal{human, service} {
		if _, err := resolve(iam.WithPrincipal(t.Context(), principal), principal, def); err != nil {
			t.Fatalf("%s rejected: %v", principal.SubjectID, err)
		}
	}
	def.Graph.WorkNodes[0].Model = "apigo::sol"
	if _, err := resolve(t.Context(), human, def); !errors.Is(err, agentsservice.ErrForbidden) {
		t.Fatalf("unknown model admitted: %v", err)
	}
	def.Graph.WorkNodes[0].Model = "apigo-luna"
	if _, err := resolve(t.Context(), human, def); !errors.Is(err, agentsservice.ErrInvalid) {
		t.Fatalf("malformed model key: %v", err)
	}
}

// Bind 冻结平台当前的密钥版本；轮换后 Resolve 仍按冻结版本解密，新的 Bind 使用新版本。
func TestCoworkModelsBindAndResolveFrozenRevision(t *testing.T) {
	t.Parallel()
	registry, admin := admissionRegistry(t)
	models := Models{Registry: registry}
	if _, err := models.Bind(t.Context(), admissionWorkspace, "apigo::luna", ""); !errors.Is(err, agentsservice.ErrModelCredential) {
		t.Fatalf("bind without credential: %v", err)
	}
	if _, err := models.Bind(t.Context(), admissionWorkspace, "apigo::sol", ""); !errors.Is(err, agentsservice.ErrModelBindingChanged) {
		t.Fatalf("bind unknown model: %v", err)
	}
	if _, err := models.Bind(t.Context(), admissionWorkspace, "luna", ""); !errors.Is(err, agentsservice.ErrModelBindingChanged) {
		t.Fatalf("bind malformed key: %v", err)
	}
	if _, err := registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "test-only-first"}); err != nil {
		t.Fatal(err)
	}
	binding, err := models.Bind(t.Context(), admissionWorkspace, "apigo::luna", "")
	if err != nil || binding.Validate() != nil || binding.CredentialSource != automation.CredentialSourcePlatform || binding.CredentialRevision != 1 || !binding.Pricing.Available() {
		t.Fatalf("binding = %+v, %v", binding, err)
	}
	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "test-only-second", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	credential, err := models.Resolve(t.Context(), admissionWorkspace, binding)
	if err != nil || credential.Secret.Reveal() != "test-only-first" || credential.BaseURL == "" || credential.ModelID != binding.ModelID {
		t.Fatalf("frozen credential = %v, %v", credential, err)
	}
	rotated, err := models.Bind(t.Context(), admissionWorkspace, "apigo::luna", "")
	if err != nil || rotated.CredentialRevision != 2 {
		t.Fatalf("new binding = %+v, %v", rotated, err)
	}
	missing := binding
	missing.CredentialRevision = 9
	if _, err = models.Resolve(t.Context(), admissionWorkspace, missing); !errors.Is(err, agentsservice.ErrModelCredential) {
		t.Fatalf("missing revision: %v", err)
	}
	gone := binding
	gone.Model = "sol"
	if _, err = models.Resolve(t.Context(), admissionWorkspace, gone); !errors.Is(err, agentsservice.ErrModelBindingChanged) {
		t.Fatalf("missing model: %v", err)
	}
	if err = modelLookupError(context.Canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("transient error = %v", err)
	}
}

// 模型列表只取配置了平台 Key 的模型，不要求重复配置工作区凭据。
func TestCoworkModelsListsGatewayModels(t *testing.T) {
	t.Parallel()
	registry, admin := admissionRegistry(t)
	models := Models{Registry: registry}
	if values, err := models.ListWorkspaceModels(t.Context(), admissionWorkspace); err != nil || len(values) != 0 {
		t.Fatalf("without credential = %v, %v", values, err)
	}
	if _, err := registry.SetWorkspace(admin, llmgateway.SetWorkspaceCredentialRequest{WorkspaceID: admissionWorkspace, GatewayID: "apigo", APIKey: "workspace-only"}); err != nil {
		t.Fatal(err)
	}
	if values, err := models.ListWorkspaceModels(t.Context(), admissionWorkspace); err != nil || len(values) != 0 {
		t.Fatalf("workspace-only models = %v, %v", values, err)
	}
	if _, err := registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "apigo", APIKey: "test-only-platform"}); err != nil {
		t.Fatal(err)
	}
	values, err := models.ListWorkspaceModels(t.Context(), admissionWorkspace)
	if err != nil || len(values) != 1 || values[0] != (agentsservice.WorkerModel{Key: "apigo::luna", ModelID: "luna", PricingKnown: true}) {
		t.Fatalf("models = %v, %v", values, err)
	}
	if _, err = models.ListWorkspaceModels(t.Context(), ""); !errors.Is(err, agentsservice.ErrInvalid) {
		t.Fatalf("empty workspace = %v", err)
	}
}
