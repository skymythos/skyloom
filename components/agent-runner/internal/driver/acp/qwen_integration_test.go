package acpdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	nativecore "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

func qwenTestRuntime(t *testing.T) (string, model.Resolved) {
	t.Helper()
	command := os.Getenv("FUSION_TEST_QWEN_COMMAND")
	if command == "" {
		t.Skip("set FUSION_TEST_QWEN_COMMAND to the pinned qwen executable")
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "qwen3-coder-plus" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Errorf("Qwen did not retain the frozen route: model=%v auth=%q path=%s", body["model"], r.Header.Get("Authorization"), r.URL.Path)
		}
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "data: {\"id\":\"chat-qwen\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OK\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"chat-qwen\",\"object\":\"chat.completion.chunk\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}}\n\ndata: [DONE]\n\n")
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(gateway.Close)
	return command, model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "qwen", ModelID: "qwen3-coder-plus", Protocol: "openai-chat-completions", BaseURL: gateway.URL + "/v1", Secret: "test-secret", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 131072, MaxOutputTokens: 8192}}
}

func TestNativeQwenWorkflowAndContinuation(t *testing.T) {
	command, resolved := qwenTestRuntime(t)
	root := t.TempDir()
	work, attempt := filepath.Join(root, "work"), filepath.Join(root, "attempt")
	for _, path := range []string{work, filepath.Join(attempt, "outputs")} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	gatewayRoot, err := os.MkdirTemp("/tmp", "fusion-qwen-gateway-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(gatewayRoot) })
	gateway, err := sessiongateway.New(gatewayRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gateway.Close() }()
	var mu sync.Mutex
	var sessions []string
	var completed int
	var text strings.Builder
	driver, err := New(Config{Adapters: nativecore.Adapters(map[string][]string{"codex": agentruntime.CommandOverride("codex", "codex-acp"), "claude": agentruntime.CommandOverride("claude", "claude-agent-acp"), "pi": agentruntime.CommandOverride("pi", ""), "deepseek": agentruntime.CommandOverride("deepseek", "dsh"), "qwen": agentruntime.CommandOverride("qwen", command)}), Model: resolved, Environment: []string{"HOME=" + filepath.Join(root, "home"), "PATH=" + os.Getenv("PATH")}, SessionGateway: gateway, Emit: func(event dagrun.Event) {
		mu.Lock()
		defer mu.Unlock()
		switch event.Type {
		case "session.started":
			sessions = append(sessions, event.SessionID)
		case "session.assistant_message":
			text.WriteString(event.Message)
		case "session.completed":
			completed++
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	descriptor, _ := agentruntime.Lookup("qwen")
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 1, RuntimeGeneration: 1, Stage: dagrun.Stage{ID: "code", Prompt: "Reply OK.", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "qwen", AdapterVersion: descriptor.AdapterVersion, ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: resolved.GatewayID, GatewayRevision: 1, CredentialRevision: 2, Profile: resolved.Model, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, Protocol: resolved.Protocol, RuntimeCapabilities: resolved.RuntimeCapabilities.Clone()}, WorkDir: work, RuntimeDir: root, AttemptDir: attempt, OutputDir: filepath.Join(attempt, "outputs")}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	if err := driver.Execute(ctx, request); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	session := sessions[0]
	mu.Unlock()
	if err := driver.Continue(ctx, request, session, "Continue. Reply OK."); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sessions) != 2 || sessions[1] != session || completed != 2 || !strings.Contains(text.String(), "OK") {
		t.Fatalf("sessions=%v, completed=%d, text=%q", sessions, completed, text.String())
	}
}
