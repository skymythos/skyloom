package application

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestWireAutopilotRoutesMemoryFallbackAndNilMux(t *testing.T) {
	if svc, err := wireAutopilotRoutes(nil, nil, foundation{}, services{}, nil, "", nil); err != nil || svc != nil {
		t.Fatalf("nil mux returned (%v, %v)", svc, err)
	}
	mux := http.NewServeMux()
	if svc, err := wireAutopilotRoutes(nil, mux, foundation{}, services{}, nil, "test-host", nil); err != nil || svc == nil {
		t.Fatalf("wireAutopilotRoutes = (%v, %v)", svc, err)
	}
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/v1/autopilot/agents?workspaceId=ws-1", ""},
		{http.MethodPost, "/api/autopilot/compat/openai/v1/agents/sessions", "{}"},
		{http.MethodPost, "/api/autopilot/compat/anthropic/v1/sessions", "{}"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s expected 403, got %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestOpenApiKeyCatalogListManagedAgentsAndPinnedImageLookup(t *testing.T) {
	store := autopilotservice.NewMemoryStore()
	svc := &autopilotservice.Service{Store: store}
	admin := iam.Principal{
		SubjectID: "u-1", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember,
		Memberships: []iam.Membership{{WorkspaceID: "ws-1", Role: iam.WorkspaceAdmin}},
	}
	agent, err := svc.SaveAgent(context.Background(), admin, autopilotservice.ManagedAgent{
		WorkspaceID: "ws-1",
		Name:        "Support Agent",
	}, 0)
	if err != nil {
		t.Fatalf("SaveAgent err = %v", err)
	}

	cat := &applicationOpenApiKeyCatalog{listManagedAgents: managedAgentCatalogLister(svc)}
	opts, err := cat.ListManagedAgents(context.Background(), "ws-1")
	if err != nil || len(opts) != 1 || opts[0].ID != agent.ID || opts[0].Status != "draft" {
		t.Fatalf("ListManagedAgents = %+v, err=%v", opts, err)
	}

	digestHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	images := []sandboxsettings.RuntimeImage{
		{ID: "img-agent", Enabled: true, Uses: []string{"agents"}, Image: "registry.example/agent@sha256:" + digestHex},
		{ID: "img-disabled", Enabled: false, Uses: []string{"agents"}, Image: "registry.example/disabled@sha256:" + digestHex},
	}
	gotKey, gotDigest, err := findPinnedAgentImage(images, "img-agent")
	if err != nil || gotKey != "img-agent" || gotDigest != "sha256:"+digestHex {
		t.Fatalf("findPinnedAgentImage = (%q, %q, %v)", gotKey, gotDigest, err)
	}
	if _, _, err := findPinnedAgentImage(images, "img-disabled"); err == nil {
		t.Fatal("expected disabled image lookup to fail")
	}
}

type fakeAutopilotSessionOrch struct {
	lastSpec managed.RunSpec
}

func (f *fakeAutopilotSessionOrch) SubmitSession(_ context.Context, spec managed.RunSpec) (managed.RunRecord, error) {
	f.lastSpec = spec
	return managed.RunRecord{WorkspaceID: spec.WorkspaceID, RunID: spec.RunID, State: managed.StateWaiting, WaitKind: managed.WaitKindIdleWarm, UpdatedAt: time.Now().UTC()}, nil
}

func (f *fakeAutopilotSessionOrch) GetRun(context.Context, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, managed.ErrRunNotFound
}

func (f *fakeAutopilotSessionOrch) AppendSessionTurn(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, nil
}

func (f *fakeAutopilotSessionOrch) ResolveToolApproval(context.Context, string, string, string, uint64, managed.ToolApprovalDecision) (managed.RunRecord, bool, error) {
	return managed.RunRecord{}, false, nil
}

func (f *fakeAutopilotSessionOrch) CancelRun(context.Context, string, string, string) (managed.RunRecord, error) {
	return managed.RunRecord{}, nil
}

func (f *fakeAutopilotSessionOrch) Live() *managed.LiveHub { return managed.NewLiveHub(4) }

func autopilotGatewayFixture(t *testing.T) (*llmgateway.Registry, context.Context) {
	t.Helper()
	reg, err := llmgateway.New(llmgateway.Config{
		Path:          filepath.Join(t.TempDir(), "gateway.json"),
		EncryptionKey: []byte("0123456789abcdef0123456789abcdef"),
	})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	if _, err := reg.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{
		ID: "gw-main", Name: "Main Gateway", BaseURL: "https://gw.example.com/v1",
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions},
		Models: map[string]llmgateway.Model{
			"claude-sonnet": {ProviderID: "anthropic", ModelID: "anthropic/claude-sonnet-4", Protocol: runnerv1.ModelProtocolAnthropicMessages, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages}, ContextWindowTokens: 200000, MaxOutputTokens: 8192, Pricing: llmcost.Prices{Input: 1}},
			"codex-mini":    {ProviderID: "openai", ModelID: "gpt-5.1-codex", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, ContextWindowTokens: 128000, MaxOutputTokens: 8192, Pricing: llmcost.Prices{Input: 1}},
			"qwen-chat":     {ProviderID: "compatible", ModelID: "qwen-plus", PreferredRuntimeID: "qwen", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}, Pricing: llmcost.Prices{Input: 1}},
			"plain-chat":    {ProviderID: "compatible", ModelID: "chat-v1", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}, Pricing: llmcost.Prices{Input: 1}},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "gw-main", APIKey: "sk-platform-test"}); err != nil {
		t.Fatal(err)
	}
	return reg, admin
}

func TestAutopilotSessionModelResolverFormatsAndFallbacks(t *testing.T) {
	reg, admin := autopilotGatewayFixture(t)
	wsID := "11111111-1111-4111-8111-111111111111"
	resolver := buildAutopilotSessionModelResolver(reg)

	// 未设置平台默认模型时，空 modelRef 选择工作区首个可用模型。
	rt, spec, err := resolver(t.Context(), wsID, "")
	if err != nil || rt == "" || spec.APIKey != "sk-platform-test" {
		t.Fatalf("fallback default model = (%q, %+v, %v)", rt, spec, err)
	}

	// 设置平台默认模型后，空 modelRef 优先使用平台默认模型。
	if _, err := reg.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: "gw-main", Model: "claude-sonnet"}); err != nil {
		t.Fatal(err)
	}
	rt, spec, err = resolver(t.Context(), wsID, "")
	if err != nil || rt != "pi" || spec.BaseURL != "https://gw.example.com" || spec.Protocol != string(runnerv1.ModelProtocolAnthropicMessages) {
		t.Fatalf("platform default model = (%q, %+v, %v)", rt, spec, err)
	}

	cases := []struct {
		ref      string
		wantRT   string
		wantID   string
		wantBase string
	}{
		{"gw-main::codex-mini", "codex", "gpt-5.1-codex", "https://gw.example.com/v1"},
		{"gw-main/codex-mini", "codex", "gpt-5.1-codex", "https://gw.example.com/v1"},
		{"codex-mini", "codex", "gpt-5.1-codex", "https://gw.example.com/v1"},
		{"anthropic/claude-sonnet-4", "pi", "anthropic/claude-sonnet-4", "https://gw.example.com"},
		{"qwen-chat", "qwen", "qwen-plus", "https://gw.example.com/v1"},
		{"plain-chat", "pi", "chat-v1", "https://gw.example.com/v1"},
	}
	for _, tc := range cases {
		gotRT, gotSpec, gotErr := resolver(t.Context(), wsID, tc.ref)
		if gotErr != nil || gotRT != tc.wantRT || gotSpec.ModelID != tc.wantID || gotSpec.BaseURL != tc.wantBase {
			t.Fatalf("ref=%q got (%q, %+v, %v), want rt=%q id=%q base=%q", tc.ref, gotRT, gotSpec, gotErr, tc.wantRT, tc.wantID, tc.wantBase)
		}
	}
	if _, _, err := resolver(t.Context(), wsID, "missing-model"); !errors.Is(err, autopilotservice.ErrInvalid) {
		t.Fatalf("unknown model err = %v, want ErrInvalid", err)
	}
}

func TestAutopilotSessionModelResolverErrorsAndRuntimeConfigure(t *testing.T) {
	reg, admin := autopilotGatewayFixture(t)
	wsID := "11111111-1111-4111-8111-111111111111"
	orch := &fakeAutopilotSessionOrch{}
	svc := &autopilotservice.Service{
		Store:               autopilotservice.NewMemoryStore(),
		Orch:                orch,
		ResolveSessionModel: buildAutopilotSessionModelResolver(reg),
	}
	member := iam.Principal{SubjectID: "u-1", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember, Memberships: []iam.Membership{{WorkspaceID: wsID, Role: iam.WorkspaceAdmin}}}
	agent, err := svc.SaveAgent(t.Context(), member, autopilotservice.ManagedAgent{
		WorkspaceID: wsID, Name: "Feishu Bot", Model: "codex-mini", Instructions: "Reply concisely.",
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PublishAgent(t.Context(), member, wsID, agent.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateSession(t.Context(), wsID, agent.ID, "im:feishu:ou_1", autopilotservice.CreateSessionInput{Channel: "feishu", InitialMessage: "在的嘛"}); err != nil {
		t.Fatalf("CreateSession err = %v", err)
	}
	node := orch.lastSpec.Nodes[0]
	if _, ok := agentruntime.Get(node.RuntimeID); !ok {
		t.Fatalf("unknown runtime %q", node.RuntimeID)
	}
	if _, err := agentruntime.Configure(node.RuntimeID, agentruntime.ModelConfiguration{
		ModelID: node.Model.ModelID, BaseURL: node.Model.BaseURL, Protocol: node.Model.Protocol,
		APIKeyEnv: node.Model.APIKeyEnv, ContextWindowTokens: node.Model.ContextWindowTokens, MaxOutputTokens: node.Model.MaxOutputTokens,
		Instructions: node.Model.Instructions,
	}); err != nil {
		t.Fatalf("agentruntime.Configure failed: %v", err)
	}

	// 无可用平台凭据时，空 modelRef 应返回 ErrUnavailable。
	emptyReg, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "empty.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	_ = admin
	if _, _, err := buildAutopilotSessionModelResolver(emptyReg)(t.Context(), wsID, ""); !errors.Is(err, autopilotservice.ErrUnavailable) {
		t.Fatalf("empty gateway err = %v, want ErrUnavailable", err)
	}
}
