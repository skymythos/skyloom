package collaboration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	collaboration "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type fakeConfigurationResolver struct {
	calls   []string
	changed bool
	fail    bool
	content json.RawMessage
}

func (r *fakeConfigurationResolver) ResolveRuntime(_ context.Context, _ identity.Principal, workspaceID, useID string, selection *artifactruntime.Selection) (artifactruntime.Payload, error) {
	if r.fail {
		return artifactruntime.Payload{}, collaboration.ErrForbidden
	}
	r.calls = append(r.calls, workspaceID+":"+useID)
	digest := strings.Repeat("a", 64)
	if r.changed {
		digest = strings.Repeat("b", 64)
	}
	content := r.content
	if len(content) == 0 {
		content = json.RawMessage(`{"authorization":"Bearer private-value"}`)
	}
	return artifactruntime.Payload{EnvironmentID: selection.EnvironmentID, Configurations: []artifactruntime.Configuration{{Binding: selection.Artifacts[0], SnapshotID: "snapshot-one", Digest: digest, Content: content}}}, nil
}
func TestRoleAgentUsesFrozenConfigurationWithoutPersistingValues(t *testing.T) {
	service, principal, assetID := newTestService(t)
	resolver := &fakeConfigurationResolver{}
	collaboration.SetConfigurationResolver(service, resolver)
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "done"}}
	collaboration.SetInvoker(service, invoker)
	recommended, err := seedHistoricalA2ARecommendation(t, service, principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "configured", IdempotencyKey: "configuration"})
	if err != nil {
		t.Fatal(err)
	}
	selection := &artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{{Kind: "agent", ID: assetID, Version: recommended.Agent.ReleaseVersion, TemplateVersion: "1"}}}
	_, session, err := service.Decide(t.Context(), principal, collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommended.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1, ArtifactConfiguration: selection})
	if err != nil {
		t.Fatal(err)
	}
	selection.Artifacts[0].TemplateVersion = "mutated"
	if session.Agent.ArtifactConfiguration.Artifacts[0].TemplateVersion != "1" {
		t.Fatal("mutable caller alias")
	}
	_, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "first", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn", Instruction: "execute"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(invoker.input.Configuration), "private-value") || len(resolver.calls) != 2 || resolver.calls[0] != resolver.calls[1] {
		t.Fatal("configuration did not reach invoker with stable identity")
	}
	state, _ := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	encoded, _ := json.Marshal(state)
	records, _ := json.Marshal(invoker.input.Memory)
	if strings.Contains(string(encoded)+string(records), "private-value") {
		t.Fatal("secret reached persisted session, event or memory")
	}
	resolver.changed = true
	if _, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "second", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn", Instruction: "execute"}); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("drift accepted: %v", err)
	}
	resolver.changed = false
	resolver.fail = true
	if _, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "third", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn", Instruction: "execute"}); !errors.Is(err, collaboration.ErrForbidden) {
		t.Fatalf("revoked access accepted: %v", err)
	}
}
func TestRuntimeConfigurationCannotRedirectSecrets(t *testing.T) {
	for _, raw := range []string{`{"url":"https://other.test","authorization":"Bearer value"}`, `{"headers":{"Host":"other.test"}}`, `{"headers":{"X-Key":"value\nInjected: true"}}`, `{"headers":{"Transfer-Encoding":"chunked"}}`} {
		if collaboration.ValidateRuntimeConfiguration(json.RawMessage(raw)) == nil {
			t.Fatalf("unsafe configuration accepted: %s", raw)
		}
	}
}

func TestResolveInterfaceURLUsesOnlyLockedTemplate(t *testing.T) {
	config, err := collaboration.ParseRuntimeConfiguration(json.RawMessage(`{"addressVariables":{"artifact.AGENT_HOST":"agent.dev.example"}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := collaboration.ResolveInterfaceURL("https://{{artifact.AGENT_HOST}}/a2a", config)
	if err != nil || got != "https://agent.dev.example/a2a" {
		t.Fatalf("resolved endpoint = %q, %v", got, err)
	}
	spaced, err := collaboration.ResolveInterfaceURL("https://{{artifact.AGENT_HOST}}/{{ artifact.AGENT_HOST }}", config)
	if err != nil || spaced != "https://agent.dev.example/agent.dev.example" {
		t.Fatalf("differently spaced repeated endpoint variable = %q, %v", spaced, err)
	}
	whole, err := collaboration.ResolveInterfaceURL("{{platform.AGENT_URL}}", collaboration.RuntimeConfiguration{AddressVariables: map[string]string{"platform.AGENT_URL": "https://agent.example/a2a"}})
	if err != nil || whole != "https://agent.example/a2a" {
		t.Fatalf("whole endpoint = %q, %v", whole, err)
	}
	fixed, err := collaboration.ResolveInterfaceURL("https://fixed.example/a2a", collaboration.RuntimeConfiguration{AddressVariables: map[string]string{"platform.AGENT_URL": "https://other.example/a2a"}})
	if err != nil || fixed != "https://fixed.example/a2a" {
		t.Fatalf("fixed endpoint was overridden: %q, %v", fixed, err)
	}
	for _, value := range []string{"http://agent.example/a2a", "https://user:secret@agent.example/a2a", "https://agent.example/a2a\nX: y"} {
		if _, err = collaboration.ResolveInterfaceURL("{{platform.AGENT_URL}}", collaboration.RuntimeConfiguration{AddressVariables: map[string]string{"platform.AGENT_URL": value}}); err == nil {
			t.Fatalf("unsafe resolved endpoint accepted: %q", value)
		}
	}
	if _, err = collaboration.ResolveInterfaceURL("https://{{artifact.AGENT_HOST}}/a2a", collaboration.RuntimeConfiguration{AddressVariables: map[string]string{"artifact.AGENT_HOST": "agent.example/{{platform.OTHER}}"}}); err == nil {
		t.Fatal("recursive endpoint token injection accepted")
	}
}

func TestRoleAgentEndpointTemplateIsResolvedOnlyForInvocation(t *testing.T) {
	service, principal, assetID := newTestServiceWithCard(t, testAgentCardWithEndpoint("https://{{artifact.AGENT_HOST}}/a2a"))
	resolver := &fakeConfigurationResolver{content: json.RawMessage(`{"addressVariables":{"artifact.AGENT_HOST":"agent.dev.example"}}`)}
	invoker := &fakeInvoker{value: collaboration.InvokeOutput{Status: collaboration.SessionReady, Text: "done"}}
	collaboration.SetConfigurationResolver(service, resolver)
	collaboration.SetInvoker(service, invoker)
	recommended, err := seedHistoricalA2ARecommendation(t, service, principal, collaboration.RecommendRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", AssetID: assetID, Reason: "configured endpoint", IdempotencyKey: "configured-endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	decision := collaboration.DecisionRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", RecommendationID: recommended.ID, Decision: collaboration.RecommendationConfirmed, ExpectedRevision: 1}
	if _, _, err = service.Decide(t.Context(), principal, decision); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("templated endpoint confirmed without configuration: %v", err)
	}
	decision.ArtifactConfiguration = &artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{{Kind: "agent", ID: assetID, Version: recommended.Agent.ReleaseVersion, TemplateVersion: "agent-card-1"}}}
	_, session, err := service.Decide(t.Context(), principal, decision)
	if err != nil {
		t.Fatal(err)
	}
	if session.Agent.InterfaceURL != "https://{{artifact.AGENT_HOST}}/a2a" {
		t.Fatalf("session leaked resolved endpoint: %q", session.Agent.InterfaceURL)
	}
	if _, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-one", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-one", Instruction: "execute"}); err != nil {
		t.Fatal(err)
	}
	if invoker.lock.InterfaceURL != "https://agent.dev.example/a2a" {
		t.Fatalf("invoker endpoint = %q", invoker.lock.InterfaceURL)
	}
	state, err := service.List(t.Context(), principal, "workspace-a", "conversation-a")
	if err != nil || len(state.Sessions) != 1 || state.Sessions[0].Agent.InterfaceURL != "https://{{artifact.AGENT_HOST}}/a2a" {
		t.Fatalf("stored session leaked resolved endpoint: %#v, %v", state.Sessions, err)
	}
	resolver.changed = true
	if _, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-two", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-two", Instruction: "execute"}); !errors.Is(err, collaboration.ErrConflict) {
		t.Fatalf("snapshot mismatch accepted: %v", err)
	}
	resolver.changed = false
	resolver.content = json.RawMessage(`{"addressVariables":{}}`)
	if _, err = service.Delegate(t.Context(), principal, collaboration.InvocationRequest{InvocationID: "invoke-three", SessionID: session.ID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", TurnID: "turn-three", Instruction: "execute"}); !errors.Is(err, collaboration.ErrInvalid) {
		t.Fatalf("missing endpoint variable accepted: %v", err)
	}
}
