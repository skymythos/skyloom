package agentsession

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func diagnosticQueryFixture(t *testing.T, callback func(context.Context, string, map[string]any) (map[string]any, error)) *sandboxdiagnostic.QueryBridge {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "query-fixture", Version: "1"}, nil)
	for _, name := range []string{"assistant_page_resource__v1", "assistant_task_logs__v1"} {
		mcp.AddTool(server, &mcp.Tool{Name: name}, func(ctx context.Context, _ *mcp.CallToolRequest, input map[string]any) (*mcp.CallToolResult, map[string]any, error) {
			value, err := callback(ctx, name, input)
			return nil, value, err
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{PropagateRequestCancellation: true})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer bridge-private-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		handler.ServeHTTP(w, request)
	}))
	t.Cleanup(endpoint.Close)
	return &sandboxdiagnostic.QueryBridge{URL: endpoint.URL + "/mcp", Headers: map[string]string{"Authorization": "Bearer bridge-private-token"},
		Tools: map[string]string{"inspectTask": "assistant_page_resource__v1", "taskLogs": "assistant_task_logs__v1"}}
}

func TestDiagnosticQueryBridgeUsesOnlyGrantedMethods(t *testing.T) {
	t.Parallel()
	var count atomic.Int32
	bridge := diagnosticQueryFixture(t, func(ctx context.Context, name string, input map[string]any) (map[string]any, error) {
		count.Add(1)
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) > diagnosticQueryTimeout {
			t.Error("query deadline exceeds host budget")
		}
		return map[string]any{"method": name, "input": input}, nil
	})
	tools, cleanup, err := diagnosticQueryTools(t.Context(), bridge)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if len(tools) != 2 || tools["execute"] != nil {
		t.Fatalf("unexpected capabilities: %v", tools)
	}
	bridge.Tools["inspectTask"] = "ungranted_tool"
	bridge.Headers["Authorization"] = "changed-after-connect"
	for _, name := range []string{"inspectTask", "taskLogs"} {
		raw, err := tools[name](t.Context(), json.RawMessage(`{"taskId":"fixed-task"}`))
		if err != nil || !strings.Contains(string(raw), "fixed-task") || strings.Contains(string(raw), "ungranted_tool") {
			t.Fatalf("query=%s result=%s err=%v", name, raw, err)
		}
	}
	if _, err := tools["inspectTask"](t.Context(), json.RawMessage(`[]`)); err == nil {
		t.Fatal("non-object query accepted")
	}
	if count.Load() != 2 {
		t.Fatalf("unexpected remote calls: %d", count.Load())
	}
}

func TestDiagnosticQueryBridgeRejectsUnsafeGrants(t *testing.T) {
	for _, failure := range []string{"url", "userinfo", "fragment", "empty tools", "unknown sdk", "incorrect remote", "headers"} {
		t.Run(failure, func(t *testing.T) {
			bridge := &sandboxdiagnostic.QueryBridge{URL: "http://127.0.0.1/mcp", Tools: map[string]string{"inspectTask": "assistant_page_resource__v1"}}
			switch failure {
			case "url":
				bridge.URL = "file:///private/path"
			case "userinfo":
				bridge.URL = "http://credential@127.0.0.1/mcp"
			case "fragment":
				bridge.URL += "#secret"
			case "empty tools":
				bridge.Tools = nil
			case "unknown sdk":
				bridge.Tools["deleteTask"] = "assistant_task_delete__v1"
			case "incorrect remote":
				bridge.Tools["inspectTask"] = "assistant_task_delete__v1"
			case "headers":
				bridge.Headers = map[string]string{"Authorization": "Bearer secret\nInjected: value"}
			}
			if _, err := validateDiagnosticQueryBridge(bridge); err == nil {
				t.Fatal("unsafe query grant accepted")
			}
		})
	}
}

func TestDiagnosticQueryBridgeCancellationAndClose(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	bridge := diagnosticQueryFixture(t, func(ctx context.Context, _ string, _ map[string]any) (map[string]any, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	tools, cleanup, err := diagnosticQueryTools(t.Context(), bridge)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := tools["inspectTask"](ctx, json.RawMessage(`{}`)); done <- err }()
	<-entered
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled query succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("query did not honor cancellation")
	}
	cleanup()
	if _, err := tools["inspectTask"](t.Context(), json.RawMessage(`{}`)); err == nil {
		t.Fatal("closed query session still callable")
	}
}
