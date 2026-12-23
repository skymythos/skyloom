package taskruntime

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	sandboxprovider "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func TestBindWorkNodeModelPreservesCredentialAndRejectsRouteChanges(t *testing.T) {
	injected := model.Resolved{GatewayID: "gateway", GatewayRevision: 2, CredentialRevision: 3, Model: "coding", ProviderID: "provider", ModelID: "model", Protocol: "anthropic-messages", BaseURL: "https://gateway.example", Secret: "runtime-only", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 8192}}
	frozen := executionmanifest.Model{Provider: "provider", Name: "model", Profile: "coding", Protocol: "openai-responses", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 8192}, Gateway: executionmanifest.ModelGateway{ID: "gateway", Revision: 2, CredentialRevision: 3, Address: "https://gateway.example/v1"}}
	resolved, err := bindWorkNodeModel(injected, frozen)
	if err != nil || resolved.Protocol != "openai-responses" || resolved.BaseURL != frozen.Gateway.Address || resolved.Secret != injected.Secret || injected.Protocol != "anthropic-messages" {
		t.Fatalf("stage binding changed injected identity or failed: %v", err)
	}
	for _, change := range []func(*executionmanifest.Model){
		func(m *executionmanifest.Model) { m.Gateway.CredentialRevision++ },
		func(m *executionmanifest.Model) { m.Gateway.Revision++ },
		func(m *executionmanifest.Model) { m.Name = "other" },
		func(m *executionmanifest.Model) { m.ContextWindowTokens++ },
		func(m *executionmanifest.Model) { m.Source = executionmanifest.ModelSourceLocalCLI },
		func(m *executionmanifest.Model) { m.Gateway.Address = "https://other.example/v1" },
		func(m *executionmanifest.Model) { m.Gateway.Address = "http://gateway.example/v1" },
		func(m *executionmanifest.Model) { m.Gateway.Address = "https://user@gateway.example/v1" },
		func(m *executionmanifest.Model) { m.Gateway.Address = "https://gateway.example/v1?key=value" },
		func(m *executionmanifest.Model) { m.Gateway.Address = "://invalid" },
	} {
		changed := frozen
		change(&changed)
		if _, err := bindWorkNodeModel(injected, changed); err == nil {
			t.Fatal("changed frozen route accepted")
		}
	}
	injected.BaseURL = "://invalid"
	if _, err := bindWorkNodeModel(injected, frozen); err == nil {
		t.Fatal("invalid injected route accepted")
	}
}

func TestStartACPUsesManifestModelsAndSeparateHomes(t *testing.T) {
	dir := t.TempDir()
	injected := model.Resolved{GatewayID: "gateway", GatewayRevision: 2, CredentialRevision: 3, Model: "coding", ProviderID: "provider", ModelID: "model", Protocol: "anthropic-messages", BaseURL: "https://gateway.example", Secret: "runtime-only", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 8192}}
	manifest := stageModelsFixture(dir, injected)
	raw, _, err := executionmanifest.Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent-execution-manifest.yaml"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	runtime, err := StartACP(t.Context(), sandboxprovider.Sandbox{TaskDir: dir, RuntimeDir: dir}, injected, ACPConfig{AgentBridge: "fusion-agent-bridge", NativeCommands: map[string]string{"codex": "codex", "claude": "claude"}, Commands: map[string][]string{"codex": agentruntime.CommandOverride("codex", "codex-acp"), "claude": agentruntime.CommandOverride("claude", "claude-acp")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	for _, path := range []string{"worknodes/messages/agent-home/.claude/settings.json", "worknodes/responses/agent-home/.codex/config.toml"} {
		if _, err := os.Stat(filepath.Join(dir, path)); err != nil {
			t.Fatalf("missing protocol-specific node configuration: %v", err)
		}
	}
	manifest.Spec.Flow.WorkNodes[1].Agent.Model.Gateway.CredentialRevision++
	raw, _, err = executionmanifest.Encode(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "agent-execution-manifest.yaml"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := workNodeModels(dir, injected); err == nil {
		t.Fatal("manifest from a different credential revision accepted")
	}
}

func stageModelsFixture(dir string, injected model.Resolved) executionmanifest.Manifest {
	stage := func(id, runtime, protocol, address string) executionmanifest.Stage {
		return executionmanifest.Stage{ID: id, DisplayName: id, Workspace: dir + "/worknodes/" + id, WorkspaceLayout: executionmanifest.StageWorkspaceLayoutV1,
			Agent:  executionmanifest.Agent{Model: executionmanifest.Model{Provider: injected.ProviderID, Name: injected.ModelID, Profile: injected.Model, Protocol: protocol, RuntimeCapabilities: injected.RuntimeCapabilities.Clone(), Gateway: executionmanifest.ModelGateway{ID: injected.GatewayID, Revision: injected.GatewayRevision, CredentialRevision: injected.CredentialRevision, Address: address, APIKeyFromSystemEnv: GatewayAPIKeyEnv}}, Runtime: executionmanifest.AgentRuntime{Name: runtime, Version: "1.0.0", Profile: executionmanifest.VersionReference{Name: "coding", Version: "1.0.0"}, Adapter: executionmanifest.VersionReference{Name: runtime + "-acp", Version: "1.0.0"}, Resolution: executionmanifest.RuntimeResolution{ResolvedBy: "control-plane", Mapping: "explicit-compatible-runtime", MappingRevision: "1", ModelKey: "provider/model"}}},
			Prompt: "Verify the assigned artifact", Outputs: []executionmanifest.StageOutput{{Name: "result", Type: "document", Path: id + ".md", Required: true}}, AttemptBudget: executionmanifest.AttemptBudget{Timeout: "PT5M"}}
	}
	return executionmanifest.Manifest{APIVersion: executionmanifest.APIVersion, Kind: executionmanifest.Kind,
		Metadata: executionmanifest.Metadata{ID: "manifest", Revision: 1, TaskID: "task-test", WorkspaceID: "workspace", ProjectID: "project", CreatedByUserID: "user", GeneratedAt: "2026-11-02T00:00:00+08:00"},
		Spec: executionmanifest.Spec{Platform: executionmanifest.Platform{Observability: executionmanifest.Observability{Mode: "full"}},
			Task: executionmanifest.Task{Title: "mixed protocols", Workspace: dir, Sandbox: executionmanifest.Sandbox{Services: executionmanifest.SandboxServices{CodeServer: executionmanifest.DeveloperService{ListenAddress: "127.0.0.1", Port: 13337, Workspace: dir}, Terminal: executionmanifest.TerminalService{ListenAddress: "127.0.0.1", Port: 17681, Transport: "websocket", WorkingDirectory: dir}}}, Repository: executionmanifest.Repository{RepositoryID: "repo", Provider: "github", CloneURL: "https://github.com/example/repo.git", BaseBranch: "main", DeliveryBranch: "fusion/task-test", CloneBasePath: dir + "/repository", Authentication: executionmanifest.Authentication{Type: "bearer", TokenFromSystemEnv: "FUSION_GIT_TOKEN"}}, Requirement: executionmanifest.Requirement{Title: "mixed protocols"}},
			Flow: executionmanifest.Flow{Source: executionmanifest.FlowSource{Kind: "FlowRelease", Name: "mixed", Version: "1.0.0"}, Policy: executionmanifest.FlowPolicy{Recovery: executionmanifest.RecoveryPolicy{MaxAttemptsPerStage: 1}}, WorkNodes: []executionmanifest.Stage{stage("messages", "claude", "anthropic-messages", injected.BaseURL), stage("responses", "codex", "openai-responses", injected.BaseURL+"/v1")}}}}
}

func TestWorkNodeModelsKeepsLegacyAndRejectsUnreadableManifest(t *testing.T) {
	for _, dir := range []string{"", t.TempDir()} {
		models, err := workNodeModels(dir, model.Resolved{})
		if err != nil || models != nil {
			t.Fatalf("legacy model changed: %v", err)
		}
	}
	dir := t.TempDir()
	name := filepath.Join(dir, "agent-execution-manifest.yaml")
	if err := os.WriteFile(name, []byte("invalid manifest"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := workNodeModels(dir, model.Resolved{}); err == nil {
		t.Fatal("invalid manifest accepted")
	}
	if models, err := workNodeModels(dir, model.Resolved{Source: executionmanifest.ModelSourceLocalCLI}); err != nil || models != nil {
		t.Fatal("local CLI read platform model configuration")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := workNodeModels(dir, model.Resolved{}); err == nil {
		t.Fatal("unreadable manifest accepted")
	}
}
