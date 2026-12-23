package taskruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	sandboxprovider "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/workdir"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

// Exercises the Go Runner boundary and native Pi CLI; protocol fixtures cannot
// detect disagreement in managed provider configuration.
func TestRunnerExecutesRealPiBridgeAgainstFrozenProvider(t *testing.T) {
	piRoot, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "..", "libraries", "agentruntime", "npm", "pi-acp"))
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(piRoot, "dist", "src", "cli.js")
	if _, err := os.Stat(cli); err != nil {
		t.Skip("Pi ACP distribution is not built")
	}
	provider := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/responses" || request.Header.Get("Authorization") != "Bearer integration-secret" {
			http.Error(writer, "unexpected frozen route", http.StatusBadRequest)
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"response.output_item.added\",\"item\":{\"type\":\"message\",\"id\":\"r1\",\"role\":\"assistant\",\"status\":\"in_progress\",\"content\":[]}}\n\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"response.content_part.added\",\"part\":{\"type\":\"output_text\",\"text\":\"\"}}\n\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"runner-pi-ok\"}\n\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"response.output_item.done\",\"item\":{\"type\":\"message\",\"id\":\"r1\",\"role\":\"assistant\",\"status\":\"completed\",\"content\":[{\"type\":\"output_text\",\"text\":\"runner-pi-ok\"}]}}\n\n")
		_, _ = fmt.Fprint(writer, "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":5,\"output_tokens\":2,\"total_tokens\":7,\"input_tokens_details\":{\"cached_tokens\":0}}}}\n\n")
	}))
	defer provider.Close()

	for _, source := range []string{"platform", "local_cli"} {
		t.Run(source, func(t *testing.T) {
			root := t.TempDir()
			command := filepath.Join(root, "fusion-pi-acp")
			script := "#!/bin/sh\nexec node " + cli + "\n"
			if err := os.WriteFile(command, []byte(script), 0o700); err != nil {
				t.Fatal(err)
			}
			resolved := model.Resolved{
				GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 1, Model: "coding", ProviderID: "openai", ModelID: "fixture-model",
				Protocol: string(runnerv1.ModelProtocolOpenAIResponses), BaseURL: provider.URL, Secret: "integration-secret", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 8192, MaxOutputTokens: 321},
			}

			var localSettings string
			var originalSettings []byte
			if source == "local_cli" {
				home := t.TempDir()
				agentDir := filepath.Join(home, ".pi", "agent")
				if err := os.MkdirAll(agentDir, 0700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("HOME", home)
				t.Setenv("PI_CODING_AGENT_DIR", agentDir)
				files := map[string]any{
					"models.json":   map[string]any{"providers": map[string]any{"local-fixture": map[string]any{"baseUrl": provider.URL, "api": "openai-responses", "apiKey": "integration-secret", "authHeader": true, "models": []any{map[string]any{"id": "fixture-model", "contextWindow": 8192, "maxTokens": 321, "input": []string{"text"}}}}}},
					"settings.json": map[string]any{"defaultProvider": "local-fixture", "defaultModel": "fixture-model", "extensions": []string{}},
				}
				for name, contents := range files {
					raw, err := json.Marshal(contents)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(agentDir, name), raw, 0600); err != nil {
						t.Fatal(err)
					}
				}
				localSettings = filepath.Join(agentDir, "settings.json")
				originalSettings, err = os.ReadFile(localSettings)
				if err != nil {
					t.Fatal(err)
				}
				// 空模型使用本机默认值，不通过平台网关或 set_model 改写用户选择。
				resolved = model.Resolved{Source: executionmanifest.ModelSourceLocalCLI, LocalCLI: &executionmanifest.LocalCLISelection{MachineID: "fixture-machine", ProfileID: "pi", ProfileRevision: "frozen", RuntimeID: "pi"}}
			}
			runtime, err := StartACP(t.Context(), sandboxprovider.Sandbox{RuntimeDir: root}, resolved, ACPConfig{AgentBridge: "fusion-agent-bridge", NativeCommands: map[string]string{"codex": "codex", "claude": "claude", "pi": filepath.Join(piRoot, "..", "node_modules", ".bin", "pi")}, Commands: map[string][]string{"codex": agentruntime.CommandOverride("codex", "codex-acp"), "claude": agentruntime.CommandOverride("claude", "claude-acp"), "pi": agentruntime.CommandOverride("pi", command)}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			request := dagrun.StageRequest{
				TaskID: "pi-integration", Attempt: 1, WorkDir: root, RuntimeDir: root, AttemptDir: root, OutputDir: filepath.Join(root, "outputs"),
				Stage: dagrun.Stage{ID: "execute", Title: "Execute", Prompt: "Reply with runner-pi-ok", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "pi", AdapterVersion: "0.1.0", ProtocolVersion: 1}},
				Model: dagrun.ModelSelection{Source: resolved.Source, LocalCLI: resolved.LocalCLI, GatewayID: resolved.GatewayID, GatewayRevision: resolved.GatewayRevision, CredentialRevision: resolved.CredentialRevision, Profile: resolved.Model, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, Protocol: resolved.Protocol, RuntimeCapabilities: resolved.RuntimeCapabilities.Clone()},
			}
			if err := runtime.Driver().Execute(ctx, request); err != nil {
				t.Fatal(err)
			}
			if localSettings != "" {
				current, err := os.ReadFile(localSettings)
				if err != nil || string(current) != string(originalSettings) {
					t.Fatalf("local Pi settings changed: %v", err)
				}
			}
		})
	}
}
