package chatbridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func TestHealthDoesNotResolveModel(t *testing.T) {
	handler, err := New(Config{Path: Path, ModelAlias: ModelAlias, HealthPath: "/health", Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
		t.Fatal("health resolved a model")
		return llmgateway.ResolvedModel{}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "wrong", "bridge-token"} {
		request := httptest.NewRequest(http.MethodGet, "/health", nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		want := http.StatusUnauthorized
		if token == "bridge-token" {
			want = http.StatusOK
		}
		if response.Code != want {
			t.Fatalf("health=%d", response.Code)
		}
		if want == http.StatusOK && response.Body.String() != `{"status":"ok"}` {
			t.Fatal(response.Body.String())
		}
	}
}

// 平台模型和密钥通过真实加密文件仓库修改；下一请求必须同时看到当前选择和当前凭据。
// 即使调用上下文有个人密钥、工作区也有密钥，平台密钥缺失仍拒绝请求。
func TestFileRegistryChangesAndCredentialIsolation(t *testing.T) {
	var received []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		received = append(received, payload.Model+" "+r.Header.Get("Authorization"))
		if r.URL.Path != "/api/v1/chat/completions" {
			t.Error(r.URL.Path)
		}
		_, _ = w.Write([]byte(validCompletion))
	}))
	defer upstream.Close()
	registry, admin := fileRegistry(t, upstream.URL+"/api")
	handler, err := New(Config{Path: Path, ModelAlias: ModelAlias, HealthPath: "/health", Token: "bridge-token", Models: registry})
	if err != nil {
		t.Fatal(err)
	}
	call := func(want int) {
		t.Helper()
		response := callBridge(handler, `{"model":"fusion-memory","messages":[{}]}`)
		if response.Code != want {
			t.Fatalf("response=%d %s", response.Code, response.Body.String())
		}
	}
	call(http.StatusServiceUnavailable)
	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "platform", APIKey: "platform-one"}); err != nil {
		t.Fatal(err)
	}
	call(http.StatusServiceUnavailable)
	if _, err = registry.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: "platform", Model: "first"}); err != nil {
		t.Fatal(err)
	}
	call(http.StatusOK)
	if _, err = registry.SelectPlatformAgentModel(admin, llmgateway.SelectPlatformAgentModelRequest{GatewayID: "platform", Model: "second", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(admin, llmgateway.SetPlatformCredentialRequest{GatewayID: "platform", APIKey: "platform-two", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	call(http.StatusOK)
	if strings.Join(received, ",") != "provider-one Bearer platform-one,provider-two Bearer platform-two" {
		t.Fatalf("received=%v", received)
	}
	if _, err = registry.DeletePlatform(admin, llmgateway.DeletePlatformCredentialRequest{GatewayID: "platform", ExpectedRevision: 2}); err != nil {
		t.Fatal(err)
	}
	call(http.StatusServiceUnavailable)

}

func fileRegistry(t *testing.T, base string) (*llmgateway.Registry, context.Context) {
	t.Helper()
	registry, err := llmgateway.New(llmgateway.Config{Path: filepath.Join(t.TempDir(), "models.json"), EncryptionKey: []byte("01234567890123456789012345678901")})
	if err != nil {
		t.Fatal(err)
	}
	admin := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "admin", PlatformRole: identity.PlatformRoleAdmin})
	model := func(id string) llmgateway.Model {
		return llmgateway.Model{ProviderID: "openai", ModelID: id, Protocol: runnerv1.ModelProtocolAnthropicMessages, SupportedProtocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolAnthropicMessages, runnerv1.ModelProtocolOpenAIChatCompletions}}
	}
	if _, err = registry.Save(admin, llmgateway.SaveRequest{Gateway: llmgateway.Gateway{ID: "platform", Name: "Platform", BaseURL: base, Models: map[string]llmgateway.Model{"first": model("provider-one"), "second": model("provider-two")}}}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetCurrent(admin, llmgateway.SetCredentialRequest{GatewayID: "platform", APIKey: "personal-secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetWorkspace(admin, llmgateway.SetWorkspaceCredentialRequest{WorkspaceID: "workspace-a", GatewayID: "platform", APIKey: "workspace-secret"}); err != nil {
		t.Fatal(err)
	}
	return registry, admin
}

func TestRejectsNonPlatformMissingModelAndMissingSecret(t *testing.T) {
	for _, test := range []struct {
		source     llmgateway.CredentialSource
		model, key string
	}{
		{llmgateway.CredentialSourceUser, "model", "secret"}, {llmgateway.CredentialSourceWorkspace, "model", "secret"}, {"", "model", "secret"}, {llmgateway.CredentialSourcePlatform, "", "secret"}, {llmgateway.CredentialSourcePlatform, "model", ""},
	} {
		t.Run(string(test.source)+test.model+test.key, func(t *testing.T) {
			handler, err := New(Config{Path: Path, ModelAlias: ModelAlias, Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) {
				model := chatModel("https://private.invalid")
				model.CredentialSource = test.source
				model.ModelID = test.model
				model.Secret = test.key
				return model, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			response := callBridge(handler, `{"model":"fusion-memory","messages":[{}]}`)
			if response.Code != http.StatusServiceUnavailable {
				t.Fatalf("status=%d", response.Code)
			}
		})
	}
}

func TestCancellationReachesResolverAndUpstream(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	handler, err := New(Config{Path: Path, ModelAlias: ModelAlias, Token: "bridge-token", Models: resolverFunc(func(ctx context.Context) (llmgateway.ResolvedModel, error) {
		if !errors.Is(ctx.Err(), context.Canceled) {
			t.Error("resolver lost cancellation")
		}
		return llmgateway.ResolvedModel{}, ctx.Err()
	})})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(`{"model":"fusion-memory","messages":[{}]}`)).WithContext(canceled)
	request.Header.Set("Authorization", "Bearer bridge-token")
	handler.ServeHTTP(httptest.NewRecorder(), request)
	entered, exited := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		<-r.Context().Done()
		close(exited)
	}))
	defer upstream.Close()
	handler, err = New(Config{Path: Path, ModelAlias: ModelAlias, Token: "bridge-token", Models: resolverFunc(func(context.Context) (llmgateway.ResolvedModel, error) { return chatModel(upstream.URL), nil })})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	request = httptest.NewRequest(http.MethodPost, Path, strings.NewReader(`{"model":"fusion-memory","messages":[{}]}`)).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer bridge-token")
	done := make(chan struct{})
	go func() { defer close(done); handler.ServeHTTP(httptest.NewRecorder(), request) }()
	<-entered
	stop()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("bridge ignored cancellation")
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("upstream ignored cancellation")
	}
}
