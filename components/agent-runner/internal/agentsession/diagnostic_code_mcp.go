package agentsession

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func startDiagnosticCodeMCP(ctx context.Context, executor *diagnosticCodeExecutor) (native.MCPServer, func(), error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return native.MCPServer{}, nil, err
	}
	token := base64.RawURLEncoding.EncodeToString(secret)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return native.MCPServer{}, nil, err
	}
	bridgeCtx, cancel := context.WithCancel(ctx)
	executor.ctx = bridgeCtx
	server := mcp.NewServer(&mcp.Implementation{Name: "fusion-diagnostic-code-mode", Version: "1"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: diagnosticExecuteTool, Title: "执行只读诊断程序",
		Description: "按 methodId 执行本次可用的固定诊断方法，或提交 code 执行有界 TypeScript ESM；methodId 与 code 互斥，每次诊断最多执行三次。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(callCtx context.Context, _ *mcp.CallToolRequest, input diagnosticCodeInput) (*mcp.CallToolResult, diagnosticCodeReceipt, error) {
			return nil, executor.call(callCtx, input), nil
		})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{MaxRequestBodyBytes: 96 << 10, PropagateRequestCancellation: true})
	httpServer := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: diagnosticCodeHandler(bridgeCtx, token, handler)}
	stopped := make(chan struct{})
	go safego.Run("agentsession.diagnostic_code_mcp", func() { defer close(stopped); _ = httpServer.Serve(listener) })
	var once sync.Once
	closeBridge := func() {
		once.Do(func() {
			cancel()
			_ = httpServer.Close()
			<-stopped
			// 等待已接受的执行结束后才能释放授权目录句柄；排队调用取消后不执行。
			executor.gate <- struct{}{}
			<-executor.gate
		})
	}
	declaration := native.MCPServer{Name: "skymythos-platform", Type: "http", URL: "http://" + listener.Addr().String() + "/mcp",
		Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer " + token}}, ReadOnlyTools: []string{diagnosticExecuteTool}}
	return declaration, closeBridge, nil
}

func diagnosticCodeHandler(ctx context.Context, token string, handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !bearer || len(provided) != len(token) || subtle.ConstantTimeCompare([]byte(provided), []byte(token)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		if ctx.Err() != nil {
			http.Error(w, "diagnostic tool unavailable", http.StatusGone)
			return
		}
		handler.ServeHTTP(w, r)
	})
}
