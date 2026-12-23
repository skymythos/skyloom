package application

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/google/uuid"
)

const memoryAuthPassword = "memory-authenticated-e2e-password"

type memoryAuthFixture struct {
	stack     *smokeStack
	server    *httptest.Server
	client    *http.Client
	principal iam.Principal
	workspace string
}

func newMemoryAuthFixture(t *testing.T) *memoryAuthFixture {
	t.Helper()
	setSmokeEnvironment(t)
	f := &memoryAuthFixture{server: httptest.NewUnstartedServer(nil)}
	baseURL := "http://" + f.server.Listener.Addr().String()
	t.Setenv("FUSION_MEMORY_ENABLED", "true")
	t.Setenv("FUSION_PUBLIC_BASE_URL", baseURL)
	t.Setenv("FUSION_SETUP_TOKEN", "memory-authenticated-setup")
	f.stack = selfOpenAPIStack(t)
	f.stack.rt.foundation.opts.WebDir = os.Getenv("FUSION_MEMORY_E2E_WEB_DIR")
	layer, err := assembleHTTP(f.stack.life, f.stack.mux, f.stack.rt, f.stack.c)
	if err != nil {
		t.Fatal(err)
	}
	f.server.Config.Handler = layer.servers.console.Handler
	f.server.Start()
	t.Cleanup(func() { f.server.CloseClientConnections(); f.server.Close() })
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	f.client = &http.Client{Jar: jar, Timeout: 90 * time.Second}
	f.bootstrap(t)
	f.configureModel(t)
	return f
}

func (f *memoryAuthFixture) call(t *testing.T, client *http.Client, method, path string, body any, status int, target any) {
	t.Helper()
	var encoded []byte
	var err error
	if body != nil {
		encoded, err = json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
	}
	request, err := http.NewRequestWithContext(t.Context(), method, f.server.URL+path, bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", f.server.URL)
	request.Header.Set("Idempotency-Key", uuid.NewString())
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(method, path, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != status {
		t.Fatalf("%s %s: HTTP %d, want %d", method, path, response.StatusCode, status)
	}
	if target != nil && json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(target) != nil {
		t.Fatal("invalid authenticated response", path)
	}
}

func (f *memoryAuthFixture) bootstrap(t *testing.T) {
	t.Helper()
	f.call(t, f.client, "POST", "/auth/setup", map[string]any{"token": "memory-authenticated-setup", "email": "memory-e2e@fusion-local.test", "displayName": "原生记忆验收", "password": memoryAuthPassword, "organizationName": "Memory E2E", "organizationSlug": "memory-e2e"}, 200, nil)
	f.call(t, f.client, "POST", "/auth/login", map[string]string{"email": "memory-e2e@fusion-local.test", "password": memoryAuthPassword}, 204, nil)
	var me struct {
		Data struct {
			UserID string `json:"userId"`
		} `json:"data"`
	}
	f.call(t, f.client, "GET", "/api/v1/auth/me", nil, 200, &me)
	var err error
	f.principal, err = f.stack.rt.foundation.identity.service.ResolveActivePrincipal(t.Context(), me.Data.UserID)
	if err != nil || len(f.principal.WorkspaceIDs) == 0 {
		t.Fatal("real session has no active principal/workspace", err)
	}
	f.workspace = f.principal.WorkspaceIDs[0]
	f.call(t, f.client, "POST", "/api/v1/account/onboarding-save", map[string]any{"action": "complete-setup", "expectedRevision": 0}, 200, nil)
}

func (f *memoryAuthFixture) configureModel(t *testing.T) {
	t.Helper()
	keyPath := strings.TrimSpace(os.Getenv("FUSION_MEMORY_E2E_API_KEY_FILE"))
	if keyPath == "" {
		return
	}
	key, err := os.ReadFile(keyPath)
	if err != nil || len(bytes.TrimSpace(key)) == 0 {
		t.Fatal("real provider credential file is invalid")
	}
	defer clear(key)
	registry := f.stack.rt.foundation.stores.gatewayRegistry
	ctx := iam.WithPrincipal(t.Context(), f.principal)
	model := os.Getenv("FUSION_MEMORY_E2E_MODEL")
	gateway := llmgateway.Gateway{
		ID:        "memory-real-provider",
		Kind:      llmgateway.GatewayKindLLM,
		Name:      "Memory isolated real provider",
		BaseURL:   os.Getenv("FUSION_MEMORY_E2E_BASE_URL"),
		Protocols: []runnerv1.ModelProtocol{runnerv1.ModelProtocolOpenAIChatCompletions},
		Models:    map[string]llmgateway.Model{"memory": {ProviderID: "memory-e2e", ModelID: model, Protocol: runnerv1.ModelProtocolOpenAIChatCompletions}},
	}
	if _, err = registry.Save(ctx, llmgateway.SaveRequest{Gateway: gateway}); err != nil {
		t.Fatal(err)
	}
	if _, err = registry.SetPlatform(ctx, llmgateway.SetPlatformCredentialRequest{GatewayID: gateway.ID, APIKey: strings.TrimSpace(string(key))}); err != nil {
		t.Fatal("configure isolated platform credential", err)
	}
	if _, err = registry.SelectPlatformAgentModel(ctx, llmgateway.SelectPlatformAgentModelRequest{GatewayID: gateway.ID, Model: "memory"}); err != nil {
		t.Fatal(err)
	}
}

func (f *memoryAuthFixture) secondUser(t *testing.T) *http.Client {
	t.Helper()
	password := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	_, err := f.stack.rt.foundation.identity.service.CreatePlatformAccount(t.Context(), f.principal, "memory-other@fusion-local.test", "Other Memory User", iam.PlatformRoleMember, password)
	if err != nil {
		t.Fatal(err)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 30 * time.Second}
	f.call(t, client, "POST", "/auth/login", map[string]string{"email": "memory-other@fusion-local.test", "password": password}, 204, nil)
	return client
}
