package agentsession

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	harness "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness/acp"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	acp "github.com/coder/acp-go-sdk"
)

func thoughtFixture() string {
	source := strings.Replace(fixture, "collaboration='default'", "collaboration='default'; thought='medium'", 1)
	source = strings.Replace(source, "  return [", "  return [\n    {'id':'native_thought','name':'Reasoning effort','category':'thought_level','type':'select','currentValue':thought,'options':[{'value':'off','name':'Off'},{'value':'medium','name':'Medium','description':'Native medium'},{'value':'xhigh','name':'Extra high'}]},", 1)
	source = strings.Replace(source, "if p.get('configId')=='collaboration_mode':", "if p.get('configId')=='native_thought': thought=p.get('value')\n    elif p.get('configId')=='collaboration_mode':", 1)
	return source
}
func thinkingManager(t *testing.T, source string) *Manager {
	t.Helper()
	root := t.TempDir()
	script := filepath.Join(root, "fixture.py")
	if err := os.WriteFile(script, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := newTestManager(Config{Root: root, OwnerID: "user-1", Generation: 7, Commands: map[string][]string{"codex": {"python3", script}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	return manager
}
func thinkingRun(t *testing.T, m *Manager, turn, value, config string) string {
	t.Helper()
	input := native.RunRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", TurnID: turn, RuntimeID: "codex", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}, Prompt: "one", ActionMode: "confirm_each", Thinking: &native.ThinkingSelection{ConfigID: config, Value: value}}
	body, _ := json.Marshal(input)
	request := httptest.NewRequest(http.MethodPost, native.RunPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	m.Handler().ServeHTTP(response, request)
	return response.Body.String()
}
func TestThinkingUsesNativeIDsAndRetainsDefault(t *testing.T) {
	m := thinkingManager(t, thoughtFixture())
	result := thinkingRun(t, m, "first", "xhigh", "native_thought")
	if !strings.Contains(result, "completed") || strings.Contains(result, "thinking_unsupported") {
		t.Fatal(result)
	}
	m.mu.Lock()
	rt := m.live[key("ws-1", "conv-1")]
	m.mu.Unlock()
	configuration := workModeConfiguration(rt)
	if configuration.Thinking == nil || configuration.Thinking.DefaultValue != "medium" || configuration.Thinking.CurrentValue != "xhigh" {
		t.Fatalf("lost native default: %#v", configuration.Thinking)
	}
	result = thinkingRun(t, m, "off", "off", "native_thought")
	if strings.Contains(result, "thinking_unsupported") {
		t.Fatal(result)
	}
	result = thinkingRun(t, m, "reset", "medium", "native_thought")
	if strings.Contains(result, "thinking_unsupported") {
		t.Fatal(result)
	}
	raw, _ := os.ReadFile(filepath.Join(m.cfg.Root, "sessions", "ws-1", "conv-1", "modes"))
	if !strings.Contains(string(raw), "xhigh\n") || !strings.Contains(string(raw), "off\n") || !strings.Contains(string(raw), "medium\n") {
		t.Fatal(string(raw))
	}
}
func TestThinkingCannotSelectPermissionsOrInventLevels(t *testing.T) {
	m := thinkingManager(t, thoughtFixture())
	for index, selection := range []struct{ id, value string }{{"mode", "agent-full-access"}, {"native_thought", "ultra"}, {"other", "off"}} {
		result := thinkingRun(t, m, string(rune('a'+index)), selection.value, selection.id)
		if !strings.Contains(result, "thinking_unsupported") {
			t.Fatalf("invalid native option accepted: %s", result)
		}
	}
}
func TestConfigurationProbeDoesNotPromptOrMutateConversation(t *testing.T) {
	m := thinkingManager(t, thoughtFixture())
	input := native.ConfigurationRequest{WorkspaceID: "ws-1", ConversationID: "conv-1", RequestID: "probe", RuntimeID: "codex", RuntimeGeneration: 7, Model: native.Model{Protocol: "openai-responses", BaseURL: "http://gateway", APIKey: "secret", ModelID: "m"}}
	body, _ := json.Marshal(input)
	request := httptest.NewRequest(http.MethodPost, native.ConfigurationPath, bytes.NewReader(body))
	request.Header.Set("X-Forwarded-User", "user-1")
	request.Header.Set("X-Fusion-Runtime-Generation", "7")
	response := httptest.NewRecorder()
	m.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatal(response.Code, response.Body.String())
	}
	var configuration native.SessionConfiguration
	if json.Unmarshal(response.Body.Bytes(), &configuration) != nil || configuration.Thinking == nil || configuration.Thinking.DefaultValue != "medium" {
		t.Fatal(response.Body.String())
	}
	if strings.Contains(response.Body.String(), "secret") {
		t.Fatal("credential leaked")
	}
	m.mu.Lock()
	count := len(m.live) + len(m.state.Turns)
	m.mu.Unlock()
	if count != 0 {
		t.Fatal("probe altered conversation")
	}
	if _, err := os.Stat(filepath.Join(m.cfg.Root, "sessions", "ws-1", "conv-1", "turn.txt")); err == nil {
		t.Fatal("probe called Prompt")
	}
}
func TestThinkingMetadataRejectsMalformedOptions(t *testing.T) {
	t.Parallel()
	var options []acp.SessionConfigOption
	if err := json.Unmarshal([]byte(`[{"id":"effort","name":"Thinking","category":"thought_level","type":"select","currentValue":"medium","options":[{"value":"medium","name":"Medium"}]}]`), &options); err != nil {
		t.Fatal(err)
	}
	configuration := harness.ThinkingConfiguration(options, map[string]string{"effort": "medium"})
	if configuration == nil || len(configuration.Options) != 1 {
		t.Fatal(configuration)
	}
	options[0].Select.Id = ""
	if harness.ThinkingConfiguration(options, nil) != nil {
		t.Fatal("empty config accepted")
	}
}
