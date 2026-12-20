package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRunnerDispatchMCPPreparationTimeoutDoesNotCreateIntent(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "timed-prepare")
	record.SourceMessageID = f.source.MessageID
	var attempts atomic.Int32
	var allowed atomic.Bool
	allowed.Store(true)
	started := make(chan struct{})
	provider := mcp.NewServer(&mcp.Implementation{Name: "preparation-timeout", Version: "1"}, nil)
	provider.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{StructuredContent: map[string]bool{"allowed": allowed.Load()}}, nil
	})
	provider.AddTool(&mcp.Tool{Name: native.SessionDispatchPrepareToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if attempts.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &mcp.CallToolResult{StructuredContent: record}, nil
	})
	providerHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return provider }, &mcp.StreamableHTTPOptions{Stateless: true, PropagateRequestCancellation: true})
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		providerHandler.ServeHTTP(w, r)
	}))
	defer endpoint.Close()
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectThreadDispatch}, Dispatch: &f.authority, Authorization: native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: endpoint.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}}
	server := &Server{store: f.store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant})
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	args := map[string]any{"workItemId": "timed-prepare", "operationRevision": 1, "objective": "实现任务", "acceptanceCriteria": []string{"通过验证"}, "repositories": []string{}, "runtimeId": "codex"}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: native.SessionToolProjectThreadDispatch, Arguments: args})
	select {
	case <-started:
	default:
		t.Fatal("platform preparation was not reached")
	}
	if err == nil && (result == nil || !result.IsError) {
		t.Fatalf("timed out preparation reported success: %+v", result)
	}
	if _, err = f.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "timed-prepare", OperationRevision: 1}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("timed out preparation wrote intent: %v", err)
	}
	client = sessionToolClient(t, request.MCPServers[0])
	allowed.Store(false)
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, true)
	if attempts.Load() != 1 {
		t.Fatal("revoked authorization reached preparation")
	}
	allowed.Store(true)
	grant.Authorization.Headers[0].Value = "Bearer changed-after-open"
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	if attempts.Load() != 2 {
		t.Fatalf("expected one safe retry, got %d", attempts.Load())
	}
	closeTools()
	closedCtx, closedCancel := context.WithTimeout(t.Context(), time.Second)
	defer closedCancel()
	after, callErr := client.CallTool(closedCtx, &mcp.CallToolParams{Name: native.SessionToolProjectThreadDispatch, Arguments: args})
	if callErr == nil && after != nil && !after.IsError {
		t.Fatal("closed endpoint accepted new call")
	}

}
