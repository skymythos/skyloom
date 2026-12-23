package acpdriver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	nativecore "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/harness"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	dagrun "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/model"
	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/sessiongateway"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

func deepSeekTestRuntime(t *testing.T) (string, model.Resolved) {
	t.Helper()
	command := os.Getenv("FUSION_TEST_DSH_COMMAND")
	if command == "" {
		t.Skip("set FUSION_TEST_DSH_COMMAND to the pinned dsh executable with Fusion ACP metadata patch")
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["model"] != "deepseek-v4.1-flash" || r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Error("DSH did not retain the frozen route")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "data: {\"id\":\"chat-test\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"OK\"},\"finish_reason\":null}]}\n\ndata: {\"id\":\"chat-test\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":10,\"completion_tokens\":2,\"total_tokens\":12}}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(gateway.Close)
	return command, model.Resolved{GatewayID: "gateway", GatewayRevision: 1, CredentialRevision: 2, Model: "profile", ProviderID: "deepseek", ModelID: "deepseek-v4.1-flash", Protocol: "openai-chat-completions", BaseURL: gateway.URL + "/v1", Secret: "test-secret", RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: 128000, MaxOutputTokens: 4096}}
}

func TestNativeDeepSeekWorkflowAndContinuation(t *testing.T) {
	command, resolved := deepSeekTestRuntime(t)
	root := t.TempDir()
	work, attempt := filepath.Join(root, "work"), filepath.Join(root, "attempt")
	for _, path := range []string{work, filepath.Join(attempt, "outputs")} {
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	gatewayRoot, err := os.MkdirTemp("/tmp", "fusion-dsh-gateway-")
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
	usage := 0
	driver, err := New(Config{Adapters: nativecore.Adapters(map[string][]string{"codex": agentruntime.CommandOverride("codex", "codex-acp"), "claude": agentruntime.CommandOverride("claude", "claude-agent-acp"), "pi": agentruntime.CommandOverride("pi", ""), "deepseek": agentruntime.CommandOverride("deepseek", command)}), Model: resolved, Environment: []string{"HOME=" + filepath.Join(root, "home"), "PATH=" + os.Getenv("PATH")}, SessionGateway: gateway, Emit: func(event dagrun.Event) {
		mu.Lock()
		defer mu.Unlock()
		if event.Type == "session.started" {
			sessions = append(sessions, event.SessionID)
		}
		if event.Type == "session.usage" && event.InputTokens == 10 && event.OutputTokens == 2 {
			usage++
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	descriptor, _ := agentruntime.Lookup("deepseek")
	request := dagrun.StageRequest{TaskID: "task-1", Attempt: 1, RuntimeGeneration: 1, Stage: dagrun.Stage{ID: "code", Prompt: "Reply OK.", AgentRuntime: dagrun.AgentRuntimeSelection{RuntimeID: "deepseek", AdapterVersion: descriptor.AdapterVersion, ProtocolVersion: 1}}, Model: dagrun.ModelSelection{GatewayID: resolved.GatewayID, GatewayRevision: 1, CredentialRevision: 2, Profile: resolved.Model, ProviderID: resolved.ProviderID, ModelID: resolved.ModelID, Protocol: resolved.Protocol, RuntimeCapabilities: resolved.RuntimeCapabilities.Clone()}, WorkDir: work, RuntimeDir: root, AttemptDir: attempt, OutputDir: filepath.Join(attempt, "outputs")}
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
	if len(sessions) != 2 || sessions[1] != session || usage != 2 {
		t.Fatalf("sessions=%v, usage events=%d", sessions, usage)
	}
}
