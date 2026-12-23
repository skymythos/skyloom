package developmentagentcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type profileSource struct {
	profiles       []llmgateway.DeveloperAgentCLIProfile
	models         map[string]llmgateway.ResolvedModel
	errors         map[string]error
	resolvedUserID *string
}

func (source profileSource) ConfiguredDeveloperAgentCLIProfiles(context.Context) ([]llmgateway.DeveloperAgentCLIProfile, error) {
	return append([]llmgateway.DeveloperAgentCLIProfile(nil), source.profiles...), nil
}

func (source profileSource) ResolveForUser(_ context.Context, userID string, reference llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
	if source.resolvedUserID != nil {
		*source.resolvedUserID = userID
	}
	key := reference.GatewayID + "/" + reference.Model
	if err := source.errors[key]; err != nil {
		return llmgateway.ResolvedModel{}, err
	}
	return source.models[key], nil
}

func TestProvisionCompilesNonSecretPlanAndDedicatedLease(t *testing.T) {
	broker := sandbox.NewMemorySecretLeaseBroker(nil)
	resolvedUserID := ""
	compiler, err := New(Config{Profiles: profileSource{
		profiles:       []llmgateway.DeveloperAgentCLIProfile{{CLIID: "codex", Enabled: true, GatewayID: "gateway", Model: "coding", Revision: 4}},
		models:         map[string]llmgateway.ResolvedModel{"gateway/coding": {GatewayRevision: 2, CredentialRevision: 3, ModelID: "gpt-test", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.example/v1", Secret: "top-secret"}},
		resolvedUserID: &resolvedUserID,
	}, Adapters: agentcli.DefaultRegistry(), Leases: broker})
	if err != nil {
		t.Fatal(err)
	}
	provisioning, err := compiler.Provision(t.Context(), "user-a", "dev-123")
	if err != nil {
		t.Fatal(err)
	}
	if len(provisioning.Plan.Entries) != 1 || provisioning.Plan.Entries[0].Generation != "p4-g2-c3" || len(provisioning.SecretLeases) != 1 || provisioning.Statuses[0].State != StatusAvailable {
		t.Fatalf("Provision() = %#v", provisioning)
	}
	if resolvedUserID != "user-a" {
		t.Fatalf("model credential resolved for %q", resolvedUserID)
	}
	payload, err := provisioning.Plan.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) == "" || contains(string(payload), "top-secret") {
		t.Fatalf("plan leaked secret: %s", payload)
	}
	lease := provisioning.SecretLeases[0]
	material, err := broker.Exchange(t.Context(), lease, "runner:dev-123:agent-cli:codex")
	if err != nil || string(material[agentcli.APIKeyEnvFor("codex")]) != "top-secret" {
		t.Fatalf("Exchange() = %#v, %v", material, err)
	}
}

func TestProvisionKeepsUnsupportedOrMissingCLIUnavailable(t *testing.T) {
	compiler, err := New(Config{Profiles: profileSource{
		profiles: []llmgateway.DeveloperAgentCLIProfile{
			{CLIID: "claude", Enabled: true, GatewayID: "gateway", Model: "coding", Revision: 1},
			{CLIID: "future", Enabled: true, GatewayID: "gateway", Model: "future", Revision: 1},
		},
		models: map[string]llmgateway.ResolvedModel{"gateway/coding": {ModelID: "gpt-test", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.example/v1", Secret: "secret"}},
	}, Adapters: agentcli.DefaultRegistry(), Leases: sandbox.NewMemorySecretLeaseBroker(nil)})
	if err != nil {
		t.Fatal(err)
	}
	provisioning, err := compiler.Provision(t.Context(), "user-a", "dev-123")
	if err != nil {
		t.Fatal(err)
	}
	if len(provisioning.Plan.Entries) != 0 || len(provisioning.SecretLeases) != 0 || len(provisioning.Statuses) != 2 || provisioning.Statuses[0].Code != "protocol_unsupported" || provisioning.Statuses[1].Code != "adapter_unavailable" {
		t.Fatalf("Provision() = %#v", provisioning)
	}
}

func TestProvisionSelectsCompatibleProtocol(t *testing.T) {
	for _, test := range []struct {
		name      string
		cli       string
		defaultP  runnerv1.ModelProtocol
		supported []runnerv1.ModelProtocol
		want      string
		wantURL   string
	}{
		{name: "codex uses supported Responses", cli: "codex", defaultP: runnerv1.ModelProtocolAnthropicMessages, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses}, want: agentcli.ProtocolOpenAIResponses, wantURL: "https://gateway.example/v1"},
		{name: "claude uses supported Messages", cli: "claude", defaultP: runnerv1.ModelProtocolOpenAIResponses, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}, want: agentcli.ProtocolAnthropicMessages, wantURL: "https://gateway.example"},
		{name: "pi ignores legacy default", cli: "pi", defaultP: runnerv1.ModelProtocolOpenAIResponses, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolAnthropicMessages}, want: agentcli.ProtocolAnthropicMessages, wantURL: "https://gateway.example"},
		{name: "pi falls back to Responses", cli: "pi", defaultP: runnerv1.ModelProtocolAnthropicMessages, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions, runnerv1.ModelProtocolOpenAIResponses}, want: agentcli.ProtocolOpenAIResponses, wantURL: "https://gateway.example/v1"},
		{name: "pi chat only", cli: "pi", defaultP: runnerv1.ModelProtocolOpenAIResponses, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}, want: agentcli.ProtocolOpenAIChatCompletions, wantURL: "https://gateway.example/v1"},
		{name: "pi follows adapter order", cli: "pi", defaultP: runnerv1.ModelProtocol("unknown"), supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions, runnerv1.ModelProtocolAnthropicMessages}, want: agentcli.ProtocolAnthropicMessages, wantURL: "https://gateway.example"},
		{name: "qwen uses supported Messages", cli: "qwen", defaultP: runnerv1.ModelProtocolOpenAIResponses, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses}, want: agentcli.ProtocolAnthropicMessages, wantURL: "https://gateway.example"},
		{name: "qwen uses supported Responses", cli: "qwen", defaultP: runnerv1.ModelProtocolAnthropicMessages, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions, runnerv1.ModelProtocolOpenAIResponses}, want: agentcli.ProtocolOpenAIResponses, wantURL: "https://gateway.example/v1"},
		{name: "qwen chat only", cli: "qwen", defaultP: runnerv1.ModelProtocolOpenAIResponses, supported: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions}, want: agentcli.ProtocolOpenAIChatCompletions, wantURL: "https://gateway.example/v1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			compiler, err := New(Config{Profiles: profileSource{
				profiles: []llmgateway.DeveloperAgentCLIProfile{{CLIID: test.cli, Enabled: true, GatewayID: "gateway", Model: "coding"}},
				models:   map[string]llmgateway.ResolvedModel{"gateway/coding": {ModelID: "model", Protocol: test.defaultP, SupportedProtocols: test.supported, BaseURL: "https://gateway.example", RawBaseURL: "https://gateway.example", Secret: "secret", ContextWindowTokens: 131072, MaxOutputTokens: 8192}},
			}, Adapters: agentcli.DefaultRegistry(), Leases: sandbox.NewMemorySecretLeaseBroker(nil)})
			if err != nil {
				t.Fatal(err)
			}
			result, err := compiler.Provision(t.Context(), "user-a", "dev-123")
			if err != nil || len(result.Plan.Entries) != 1 || result.Plan.Entries[0].Protocol != test.want || result.Plan.Entries[0].BaseURL != test.wantURL {
				t.Fatalf("Provision() = %#v, %v", result, err)
			}
			assertMaterializedProtocol(t, result.Plan, test.want, test.wantURL)
		})
	}
}

// assertMaterializedProtocol 检查 Provision 的选择已进入原生 CLI 配置产物。
func assertMaterializedProtocol(t *testing.T, plan agentcli.Plan, protocol, baseURL string) {
	t.Helper()
	environment, err := agentcli.Materialize(t.TempDir(), plan, agentcli.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	var path, expected string
	switch plan.Entries[0].CLI {
	case "codex":
		path, expected = filepath.Join(environment["CODEX_HOME"], "config.toml"), `wire_api = "responses"`
	case "claude":
		path, expected = filepath.Join(environment["CLAUDE_CONFIG_DIR"], "settings.json"), `"ANTHROPIC_BASE_URL": "`+baseURL+`"`
	case "pi":
		path = filepath.Join(environment["PI_CODING_AGENT_DIR"], "models.json")
		api := map[string]string{agentcli.ProtocolAnthropicMessages: "anthropic-messages", agentcli.ProtocolOpenAIResponses: "openai-responses", agentcli.ProtocolOpenAIChatCompletions: "openai-completions"}[protocol]
		expected = `"api": "` + api + `"`
	case "qwen":
		path = filepath.Join(environment["QWEN_HOME"], "settings.json")
		authType := map[string]string{agentcli.ProtocolAnthropicMessages: "anthropic", agentcli.ProtocolOpenAIResponses: "openai-responses", agentcli.ProtocolOpenAIChatCompletions: "openai"}[protocol]
		expected = `"selectedType": "` + authType + `"`
	}
	content, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(content), expected) || !strings.Contains(string(content), baseURL) {
		t.Fatalf("native configuration missing protocol or URL: %s, err=%v; want %s at %s", content, err, expected, baseURL)
	}
}

func TestProvisionTreatsMissingCredentialAsOneCLIUnavailable(t *testing.T) {
	compiler, _ := New(Config{Profiles: profileSource{
		profiles: []llmgateway.DeveloperAgentCLIProfile{{CLIID: "codex", Enabled: true, GatewayID: "gateway", Model: "coding", Revision: 1}},
		errors:   map[string]error{"gateway/coding": llmgateway.ErrSecretUnavailable},
	}, Adapters: agentcli.DefaultRegistry(), Leases: sandbox.NewMemorySecretLeaseBroker(nil)})
	provisioning, err := compiler.Provision(t.Context(), "user-a", "dev-123")
	if err != nil || len(provisioning.Statuses) != 1 || provisioning.Statuses[0].Code != "credential_unavailable" {
		t.Fatalf("Provision() = %#v, %v", provisioning, err)
	}
}

func TestProvisionReturnsInfrastructureResolutionErrors(t *testing.T) {
	compiler, _ := New(Config{Profiles: profileSource{
		profiles: []llmgateway.DeveloperAgentCLIProfile{{CLIID: "codex", Enabled: true, GatewayID: "gateway", Model: "coding", Revision: 1}},
		errors:   map[string]error{"gateway/coding": errors.New("database offline")},
	}, Adapters: agentcli.DefaultRegistry(), Leases: sandbox.NewMemorySecretLeaseBroker(nil)})
	if _, err := compiler.Provision(t.Context(), "user-a", "dev-123"); err == nil {
		t.Fatal("Provision() error = nil")
	}
}

func contains(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

func TestProvisionPiFreezesModelCapabilitiesAndUsesDedicatedCredentialLease(t *testing.T) {
	for _, protocol := range []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIResponses, runnerv1.ModelProtocolOpenAIChatCompletions} {
		t.Run(string(protocol), func(t *testing.T) {
			broker := sandbox.NewMemorySecretLeaseBroker(nil)
			compiler, err := New(Config{Profiles: profileSource{profiles: []llmgateway.DeveloperAgentCLIProfile{{CLIID: "pi", Enabled: true, GatewayID: "gateway", Model: "coding", Revision: 2}}, models: map[string]llmgateway.ResolvedModel{"gateway/coding": {GatewayRevision: 3, CredentialRevision: 4, ModelID: "custom-model", Protocol: protocol, SupportedProtocols: []runnerv1.ModelProtocol{protocol}, BaseURL: "https://gateway.example/v1", Secret: "private-fixture-key", ContextWindowTokens: 131072, MaxOutputTokens: 8192}}}, Adapters: agentcli.DefaultRegistry(), Leases: broker})
			if err != nil {
				t.Fatal(err)
			}
			result, err := compiler.Provision(t.Context(), "user-a", "dev-pi")
			if err != nil || len(result.Plan.Entries) != 1 {
				t.Fatalf("provision error %v", err)
			}
			entry := result.Plan.Entries[0]
			if entry.ModelID != "custom-model" || entry.ContextWindowTokens != 131072 || entry.MaxOutputTokens != 8192 || entry.Protocol != string(protocol) {
				t.Fatalf("capabilities lost: %#v", entry)
			}
			payload, err := result.Plan.MarshalJSON()
			if err != nil || contains(string(payload), "private-fixture-key") {
				t.Fatal("plan contains credential or invalid JSON")
			}
			material, err := broker.Exchange(t.Context(), result.SecretLeases[0], "runner:dev-pi:agent-cli:pi")
			if err != nil || len(material) != 1 || string(material[agentcli.APIKeyEnvFor("pi")]) != "private-fixture-key" {
				t.Fatal("Pi dedicated lease unavailable")
			}
		})
	}
}

func TestProvisionPiWithoutModelCapabilitiesDoesNotIssueSecretLease(t *testing.T) {
	compiler, err := New(Config{Profiles: profileSource{profiles: []llmgateway.DeveloperAgentCLIProfile{{CLIID: "pi", Enabled: true, GatewayID: "gateway", Model: "coding"}}, models: map[string]llmgateway.ResolvedModel{"gateway/coding": {ModelID: "custom", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.example/v1", Secret: "private"}}}, Adapters: agentcli.DefaultRegistry(), Leases: sandbox.NewMemorySecretLeaseBroker(nil)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := compiler.Provision(t.Context(), "user-a", "dev-pi")
	if err != nil || len(result.Plan.Entries) != 0 || len(result.SecretLeases) != 0 || len(result.Statuses) != 1 || result.Statuses[0].Code != "model_capabilities_missing" {
		t.Fatalf("unknown Pi capability policy failed: %v %#v", err, result.Statuses)
	}
}

func TestProvisionUnboundAutomaticCLILeavesCompatibleCLIAvailable(t *testing.T) {
	compiler, err := New(Config{Profiles: profileSource{
		profiles: []llmgateway.DeveloperAgentCLIProfile{
			{CLIID: "claude", Enabled: true},
			{CLIID: "codex", Enabled: true, GatewayID: "gateway", Model: "coding"},
			{CLIID: "pi", Enabled: false, GatewayID: "gateway", Model: "coding", Revision: 1},
		},
		models: map[string]llmgateway.ResolvedModel{"gateway/coding": {GatewayRevision: 2, CredentialRevision: 3, ModelID: "gpt-test", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, BaseURL: "https://gateway.example/v1", Secret: "personal-secret"}},
		errors: map[string]error{"/": errors.New("unbound CLI must not resolve credentials")},
	}, Adapters: agentcli.DefaultRegistry(), Leases: sandbox.NewMemorySecretLeaseBroker(nil)})
	if err != nil {
		t.Fatal(err)
	}
	result, err := compiler.Provision(t.Context(), "user-a", "dev-auto")
	if err != nil || len(result.Plan.Entries) != 1 || len(result.SecretLeases) != 1 || len(result.Statuses) != 2 {
		t.Fatalf("Provision() = %#v, %v", result, err)
	}
	if result.Statuses[0].CLIID != "claude" || result.Statuses[0].Code != "model_unavailable" || result.Statuses[1].CLIID != "codex" || result.Statuses[1].State != StatusAvailable {
		t.Fatalf("automatic statuses = %#v", result.Statuses)
	}
	if entry := result.Plan.Entries[0]; entry.CLI != "codex" || entry.Generation != "p0-g2-c3" {
		t.Fatalf("automatic CLI entry = %#v", entry)
	}
}

func TestProvisionAutomaticProfilesRequirePersonalCredentials(t *testing.T) {
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "gateway.json"), EncryptionKey: []byte("0123456789abcdef0123456789abcdef")})
	if err != nil {
		t.Fatal(err)
	}
	admin := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Roles: []iam.Role{iam.RoleSystemAdmin}})
	gateway := llmgateway.Gateway{ID: "gateway", Name: "LLM Gateway", BaseURL: "https://gateway.example/v1", Models: map[string]llmgateway.Model{
		"coding": {ProviderID: "openai", ModelID: "coding-model", Protocol: runnerv1.ModelProtocolOpenAIResponses, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIResponses}, ContextWindowTokens: 128000, MaxOutputTokens: 8192},
	}}
	if _, err := registry.Save(admin, llmgateway.SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "gateway", APIKey: "platform-secret"}); err != nil {
		t.Fatal(err)
	}
	broker := sandbox.NewMemorySecretLeaseBroker(nil)
	compiler, err := New(Config{Profiles: registry, Adapters: agentcli.DefaultRegistry(), Leases: broker})
	if err != nil {
		t.Fatal(err)
	}
	user := iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "user-a", Roles: []iam.Role{iam.RoleWorkspaceAdmin}})
	result, err := compiler.Provision(user, "user-a", "dev-auto")
	if err != nil || len(result.Plan.Entries) != 0 || len(result.SecretLeases) != 0 || len(result.Statuses) != 3 {
		t.Fatalf("missing personal credential: %#v, %v", result, err)
	}
	for _, status := range result.Statuses {
		if status.Code != "credential_unavailable" {
			t.Fatalf("missing credential status = %#v", status)
		}
	}
	if _, err := registry.SetCurrent(user, llmgateway.SetCredentialRequest{GatewayID: "gateway", APIKey: "personal-secret"}); err != nil {
		t.Fatal(err)
	}
	result, err = compiler.Provision(user, "user-a", "dev-auto")
	if err != nil || len(result.Plan.Entries) != 3 || len(result.SecretLeases) != 3 {
		t.Fatalf("personal credential configured: %#v, %v", result, err)
	}
	for index, entry := range result.Plan.Entries {
		material, err := broker.Exchange(user, result.SecretLeases[index], "runner:dev-auto:agent-cli:"+entry.CLI)
		if err != nil || string(material[entry.APIKeyEnv]) != "personal-secret" {
			t.Fatalf("CLI %s did not lease personal key: %v", entry.CLI, err)
		}
	}
	if _, err := compiler.Provision(user, "other-user", "dev-other"); !errors.Is(err, llmgateway.ErrForbidden) {
		t.Fatalf("other user authorization error = %v", err)
	}
}
