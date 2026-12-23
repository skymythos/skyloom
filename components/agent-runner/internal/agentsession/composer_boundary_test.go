package agentsession

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestComposerConfigurationKeepsPermissionsAndThinkingIndependent(t *testing.T) {
	m := thinkingManager(t, thoughtFixture())
	if output := thinkingRun(t, m, "primary", "medium", "native_thought"); !bytes.Contains([]byte(output), []byte("completed")) {
		t.Fatal(output)
	}
	m.mu.Lock()
	rt := m.live[key("ws-1", "conv-1")]
	m.mu.Unlock()
	selection := &native.ThinkingSelection{ConfigID: "native_thought", Value: "xhigh"}
	if err := rt.session.SelectActionMode(t.Context(), "confirm_each"); err != nil {
		t.Fatal(err)
	}
	if err := rt.session.SelectWorkMode(t.Context(), "plan"); err != nil {
		t.Fatal(err)
	}
	if err := rt.session.SelectThinking(t.Context(), selection); err != nil {
		t.Fatal(err)
	}
	if public := rt.session.Configuration(); public.Thinking.CurrentValue != "xhigh" {
		t.Fatal(public)
	}
	for _, selection := range []*native.ThinkingSelection{{ConfigID: "mode", Value: "agent-full-access"}, {ConfigID: "native_thought", Value: "invented"}} {
		if err := rt.session.SelectThinking(t.Context(), selection); err == nil {
			t.Fatal("arbitrary thinking accepted")
		}
	}
	var err error
	if _, err = harness.NativeMCPServers([]native.MCPServer{{Name: "selected", URL: "https://mcp.example"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = harness.NativeMCPServers([]native.MCPServer{{Name: "selected", URL: "file:///private"}}); err == nil {
		t.Fatal("non-HTTP MCP accepted")
	}
}

func TestConfigurationHTTPRejectsWrongGenerationAndUnavailableCapacity(t *testing.T) {
	m := thinkingManager(t, thoughtFixture())
	input := native.ConfigurationRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", RequestID: "probe", RuntimeID: "codex", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}}
	request := func(value native.ConfigurationRequest) int {
		body, _ := json.Marshal(value)
		r := httptest.NewRequest(http.MethodPost, native.ConfigurationPath, bytes.NewReader(body))
		r.Header.Set("X-Forwarded-User", "user-1")
		r.Header.Set("X-Fusion-Runtime-Generation", "7")
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, r)
		return w.Code
	}
	bad := input
	bad.RuntimeGeneration = 6
	if status := request(bad); status != http.StatusBadRequest {
		t.Fatal(status)
	}
	bad = input
	bad.RuntimeID = "missing"
	if status := request(bad); status != http.StatusConflict {
		t.Fatal(status)
	}
	m.mu.Lock()
	m.sidecarStarting = m.cfg.MaxSidecarSessions
	m.mu.Unlock()
	if status := request(input); status != http.StatusConflict {
		t.Fatal(status)
	}
	m.mu.Lock()
	m.sidecarStarting = 0
	m.mu.Unlock()
	if _, err := m.ReadConfiguration(t.Context(), bad); err == nil {
		t.Fatal("missing runtime accepted")
	}
	bad = input
	bad.RuntimeGeneration = 6
	if _, err := m.ReadConfiguration(t.Context(), bad); err == nil {
		t.Fatal("stale generation accepted")
	}
}
