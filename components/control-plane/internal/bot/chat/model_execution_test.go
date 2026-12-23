package workspaceagent_test

import (
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// 自动选择 CLI 仍使用本人凭据，不读取旧默认 CLI。
func TestModelExecutionUsesPersonalCredentialAndProtocolRuntime(t *testing.T) {
	gateway, models, admin, user := credentialBoundaryModels(t)
	if _, err := models.LockModelExecution(user, nil); !errors.Is(err, workspaceagent.ErrPersonalCredentialUnavailable) {
		t.Fatalf("platform fallback=%v", err)
	}
	if _, err := gateway.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "models", APIKey: "personal"}); err != nil {
		t.Fatal(err)
	}
	if execution, err := models.LockModelExecution(user, nil); err != nil || execution.RuntimeID != "codex" {
		t.Fatalf("Responses selection=%+v, %v", execution, err)
	}
	catalog, _ := gateway.GetAdmin(admin, "models")
	model := catalog.Models["coding"]
	model.DefaultRuntimeID, model.ContextWindowTokens, model.MaxOutputTokens = "codex", 100000, 10000
	catalog.Models["coding"] = model
	catalog, err := gateway.Save(admin, llmgateway.SaveRequest{Gateway: catalog, ExpectedRevision: catalog.Revision})
	if err != nil {
		t.Fatal(err)
	}
	first, err := models.LockModelExecution(user, &workspaceagent.ModelRef{GatewayID: "models", Model: "coding"})
	if err != nil || first.RuntimeID != "codex" || first.Model.CredentialUserID != "user-a" {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	model.DefaultRuntimeID = "claude"
	catalog.Models["coding"] = model
	if _, err = gateway.Save(admin, llmgateway.SaveRequest{Gateway: catalog, ExpectedRevision: catalog.Revision}); err != nil {
		t.Fatal(err)
	}
	second, err := models.LockModelExecution(user, nil)
	if err != nil || second.RuntimeID != "codex" || first.RuntimeID != "codex" {
		t.Fatalf("first=%+v second=%+v err=%v", first, second, err)
	}
	frozen, err := models.ResolvePersonal(user, first.Model)
	if err != nil || frozen.APIKey != "personal" {
		t.Fatalf("frozen=%+v err=%v", frozen, err)
	}
}

func TestModelExecutionRejectsUnavailableRuntimeAndScope(t *testing.T) {
	for _, tc := range []struct {
		runtime         string
		protocol        runnerv1.ModelProtocol
		context, output int
	}{
		{"missing", "unknown", 0, 0},
		{"codex", runnerv1.ModelProtocolOpenAIChatCompletions, 0, 0},
		{"pi", runnerv1.ModelProtocolOpenAIChatCompletions, 0, 10},
	} {
		catalog := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{DefaultRuntimeID: tc.runtime, Protocol: tc.protocol, SupportedProtocols: []runnerv1.ModelProtocol{tc.protocol}, ContextWindowTokens: tc.context, MaxOutputTokens: tc.output}}
		models, _ := workspaceagent.NewPlatformModelResolver(catalog)
		_, _, _, user := credentialBoundaryModels(t)
		if _, err := models.LockModelExecution(user, nil); !errors.Is(err, workspaceagent.ErrModelRuntimeUnavailable) {
			t.Fatalf("%s err=%v", tc.runtime, err)
		}
		if _, err := models.LockModelExecution(t.Context(), nil); !errors.Is(err, workspaceagent.ErrForbidden) {
			t.Fatalf("scope=%v", err)
		}
	}
	models, _ := workspaceagent.NewPlatformModelResolver(platformOnlyModels{})
	_, _, _, user := credentialBoundaryModels(t)
	if _, err := models.LockModelExecution(user, nil); !errors.Is(err, workspaceagent.ErrCapabilityUnavailable) {
		t.Fatalf("source=%v", err)
	}
}

func TestModelExecutionIgnoresLegacyRuntimeAndFreezesProtocolEndpoint(t *testing.T) {
	catalog := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{
		GatewayID: "models", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ModelID: "coding-id", ProviderID: "compatible",
		DefaultRuntimeID: "codex", Protocol: runnerv1.ModelProtocolOpenAIResponses,
		SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages},
		BaseURL:            "https://model.invalid/v1", RawBaseURL: "https://model.invalid", ContextWindowTokens: 100000, MaxOutputTokens: 10000,
	}}
	models, _ := workspaceagent.NewPlatformModelResolver(catalog)
	user := personalModelContext(t)
	first, err := models.LockModelExecution(user, nil)
	if err != nil || first.RuntimeID != "pi" || string(first.Model.Protocol) != string(runnerv1.ModelProtocolAnthropicMessages) || first.Model.BaseURL != "https://model.invalid" {
		t.Fatalf("execution=%+v err=%v", first, err)
	}
	catalog.resolved.SupportedProtocols = []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}
	catalog.resolved.RawBaseURL = "https://changed.invalid"
	frozen, err := models.ResolvePersonal(user, first.Model)
	if err != nil || frozen.Protocol != first.Model.Protocol || frozen.BaseURL != first.Model.BaseURL {
		t.Fatalf("frozen=%+v err=%v", frozen, err)
	}
	second, err := models.LockModelExecution(user, nil)
	if err != nil || string(second.Model.Protocol) != string(runnerv1.ModelProtocolOpenAIResponses) || second.Model.BaseURL != "https://changed.invalid/v1" {
		t.Fatalf("execution=%+v err=%v", second, err)
	}
}
