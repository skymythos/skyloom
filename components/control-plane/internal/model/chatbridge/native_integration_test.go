package chatbridge_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/chatbridge"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
	memstore "github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"
)

// TestNativeMemoryUsesCurrentPlatformModel 将原生记忆引擎与进程内 PlatformChatClient 接到真实模型 Registry。
// 验证默认模型 A/key A → 巩固调用模型 A；轮换为模型 B/key B → 下一次巩固立即切换至模型 B 与新凭据。
func TestNativeMemoryUsesCurrentPlatformModel(t *testing.T) {
	t.Parallel()
	fixture := &nativeModelFixture{}
	upstream := httptest.NewServer(fixture)
	t.Cleanup(upstream.Close)

	registry, err := llmgateway.New(llmgateway.Config{
		Path:          filepath.Join(t.TempDir(), "models.json"),
		EncryptionKey: bytes.Repeat([]byte{7}, 32),
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := chatbridge.NewPlatformChatClient(registry, upstream.Client(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if client.Available(t.Context()) {
		t.Fatal("expected PlatformChatClient unavailable before default platform model is configured")
	}
	if _, err = client.Complete(t.Context(), chatbridge.CompletionRequest{Messages: []chatbridge.ChatMessage{{Role: "user", Content: "test"}}}); err == nil {
		t.Fatal("expected error calling Complete before platform model is configured")
	}

	ms := memstore.New()
	memEngine, err := engine.NewEngine(engine.EngineConfig{Store: ms, Completer: client})
	if err != nil {
		t.Fatal(err)
	}

	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "native-admin", PlatformRole: identity.PlatformRoleAdmin})
	catalog := llmgateway.Gateway{
		ID:        "native-gateway",
		Kind:      llmgateway.GatewayKindLLM,
		Name:      "Native fixture",
		BaseURL:   upstream.URL + "/v1",
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions},
		Models: map[string]llmgateway.Model{
			"first":  {ProviderID: "native", ModelID: "gpt-5.4-mini", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions},
			"second": {ProviderID: "native", ModelID: "native-model-b", Protocol: runnerv1.ModelProtocolOpenAIChatCompletions},
		},
	}
	if _, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: catalog}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: catalog.ID, APIKey: "native-platform-a"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: catalog.ID, Model: "first"}); err != nil {
		t.Fatal(err)
	}
	if !client.Available(t.Context()) {
		t.Fatal("expected PlatformChatClient available after platform model selection")
	}

	scope := store.Scope{Owner: "u-native", Agent: "root", Workspace: "ws-native", Project: "proj-native", Kind: "project"}
	if _, err = memEngine.FastWriteEpisode(t.Context(), engine.FastWriteRequest{
		Scope:     scope,
		Title:     "ci-rule",
		Content:   "Run tests before merging code.",
		TrustTier: store.TrustOwnerExplicit,
	}); err != nil {
		t.Fatal(err)
	}
	res1, err := memEngine.CompactScope(t.Context(), engine.CompactRequest{Scope: scope, Force: true})
	if err != nil || res1.Skipped || len(res1.WrittenDocuments) == 0 {
		t.Fatalf("first compaction = (%+v, %v)", res1, err)
	}
	fixture.assertCalls(t, 0, "gpt-5.4-mini", "Bearer native-platform-a")

	checkpoint := fixture.count()
	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: catalog.ID, APIKey: "native-platform-b", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: catalog.ID, Model: "second", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}

	if _, err = memEngine.FastWriteEpisode(t.Context(), engine.FastWriteRequest{
		Scope:     scope,
		Title:     "release-rule",
		Content:   "Verify rollback before merging code.",
		TrustTier: store.TrustOwnerExplicit,
	}); err != nil {
		t.Fatal(err)
	}
	res2, err := memEngine.CompactScope(t.Context(), engine.CompactRequest{Scope: scope, Force: true})
	if err != nil || res2.Skipped || len(res2.WrittenDocuments) == 0 {
		t.Fatalf("second compaction = (%+v, %v)", res2, err)
	}
	fixture.assertCalls(t, checkpoint, "native-model-b", "Bearer native-platform-b")
}

type nativeModelCall struct{ model, authorization string }

type nativeModelFixture struct {
	mu    sync.Mutex
	calls []nativeModelCall
}

func (f *nativeModelFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Model         string `json:"model"`
		MaxTokens     *int   `json:"max_tokens"`
		MaxCompletion *int   `json:"max_completion_tokens"`
	}
	if json.NewDecoder(r.Body).Decode(&input) != nil || r.URL.Path != "/v1/chat/completions" {
		http.Error(w, "invalid fixture request", http.StatusBadRequest)
		return
	}
	if input.Model == "gpt-5.4-mini" && (input.MaxTokens != nil || input.MaxCompletion == nil) {
		http.Error(w, "native model parameter mismatch", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	callIndex := len(f.calls)
	f.calls = append(f.calls, nativeModelCall{input.Model, r.Header.Get("Authorization")})
	f.mu.Unlock()

	evidence := "Run tests before merging code."
	title := "CI Rule"
	vpath := "conventions/ci-rule.md"
	if callIndex > 0 {
		evidence = "Verify rollback before merging code."
		title = "Release Rule"
		vpath = "conventions/release-rule.md"
	}
	payload := map[string]any{
		"consensusAppend": "",
		"operations": []any{
			map[string]any{
				"action":        "create",
				"virtualPath":   vpath,
				"title":         title,
				"summary":       evidence,
				"type":          "decision",
				"bodyMarkdown":  evidence,
				"evidenceQuote": evidence,
			},
		},
	}
	content, _ := json.Marshal(payload)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id":      "native-fixture",
		"object":  "chat.completion",
		"created": 1,
		"model":   input.Model,
		"choices": []any{map[string]any{
			"index":         0,
			"message":       map[string]any{"role": "assistant", "content": string(content)},
			"finish_reason": "stop",
		}},
		"usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2},
	})
}

func (f *nativeModelFixture) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *nativeModelFixture) assertCalls(t *testing.T, start int, model, authorization string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if start >= len(f.calls) {
		t.Fatal("native engine never called PlatformChatClient")
	}
	for _, call := range f.calls[start:] {
		if call.model != model || call.authorization != authorization {
			t.Fatalf("got call (%q, %q), want (%q, %q)", call.model, call.authorization, model, authorization)
		}
	}
}
