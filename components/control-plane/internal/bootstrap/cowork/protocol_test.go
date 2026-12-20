package cowork

import (
	"errors"
	"fmt"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func configureCoworkProtocols(t *testing.T, registry *llmgateway.Registry, protocols []runnerv1.ModelProtocol) {
	t.Helper()
	ctx := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	gateway, err := registry.GetAdmin(ctx, "gateway")
	if err != nil {
		t.Fatal(err)
	}
	gateway.BaseURL = "https://gateway.example"
	model := gateway.Models["model"]
	model.SupportedProtocols = protocols
	model.ContextWindowTokens, model.MaxOutputTokens = 100000, 10000
	gateway.Models["model"] = model
	if _, err = registry.Save(ctx, llmgateway.SaveRequest{Gateway: gateway, ExpectedRevision: gateway.Revision}); err != nil {
		t.Fatal(err)
	}
	statuses, err := registry.StatusPlatform(ctx, "gateway")
	if err != nil || len(statuses) != 1 {
		t.Fatalf("platform credential status: %v", err)
	}
	if _, err = registry.SetPlatform(ctx, llmgateway.SetPlatformCredentialRequest{GatewayID: "gateway", APIKey: "platform-secret", ExpectedRevision: statuses[0].Revision}); err != nil {
		t.Fatal(err)
	}
}

func TestCoworkHubSelectsRuntimeFromAdvertisedProtocols(t *testing.T) {
	t.Parallel()
	registry := hubRegistry(t)
	configureCoworkProtocols(t, registry, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses})
	role := &assetlibrary.ManagedRoleSpec{Instructions: "Check", DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}}
	resolver := HubAgents{Models: registry, Roles: &publishedHubFixture{lock: collaboration.AgentLock{ManagedRole: role, ReleaseDigest: "digest", ReleaseVersion: "1.0.0"}}}
	ref := automation.AgentReference{AssetID: "hub", ReleaseID: "release", Version: "1.0.0", Digest: "digest"}
	agent, err := resolver.Resolve(t.Context(), credentialMemberPrincipal(), credentialWorkspace, ref, "")
	if err != nil || agent.RuntimeID != "pi" {
		t.Fatalf("Messages must select Pi by default: %+v, %v", agent, err)
	}
	configureCoworkProtocols(t, registry, []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses})
	agent, err = resolver.Resolve(t.Context(), credentialMemberPrincipal(), credentialWorkspace, ref, "")
	if err != nil || agent.RuntimeID != "codex" {
		t.Fatalf("Responses must select Codex: %+v, %v", agent, err)
	}
}

func TestCoworkModelsFreezeAndRestoreProtocolPerRuntime(t *testing.T) {
	t.Parallel()
	registry := hubRegistry(t)
	configureCoworkProtocols(t, registry, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses})
	models := Models{Registry: registry}
	bindings := map[string]automation.ModelBinding{}
	for runtimeID, protocol := range map[string]string{"codex": "openai-responses", "deepseek": "anthropic-messages", "pi": "anthropic-messages"} {
		binding, err := models.Bind(t.Context(), credentialWorkspace, "gateway::model", runtimeID)
		if err != nil || binding.RuntimeID != runtimeID || binding.Protocol != protocol {
			t.Fatalf("runtime %s: binding=%+v err=%v", runtimeID, binding, err)
		}
		bindings[runtimeID] = binding
		credential, err := models.Resolve(t.Context(), credentialWorkspace, binding)
		wantURL := "https://gateway.example"
		if runtimeID == "codex" {
			wantURL += "/v1"
		}
		if err != nil || credential.Protocol != protocol || credential.BaseURL != wantURL {
			t.Fatalf("runtime %s: wrong frozen protocol or endpoint: %v, %v", runtimeID, credential, err)
		}
	}
	if _, err := models.Bind(t.Context(), credentialWorkspace, "gateway::model", "unknown"); !errors.Is(err, agentsservice.ErrModelBindingChanged) {
		t.Fatalf("unknown runtime accepted: %v", err)
	}
	configureCoworkProtocols(t, registry, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages})
	if _, err := models.Resolve(t.Context(), credentialWorkspace, bindings["codex"]); !errors.Is(err, agentsservice.ErrModelBindingChanged) {
		t.Fatalf("withdrawn frozen Responses protocol accepted: %v", err)
	}
	if _, err := models.Resolve(t.Context(), credentialWorkspace, bindings["deepseek"]); err != nil {
		t.Fatalf("unrelated supported binding changed: %v", err)
	}
}

func TestCoworkRuntimeOverrideUsesModelCapabilities(t *testing.T) {
	t.Parallel()
	model := llmgateway.ResolvedModel{Protocol: runnerv1.ModelProtocolAnthropicMessages, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}}
	for _, tc := range []struct {
		runtime    string
		capacities bool
		want       string
	}{
		{"", false, "codex"}, {"", true, "pi"}, {"codex", false, "codex"}, {"pi", false, ""}, {"deepseek", false, ""}, {"pi", true, "pi"}, {"deepseek", true, "deepseek"}, {"unknown", true, ""}, {" codex ", true, ""},
	} {
		t.Run(fmt.Sprintf("%s/capacities=%t", tc.runtime, tc.capacities), func(t *testing.T) {
			candidate := model
			if tc.capacities {
				candidate.ContextWindowTokens, candidate.MaxOutputTokens = 100000, 10000
			}
			runtimeID, err := agentRuntime(candidate, tc.runtime)
			if tc.want == "" {
				if !errors.Is(err, agentsservice.ErrInvalid) {
					t.Fatalf("unsupported override accepted: %q, %v", runtimeID, err)
				}
				return
			}
			if err != nil || runtimeID != tc.want {
				t.Fatalf("runtime=%q err=%v want=%q", runtimeID, err, tc.want)
			}
		})
	}
	model.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}
	if _, err := agentRuntime(model, "claude"); !errors.Is(err, agentsservice.ErrInvalid) {
		t.Fatalf("unadvertised legacy protocol accepted: %v", err)
	}
	model.SupportedProtocols = nil
	for _, override := range []string{"", "claude", "codex"} {
		if _, err := agentRuntime(model, override); !errors.Is(err, agentsservice.ErrInvalid) {
			t.Fatalf("missing model capabilities accepted for %q: %v", override, err)
		}
	}
}

func TestCoworkHubOverrideChangesRuntimeWithoutChangingAgentModel(t *testing.T) {
	t.Parallel()
	registry := hubRegistry(t)
	configureCoworkProtocols(t, registry, []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses})
	role := &assetlibrary.ManagedRoleSpec{Instructions: "Check", DefaultModel: &assetlibrary.ManagedModelRecommendation{GatewayID: "gateway", Model: "model"}}
	resolver := HubAgents{Models: registry, Roles: &publishedHubFixture{lock: collaboration.AgentLock{ManagedRole: role, ReleaseDigest: "digest", ReleaseVersion: "1.0.0"}}}
	ref := automation.AgentReference{AssetID: "hub", ReleaseID: "release", Version: "1.0.0", Digest: "digest"}
	agent, err := resolver.Resolve(t.Context(), credentialMemberPrincipal(), credentialWorkspace, ref, "codex")
	if err != nil || agent.RuntimeID != "codex" || agent.Model != "gateway::model" {
		t.Fatalf("override=%+v, %v", agent, err)
	}
	binding, err := (Models{Registry: registry}).Bind(t.Context(), credentialWorkspace, agent.Model, agent.RuntimeID)
	if err != nil || binding.Protocol != "openai-responses" || binding.RuntimeID != "codex" {
		t.Fatalf("wrong overridden protocol snapshot: %+v, %v", binding, err)
	}
	automatic, err := resolver.Resolve(t.Context(), credentialMemberPrincipal(), credentialWorkspace, ref, "")
	if err != nil || automatic.RuntimeID != "pi" || role.DefaultModel.Model != "model" {
		t.Fatalf("override changed Hub default: %+v, %v", automatic, err)
	}
}
