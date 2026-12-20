package acpdriver

import (
	"context"
	"errors"
	"testing"

	dag "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestComposerProbeFailsClosedWithoutMutatingNativeHistory(t *testing.T) {
	for _, scenario := range []string{"new-session", "model-update", "ignored-model", "capacity"} {
		t.Run(scenario, func(t *testing.T) {
			d, s, a := composerConnection(t)
			model := s.initial
			model.ModelID = "second"
			a.mu.Lock()
			switch scenario {
			case "new-session":
				a.newErr = errors.New("unavailable")
			case "model-update":
				a.setErr = errors.New("unavailable")
			case "ignored-model":
				a.ignoreModel = true
			case "capacity":
				s.composerCache.values = map[string]*native.SessionConfiguration{}
				for i := range 32 {
					s.composerCache.values[string(rune('a'+i))] = &native.SessionConfiguration{}
				}
			}
			a.mu.Unlock()
			if _, err := d.ReadConfiguration(t.Context(), "task", "code", "main", model); err == nil {
				t.Fatal("invalid probe accepted")
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if len(a.prompts) != 0 || a.values["main"] != [2]string{"first", "low"} {
				t.Fatal("probe changed primary session")
			}
		})
	}
}

func TestManagedComposerFailureNeverPromptsOrWidensNativeTools(t *testing.T) {
	for _, scenario := range []string{"approval-revoked", "thinking-unavailable", "MCP-capability", "MCP-address", "MCP-load"} {
		t.Run(scenario, func(t *testing.T) {
			d, s, a := composerConnection(t)
			model := s.initial
			runtime := native.ComposerRuntime{}
			switch scenario {
			case "approval-revoked":
				d.config.ValidateExecution = func(_ context.Context) error { return errors.New("execution revoked") }
			case "thinking-unavailable":
				model.Composer = &native.ComposerSelection{Thinking: &native.ThinkingSelection{ConfigID: "effort", Value: "invented"}}
			case "MCP-capability":
				s.capabilities.LoadSession = false
				runtime.MCPServers = []native.MCPServer{{Name: "mcp", URL: "https://mcp.example"}}
			case "MCP-address":
				runtime.MCPServers = []native.MCPServer{{Name: "mcp", URL: "file:///private"}}
			case "MCP-load":
				runtime.MCPServers = []native.MCPServer{{Name: "mcp", URL: "https://mcp.example"}}
				a.mu.Lock()
				a.loadErr = errors.New("load unavailable")
				a.mu.Unlock()
			}
			_, err := d.prepareComposerPrompt(t.Context(), s, dag.StageRequest{TaskID: "task", Stage: dag.Stage{ID: "code"}, Model: model, ComposerRuntime: runtime}, "original")
			if err == nil {
				t.Fatal("failed selection executed")
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if len(a.prompts) != 0 {
				t.Fatal("rejected selection reached native Prompt")
			}
		})
	}
}
