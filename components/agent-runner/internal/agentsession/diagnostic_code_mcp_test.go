package agentsession

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiagnosticCodeHandlerChecksTokenRouteAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	handler := diagnosticCodeHandler(ctx, "test-token", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, test := range []struct {
		name, path, token string
		status            int
	}{
		{"missing token", "/mcp", "", http.StatusUnauthorized},
		{"missing scheme", "/mcp", "test-token", http.StatusUnauthorized},
		{"incorrect token", "/mcp", "Bearer wrong-token", http.StatusUnauthorized},
		{"incorrect route", "/other", "Bearer test-token", http.StatusNotFound},
		{"authorized", "/mcp", "Bearer test-token", http.StatusNoContent},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			request.Header.Set("Authorization", test.token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("status=%d want=%d", response.Code, test.status)
			}
		})
	}
	cancel()
	request := httptest.NewRequest(http.MethodGet, "/mcp", nil)
	request.Header.Set("Authorization", "Bearer test-token")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusGone {
		t.Fatalf("canceled bridge status=%d", response.Code)
	}
}

func TestDiagnosticCodeMCPCleanupCancelsAndWaitsForExecution(t *testing.T) {
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	executor := &diagnosticCodeExecutor{ctx: t.Context(), gate: make(chan struct{}, 1), execute: func(ctx context.Context, _ codemode.Request, _ *diagnosticFixedMethod) (string, codemode.Result, error) {
		close(entered)
		<-ctx.Done()
		close(canceled)
		<-release
		return "execution", codemode.Result{Status: "canceled"}, nil
	}}
	server, cleanup, err := startDiagnosticCodeMCP(t.Context(), executor)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	session := connectDiagnosticCodeMCP(t, server.URL, server.Headers[0].Value)
	callDone := make(chan struct{})
	go func() {
		defer close(callDone)
		_, _ = session.CallTool(t.Context(), &mcp.CallToolParams{Name: diagnosticExecuteTool,
			Arguments: diagnosticCodeInput{Code: "code", Input: map[string]any{}}})
	}()
	<-entered
	closed := make(chan struct{})
	go func() { cleanup(); close(closed) }()
	<-canceled
	select {
	case <-closed:
		t.Fatal("cleanup did not wait for running execution")
	default:
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("cleanup did not finish")
	}
	<-callDone
	if receipt := executor.call(t.Context(), diagnosticCodeInput{Input: map[string]any{}}); receipt.ErrorCode != "canceled" {
		t.Fatalf("tool callable after cleanup: %+v", receipt)
	}
}
