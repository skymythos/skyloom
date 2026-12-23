package workspaceagent_test

import (
	"context"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type fakePlatformAgentModels struct {
	resolved             llmgateway.ResolvedModel
	byReference          map[llmgateway.ModelRef]llmgateway.ResolvedModel
	available            []llmgateway.AvailableGateway
	availableErr         error
	defaultErr           error
	calls                int
	modelResolveRequests []llmgateway.ModelRef
	credentialRequests   []credentialResolveRequest
}

type credentialResolveRequest struct {
	gatewayID string
	revision  uint64
}

func (f *fakePlatformAgentModels) ResolvePlatformCredential(_ context.Context, gatewayID string, revision uint64) (string, error) {
	f.credentialRequests = append(f.credentialRequests, credentialResolveRequest{gatewayID: gatewayID, revision: revision})
	return f.resolved.Secret, nil
}

func (f *fakePlatformAgentModels) ResolvePlatformAgentModel(context.Context) (llmgateway.ResolvedModel, error) {
	f.calls++
	return f.resolved, f.defaultErr
}

func TestAgentSessionListsSelectableModelsWhenPlatformDefaultIsUnavailable(t *testing.T) {
	gateway := &fakePlatformAgentModels{
		resolved:   llmgateway.ResolvedModel{GatewayRevision: 3, CredentialRevision: 2, ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.invalid/v1", Secret: "secret"},
		defaultErr: errors.New("default missing"),
		available:  []llmgateway.AvailableGateway{{ID: "gateway-a", Name: "Primary", Models: map[string]llmgateway.Model{"reasoning": {ProviderID: "openai", ModelID: "gpt", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}}}},
	}
	resolver, _ := workspaceagent.NewPlatformModelResolver(gateway)
	session, err := resolver.ListAvailableModels(personalModelContext(t), workspaceagent.ConversationTypeAgentSession, "codex")
	if err != nil || len(session.Models) != 1 || session.DefaultModelRef != nil {
		t.Fatalf("session models = %#v, err = %v", session, err)
	}
	if _, err = resolver.ListAvailableModels(t.Context(), workspaceagent.ConversationTypeAssistantChat, ""); err == nil {
		t.Fatal("assistant model list succeeded without its fixed model")
	}
}

func (f *fakePlatformAgentModels) ResolvePlatformModel(_ context.Context, reference llmgateway.ModelRef, _ uint64) (llmgateway.ResolvedModel, error) {
	f.modelResolveRequests = append(f.modelResolveRequests, reference)
	if f.byReference != nil {
		resolved, ok := f.byReference[reference]
		if !ok {
			return llmgateway.ResolvedModel{}, llmgateway.ErrNotFound
		}
		return resolved, nil
	}
	resolved := f.resolved
	resolved.GatewayID, resolved.Model, resolved.ModelID = reference.GatewayID, reference.Model, reference.Model+"-id"
	return resolved, nil
}

func TestPlatformModelResolverListsAndFreezesEachAgentProtocol(t *testing.T) {
	models := map[llmgateway.ModelRef]llmgateway.ResolvedModel{
		{GatewayID: "gateway-a", Model: "messages"}: {
			GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "messages", ModelID: "claude", ProviderID: "anthropic", BaseURL: "https://gateway.invalid/messages",
			Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages},
		},
		{GatewayID: "gateway-a", Model: "responses"}: {
			GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "responses", ModelID: "gpt", ProviderID: "openai", BaseURL: "https://gateway.invalid/responses",
			Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
		},
		{GatewayID: "gateway-a", Model: "chat"}: {
			GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "chat", ModelID: "legacy", ProviderID: "openai", BaseURL: "https://gateway.invalid/chat",
			Protocol: runnerv1.ModelProtocolOpenAIChatCompletions, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions},
		},
	}
	gateway := &fakePlatformAgentModels{
		resolved: models[llmgateway.ModelRef{GatewayID: "gateway-a", Model: "responses"}], byReference: models,
		available: []llmgateway.AvailableGateway{{ID: "gateway-a", Models: map[string]llmgateway.Model{
			"messages":  {Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
			"responses": {Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}},
			"chat":      {Protocol: runnerv1.ModelProtocolOpenAIChatCompletions, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}},
		}}},
	}
	resolver, _ := workspaceagent.NewPlatformModelResolver(gateway)
	available, err := resolver.ListAvailableModels(personalModelContext(t), workspaceagent.ConversationTypeAgentSession, "codex")
	if err != nil || len(available.Models) != 2 {
		t.Fatalf("available agent models = %#v, err = %v", available, err)
	}
	want := map[string]modelconfig.ModelProtocol{"messages": modelconfig.ModelProtocolOpenAIResponses, "responses": modelconfig.ModelProtocolOpenAIResponses}
	for logicalModel, protocol := range want {
		lock, lockErr := resolver.LockModel(personalModelContext(t), workspaceagent.ModelRef{GatewayID: "gateway-a", Model: logicalModel}, "codex")
		if lockErr != nil || lock.Protocol != protocol {
			t.Fatalf("lock %q = %#v, err = %v; want protocol %q", logicalModel, lock, lockErr, protocol)
		}
	}
}

func TestPlatformModelResolverLocksCLIIndependentSelectedModel(t *testing.T) {
	gateway := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "reasoning", ModelID: "gpt", ProviderID: "openai", BaseURL: "https://gateway.invalid/v1", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}}
	resolver, _ := workspaceagent.NewPlatformModelResolver(gateway)
	lock, err := resolver.LockModel(personalModelContext(t), workspaceagent.ModelRef{GatewayID: "gateway-a", Model: "reasoning"}, "")
	if err != nil || lock.LogicalModel != "reasoning" || lock.Protocol != modelconfig.ModelProtocolOpenAIResponses {
		t.Fatalf("general model lock = %#v, %v", lock, err)
	}
}

func TestPlatformModelResolverRejectsAgentModelWithoutCompatibleProtocol(t *testing.T) {
	gateway := &fakePlatformAgentModels{byReference: map[llmgateway.ModelRef]llmgateway.ResolvedModel{
		{GatewayID: "gateway-a", Model: "incompatible"}: {
			GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "incompatible", ModelID: "unknown", ProviderID: "provider", BaseURL: "https://gateway.invalid/unknown",
			Protocol: "unsupported", SupportedProtocols: []runnerv1.ModelProtocol{"unsupported"},
		},
	}}
	resolver, _ := workspaceagent.NewPlatformModelResolver(gateway)
	if _, err := resolver.LockModel(personalModelContext(t), workspaceagent.ModelRef{GatewayID: "gateway-a", Model: "incompatible"}, "codex"); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("LockModel() error = %v, want %v", err, workspaceagent.ErrInvalid)
	}
}

func (f *fakePlatformAgentModels) ListAvailable(context.Context) ([]llmgateway.AvailableGateway, error) {
	return f.available, f.availableErr
}

func TestPlatformModelResolverIsIndependentOfWorkspace(t *testing.T) {
	gateway := &fakePlatformAgentModels{resolved: llmgateway.ResolvedModel{
		GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2,
		Model: "reasoning", ModelID: "gpt-test", ProviderID: "openai",
		Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses},
		BaseURL: "https://gateway.invalid/v1", Secret: "platform-secret", MaxOutputTokens: 8192,
	}}
	resolver, err := workspaceagent.NewPlatformModelResolver(gateway)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := resolver.Lock(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first, err := resolver.Resolve(t.Context(), lock)
	if err != nil {
		t.Fatal(err)
	}
	second, err := resolver.Resolve(t.Context(), lock)
	if err != nil {
		t.Fatal(err)
	}
	if gateway.calls != 1 || !first.Equal(second) || first.Model != "gpt-test" || first.APIKey != "platform-secret" || lock.GatewayRevision != 3 || lock.CredentialRevision != 2 || lock.MaxOutputTokens != 8192 || first.MaxOutputTokens != 8192 {
		t.Fatalf("lock=%#v resolved models = first=%#v second=%#v calls=%d", lock, first, second, gateway.calls)
	}
	// A persisted lock owns the capability for its Turn. Updating the current
	// catalog must not silently widen a previously accepted Turn's output cap.
	gateway.resolved.MaxOutputTokens = 32768
	frozen, err := resolver.Resolve(t.Context(), lock)
	if err != nil || frozen.MaxOutputTokens != 8192 {
		t.Fatalf("frozen old lock = %#v, err=%v", frozen, err)
	}
}

func TestPlatformModelResolverScopesAvailableModelsByConversationType(t *testing.T) {
	gateway := &fakePlatformAgentModels{
		resolved:  llmgateway.ResolvedModel{GatewayID: "gateway-a", GatewayRevision: 3, CredentialRevision: 2, Model: "fixed", ModelID: "fixed-id", ProviderID: "openai", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.invalid/v1", Secret: "secret"},
		available: []llmgateway.AvailableGateway{{ID: "gateway-a", Name: "Primary", Models: map[string]llmgateway.Model{"fixed": {ProviderID: "openai", ModelID: "fixed-id", IconBrand: "claude", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}, "reasoning": {ProviderID: "openai", ModelID: "gpt", IconBrand: "qwen", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}}}}},
	}
	resolver, _ := workspaceagent.NewPlatformModelResolver(gateway)
	assistant, err := resolver.ListAvailableModels(t.Context(), workspaceagent.ConversationTypeAssistantChat, "")
	if err != nil || len(assistant.Models) != 1 || assistant.Models[0].ModelRef.Model != "fixed" || assistant.Models[0].ModelID != "fixed-id" || assistant.Models[0].IconBrand != "claude" {
		t.Fatalf("assistant models = %#v, err = %v", assistant, err)
	}
	managedRole, err := resolver.ListManagedRoleModels(personalModelContext(t))
	if err != nil || len(managedRole.Models) != 2 || managedRole.DefaultModelRef == nil || managedRole.DefaultModelRef.Model != "fixed" {
		t.Fatalf("managed role models = %#v, err = %v", managedRole, err)
	}
	for _, model := range managedRole.Models {
		if model.ModelID != gateway.available[0].Models[model.ModelRef.Model].ModelID || model.IconBrand != gateway.available[0].Models[model.ModelRef.Model].IconBrand {
			t.Fatalf("managed role catalog must retain the native model ID: %#v", model)
		}
	}
	session, err := resolver.ListAvailableModels(personalModelContext(t), workspaceagent.ConversationTypeAgentSession, "codex")
	if err != nil || len(session.Models) != 2 || session.DefaultModelRef == nil || session.DefaultModelRef.Model != "fixed" {
		t.Fatalf("session models = %#v, err = %v", session, err)
	}
	for _, model := range session.Models {
		if model.DisplayName != model.ModelRef.Model || model.ModelRef.GatewayID != "gateway-a" || model.IconBrand != gateway.available[0].Models[model.ModelRef.Model].IconBrand {
			t.Fatalf("model label must omit gateway while retaining selection identity: %#v", model)
		}
	}
	lock, err := resolver.LockModel(personalModelContext(t), workspaceagent.ModelRef{GatewayID: "gateway-a", Model: "reasoning"}, "codex")
	if err != nil || lock.LogicalModel != "reasoning" || lock.ModelID != "reasoning-id" {
		t.Fatalf("selected lock = %#v, err = %v", lock, err)
	}
	gateway.availableErr = errors.New("catalog unavailable")
	assistant, err = resolver.ListAvailableModels(t.Context(), workspaceagent.ConversationTypeAssistantChat, "")
	if err != nil || len(assistant.Models) != 1 || assistant.Models[0].IconBrand != "" || assistant.Models[0].ModelID != "fixed-id" {
		t.Fatalf("fixed model after catalog failure = %#v, %v", assistant, err)
	}
}

func personalModelContext(t *testing.T) context.Context {
	t.Helper()
	return identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a"})
}

func (f *fakePlatformAgentModels) DefaultModelReference(context.Context) (llmgateway.ModelRef, error) {
	return llmgateway.ModelRef{GatewayID: f.resolved.GatewayID, Model: f.resolved.Model}, f.defaultErr
}

func (f *fakePlatformAgentModels) ResolveForUser(_ context.Context, _ string, reference llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
	f.modelResolveRequests = append(f.modelResolveRequests, reference)
	if f.byReference != nil {
		value, ok := f.byReference[reference]
		if !ok {
			return llmgateway.ResolvedModel{}, llmgateway.ErrNotFound
		}
		return value, nil
	}
	value := f.resolved
	value.GatewayID, value.Model = reference.GatewayID, reference.Model
	if f.resolved.Model != reference.Model || value.ModelID == "" {
		value.ModelID = reference.Model + "-id"
	}
	return value, nil
}

func (f *fakePlatformAgentModels) ResolveUserCredential(_ context.Context, _ string, gatewayID string, revision uint64) (string, error) {
	f.credentialRequests = append(f.credentialRequests, credentialResolveRequest{gatewayID: gatewayID, revision: revision})
	return f.resolved.Secret, nil
}
