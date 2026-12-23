package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/catalog"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/executor"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/runtimeext"
	"github.com/SkyMythos-ai/fusion-harness/components/lark-mcp/internal/skills"
	mcpgatewayv1 "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
	"github.com/larksuite/cli/extension/credential"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func setupTestServer(t *testing.T, rt roundTripFunc) (*Server, *catalog.Registry) {
	t.Helper()
	t.Setenv("LARKSUITE_CLI_CONFIG_DIR", filepath.Join(t.TempDir(), "ro-missing"))
	t.Setenv("LARKSUITE_CLI_USER_ACCESS_TOKEN", "host-env-uat-must-never-be-used")
	t.Setenv("LARKSUITE_CLI_APP_ID", "host-env-app-must-never-be-used")
	t.Setenv("LARKSUITE_CLI_DEFAULT_AS", "user")
	t.Setenv("LARKSUITE_CLI_STRICT_MODE", "user")
	t.Setenv("LARKSUITE_CLI_NO_UPDATE_NOTIFIER", "1")
	t.Setenv("LARKSUITE_CLI_NO_SKILLS_NOTIFIER", "1")

	skillCatalog := skills.BuildCatalog()
	proxy, err := runtimeext.StartLoopbackProxy(t.Context(), rt)
	if err != nil {
		t.Fatalf("StartLoopbackProxy: %v", err)
	}
	t.Cleanup(func() { _ = proxy.Close(t.Context()) })
	if err := runtimeext.InitOnce(proxy, &http.Client{Timeout: 5 * time.Second}, skillCatalog); err != nil {
		t.Fatalf("InitOnce: %v", err)
	}
	reg, err := catalog.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	exec := executor.New(reg, skillCatalog, proxy)
	srv, err := New(strings.Repeat("t", 32), reg, skillCatalog, exec)
	if err != nil {
		t.Fatalf("New server: %v", err)
	}
	return srv, reg
}

type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (h *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	for k, v := range h.headers {
		cloned.Header.Set(k, v)
	}
	return h.base.RoundTrip(cloned)
}

func connectMCPClient(t *testing.T, baseURL, gwToken string, payload ContextHeaderPayload) *mcp.ClientSession {
	t.Helper()
	encodedCtx, err := EncodeCallContextHeader(payload)
	if err != nil {
		t.Fatalf("EncodeCallContextHeader: %v", err)
	}
	httpClient := &http.Client{
		Transport: &headerTransport{
			base: http.DefaultTransport,
			headers: map[string]string{
				"Authorization":                "Bearer " + gwToken,
				mcpgatewayv1.LarkContextHeader: encodedCtx,
			},
		},
	}
	transport := &mcp.StreamableClientTransport{
		Endpoint:   baseURL + "/mcp",
		HTTPClient: httpClient,
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).Connect(t.Context(), transport, nil)
	if err != nil {
		t.Fatalf("Connect MCP: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestEndToEndConcurrentMultiTenantAndFileBridge(t *testing.T) {
	var mu sync.Mutex
	seenTokens := make(map[string]string)

	fileBridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer bridge-secret-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodGet && r.URL.Query().Get("ref") == "docs/hello.txt" {
			_, _ = w.Write([]byte("bridge-payload-content"))
			return
		}
		http.Error(w, "not found", http.StatusNotFound)
	}))
	defer fileBridge.Close()

	srv, _ := setupTestServer(t, func(req *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(req.Body)
		authHeader := req.Header.Get("Authorization")
		if authHeader == "Bearer host-env-uat-must-never-be-used" {
			t.Errorf("host env token leaked into upstream transport")
		}
		mu.Lock()
		seenTokens[req.URL.Host+req.URL.Path+":"+authHeader] = string(body)
		mu.Unlock()
		respBody := `{"code":0,"msg":"ok","data":{"message_id":"om_test_1","content":"ok"}}`
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewBufferString(respBody)),
		}, nil
	})
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()
	gwToken := strings.Repeat("t", 32)

	resNoCtx, err := http.Get(httpSrv.URL + "/mcp")
	if err != nil || resNoCtx.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without bearer token, got %v / %d", err, resNoCtx.StatusCode)
	}
	_ = resNoCtx.Body.Close()

	var credProvider runtimeext.ManagedCredentialProvider
	if _, err := credProvider.ResolveToken(context.Background(), credential.TokenSpec{Type: credential.TokenTypeUAT, AppID: "fusion-managed-app"}); err == nil {
		t.Fatal("expected BlockError without CallContext")
	} else if _, ok := errors.AsType[*credential.BlockError](err); !ok {
		t.Fatalf("expected *credential.BlockError, got %T", err)
	}

	roDir := t.TempDir()
	_ = os.Chmod(roDir, 0o500)
	t.Setenv("LARKSUITE_CLI_CONFIG_DIR", roDir)

	uploadSess := connectMCPClient(t, httpSrv.URL, gwToken, ContextHeaderPayload{
		Mode:            mcpgatewayv1.LarkModeCall,
		Provider:        "feishu",
		AppID:           "cli_app_upload",
		UserAccessToken: "uat-upload-secret-123",
		FileBridgeURL:   fileBridge.URL + mcpgatewayv1.LarkFileBridgePath,
		FileBridgeToken: "bridge-secret-token",
	})
	uploadRes, err := uploadSess.CallTool(t.Context(), &mcp.CallToolParams{
		Name: catalog.ToolAPICall,
		Arguments: map[string]any{
			"method": "POST",
			"path":   "/open-apis/im/v1/files",
			"file":   "docs/hello.txt",
			"data":   map[string]any{"file_type": "stream", "file_name": "hello.txt"},
		},
	})
	if err != nil {
		t.Fatalf("upload CallTool error: %v", err)
	}
	if uploadRes.IsError {
		t.Fatalf("upload CallTool failed: %v", uploadRes.Content)
	}
	mu.Lock()
	uploadedBody := seenTokens["open.feishu.cn/open-apis/im/v1/files:Bearer uat-upload-secret-123"]
	mu.Unlock()
	if !strings.Contains(uploadedBody, "bridge-payload-content") {
		t.Fatalf("file bridge content did not reach upstream multipart request: %q", uploadedBody)
	}

	metaSess := connectMCPClient(t, httpSrv.URL, gwToken, ContextHeaderPayload{
		Mode:          mcpgatewayv1.LarkModeCall,
		Provider:      "feishu",
		AppID:         "cli_app_meta",
		AppUserScopes: []string{"docx:document:readonly"},
		Connections: []mcpgatewayv1.BuiltinLarkConnectionSummary{
			{ID: "conn-1", Provider: "feishu", AppID: "cli_app_meta", ExternalSubject: "ou_1", ExternalTenantID: "t1", Ready: true, Active: true},
		},
	})
	connRes, err := metaSess.CallTool(t.Context(), &mcp.CallToolParams{Name: catalog.ToolConnectionsList})
	if err != nil || connRes.IsError {
		t.Fatalf("lark_connections_list failed: %v / %+v", err, connRes)
	}
	var connOut struct {
		Connections []mcpgatewayv1.BuiltinLarkConnectionSummary `json:"connections"`
	}
	if txt, ok := connRes.Content[0].(*mcp.TextContent); !ok || json.Unmarshal([]byte(txt.Text), &connOut) != nil || len(connOut.Connections) != 1 {
		t.Fatalf("unexpected lark_connections_list output: %+v", connRes.Content)
	}
	skillRes, err := metaSess.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      catalog.ToolSkillRead,
		Arguments: map[string]any{"skill_name": "lark-shared"},
	})
	if err != nil || skillRes.IsError {
		t.Fatalf("lark_skill_read failed: %v / %+v", err, skillRes)
	}
	schemaListRes, err := metaSess.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      catalog.ToolAPISchema,
		Arguments: map[string]any{},
	})
	if err != nil || schemaListRes.IsError {
		var txt string
		if len(schemaListRes.Content) > 0 {
			if tc, ok := schemaListRes.Content[0].(*mcp.TextContent); ok {
				txt = tc.Text
			}
		}
		t.Fatalf("lark_api_schema list failed: %v / %s", err, txt)
	}
	schemaRes, err := metaSess.CallTool(t.Context(), &mcp.CallToolParams{
		Name:      catalog.ToolAPISchema,
		Arguments: map[string]any{"path": "im"},
	})
	if err != nil || schemaRes.IsError {
		var txt string
		if len(schemaRes.Content) > 0 {
			if tc, ok := schemaRes.Content[0].(*mcp.TextContent); ok {
				txt = tc.Text
			}
		}
		t.Fatalf("lark_api_schema method failed: %v / %s", err, txt)
	}
	scSess := connectMCPClient(t, httpSrv.URL, gwToken, ContextHeaderPayload{
		Mode:            mcpgatewayv1.LarkModeCall,
		Provider:        "feishu",
		AppID:           "cli_app_sc",
		AppUserScopes:   []string{"im:message", "im:message.send_as_user"},
		UserAccessToken: "uat-shortcut-123",
	})
	scRes, err := scSess.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "lark_im_messages_send",
		Arguments: map[string]any{
			"chat_id": "oc_123456",
			"text":    "hello from lark-mcp shortcut",
		},
	})
	if err != nil {
		t.Fatalf("shortcut lark_im_messages_send err: %v", err)
	}
	if scRes.IsError {
		var txt string
		if len(scRes.Content) > 0 {
			if tc, ok := scRes.Content[0].(*mcp.TextContent); ok {
				txt = tc.Text
			}
		}
		t.Fatalf("shortcut lark_im_messages_send failed: %s", txt)
	}

	const workers = 50
	var wg sync.WaitGroup
	errsCh := make(chan error, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			provider, host := "feishu", "open.feishu.cn"
			uat := "uat-tenant-a-secret"
			appID := "cli_tenant_a"
			if idx%2 == 1 {
				provider, host = "lark", "open.larksuite.com"
				uat = "uat-tenant-b-secret"
				appID = "cli_tenant_b"
			}
			sess := connectMCPClient(t, httpSrv.URL, gwToken, ContextHeaderPayload{
				Mode:            mcpgatewayv1.LarkModeCall,
				Provider:        provider,
				AppID:           appID,
				AppUserScopes:   []string{"im:message", "im:message:send_as_user"},
				UserAccessToken: uat,
			})
			res, callErr := sess.CallTool(t.Context(), &mcp.CallToolParams{
				Name: catalog.ToolAPICall,
				Arguments: map[string]any{
					"method": "POST",
					"path":   "/open-apis/im/v1/messages",
					"params": map[string]any{"receive_id_type": "open_id"},
					"data":   map[string]any{"receive_id": "ou_1", "msg_type": "text", "content": `{"text":"hi"}`},
				},
			})
			if callErr != nil {
				errsCh <- callErr
				return
			}
			if res.IsError {
				errsCh <- os.ErrInvalid
				return
			}
			mu.Lock()
			_, matched := seenTokens[host+"/open-apis/im/v1/messages:Bearer "+uat]
			mu.Unlock()
			if !matched {
				errsCh <- os.ErrPermission
			}
		}(i)
	}
	wg.Wait()
	close(errsCh)
	for err := range errsCh {
		t.Fatalf("concurrent worker error: %v", err)
	}
}
