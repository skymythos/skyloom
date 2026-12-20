package agentconversation

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func openLocalDispatchMCP(t *testing.T, f dispatchRunnerFixture, authorization native.MCPServer) *mcp.ClientSession {
	t.Helper()
	grant := &native.SessionTools{
		Version: native.SessionToolsDispatchVersion,
		Tools: []string{
			native.SessionToolProjectThreadDispatch,
			native.SessionToolProjectThreadDispatchGet,
			native.SessionToolProjectThreadDispatchStop,
		},
		Dispatch:      &f.authority,
		Authorization: authorization,
	}
	server := &Server{store: f.store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{
		WorkspaceID:       f.authority.WorkspaceID,
		ConversationID:    f.parent.ID,
		TurnID:            f.source.ID,
		RuntimeGeneration: 7,
		SessionTools:      grant,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closeTools)
	if len(request.MCPServers) != 1 {
		t.Fatalf("local MCP endpoints: %+v", request.MCPServers)
	}
	return sessionToolClient(t, request.MCPServers[0])
}

func TestLocalDispatchMCPRejectsBadInputBeforePreparation(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "not-created")
	record.SourceMessageID = f.source.MessageID
	var allowed atomic.Bool
	allowed.Store(true)
	var preparations atomic.Int32
	authorization := dispatchAuthorizationFixture(t, record, &allowed, &preparations)
	client := openLocalDispatchMCP(t, f, authorization)

	const (
		dispatch = native.SessionToolProjectThreadDispatch
		get      = native.SessionToolProjectThreadDispatchGet
		stop     = native.SessionToolProjectThreadDispatchStop
	)
	dispatchArgs := map[string]any{
		"workItemId": "bad-input-work", "operationRevision": 1,
		"objective": "实现任务", "acceptanceCriteria": []string{"通过验证"},
		"repositories": []string{}, "runtimeId": "codex",
	}
	getArgs := map[string]any{"workItemId": "bad-input-work", "operationRevision": 1}
	stopArgs := map[string]any{
		"workItemId": "bad-input-work", "operationRevision": 1,
		"expectedRevision": 1, "requestSha256": strings.Repeat("a", 64),
	}
	remove := func(input map[string]any, key string) map[string]any {
		out := copyDispatchMCPArgs(input)
		delete(out, key)
		return out
	}
	with := func(input map[string]any, key string, value any) map[string]any {
		out := copyDispatchMCPArgs(input)
		out[key] = value
		return out
	}
	long := strings.Repeat("w", 201)
	tests := []struct {
		name string
		tool string
		args map[string]any
	}{
		{name: "dispatch/missing-objective", tool: dispatch, args: remove(dispatchArgs, "objective")},
		{name: "dispatch/extra-field", tool: dispatch, args: with(dispatchArgs, "unexpected", true)},
		{name: "dispatch/null-field", tool: dispatch, args: with(dispatchArgs, "workItemId", nil)},
		{name: "dispatch/wrong-type", tool: dispatch, args: with(dispatchArgs, "operationRevision", "1")},
		{name: "dispatch/zero-version", tool: dispatch, args: with(dispatchArgs, "operationRevision", 0)},
		{name: "dispatch/forged-workspace", tool: dispatch, args: with(dispatchArgs, "workspaceId", "other-workspace")},
		{name: "dispatch/forged-project", tool: dispatch, args: with(dispatchArgs, "projectId", "other-project")},
		{name: "dispatch/overlong-work-item", tool: dispatch, args: with(dispatchArgs, "workItemId", long)},
		{name: "dispatch/overlong-objective", tool: dispatch, args: with(dispatchArgs, "objective", strings.Repeat("x", 32001))},
		{name: "get/missing-revision", tool: get, args: remove(getArgs, "operationRevision")},
		{name: "get/extra-field", tool: get, args: with(getArgs, "unexpected", true)},
		{name: "get/null-field", tool: get, args: with(getArgs, "workItemId", nil)},
		{name: "get/wrong-type", tool: get, args: with(getArgs, "operationRevision", "1")},
		{name: "get/zero-version", tool: get, args: with(getArgs, "operationRevision", 0)},
		{name: "get/forged-workspace", tool: get, args: with(getArgs, "workspaceId", "other-workspace")},
		{name: "get/forged-project", tool: get, args: with(getArgs, "projectId", "other-project")},
		{name: "get/overlong-work-item", tool: get, args: with(getArgs, "workItemId", long)},
		{name: "stop/missing-expected-revision", tool: stop, args: remove(stopArgs, "expectedRevision")},
		{name: "stop/extra-field", tool: stop, args: with(stopArgs, "unexpected", true)},
		{name: "stop/null-field", tool: stop, args: with(stopArgs, "workItemId", nil)},
		{name: "stop/wrong-type", tool: stop, args: with(stopArgs, "operationRevision", "1")},
		{name: "stop/zero-version", tool: stop, args: with(stopArgs, "operationRevision", 0)},
		{name: "stop/forged-workspace", tool: stop, args: with(stopArgs, "workspaceId", "other-workspace")},
		{name: "stop/forged-project", tool: stop, args: with(stopArgs, "projectId", "other-project")},
		{name: "stop/overlong-work-item", tool: stop, args: with(stopArgs, "workItemId", long)},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			callLocalSessionTool(t, client, test.tool, test.args, true)
			if got := preparations.Load(); got != 0 {
				t.Fatalf("preparation provider received invalid input %d times", got)
			}
			assertNoProjectDispatchRecords(t, f)
		})
	}
}

func copyDispatchMCPArgs(input map[string]any) map[string]any {
	output := make(map[string]any, len(input)+1)
	maps.Copy(output, input)
	return output
}

func TestLocalDispatchMCPFailsClosedOnBadPreparationResponses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*api.ProjectDispatchRecord)
	}{
		{
			name: "missing-operation-id",
			mutate: func(record *api.ProjectDispatchRecord) {
				record.Operation.ID = ""
			},
		},
		{
			name: "wrong-project-binding",
			mutate: func(record *api.ProjectDispatchRecord) {
				record.Authority.ProjectID = "other-project"
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f := newDispatchRunnerFixture(t)
			record := f.record(t, "provider-work")
			record.SourceMessageID = f.source.MessageID
			test.mutate(&record)
			var allowed atomic.Bool
			allowed.Store(true)
			var preparations atomic.Int32
			authorization := dispatchAuthorizationFixture(t, record, &allowed, &preparations)
			client := openLocalDispatchMCP(t, f, authorization)
			callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, validLocalDispatchArgs(), true)
			if got := preparations.Load(); got != 1 {
				t.Fatalf("preparation calls = %d, want 1", got)
			}
			assertNoProjectDispatchRecords(t, f)
		})
	}

	t.Run("is-error-result", func(t *testing.T) {
		f := newDispatchRunnerFixture(t)
		var preparations atomic.Int32
		client := openLocalDispatchMCP(t, f, dispatchPreparationErrorFixture(t, &preparations))
		callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, validLocalDispatchArgs(), true)
		if got := preparations.Load(); got != 1 {
			t.Fatalf("preparation calls = %d, want 1", got)
		}
		assertNoProjectDispatchRecords(t, f)
	})
}

func validLocalDispatchArgs() map[string]any {
	return map[string]any{
		"workItemId": "provider-work", "operationRevision": 1,
		"objective": "实现任务", "acceptanceCriteria": []string{"通过验证"},
		"repositories": []string{}, "runtimeId": "codex",
	}
}

func dispatchPreparationErrorFixture(t *testing.T, preparations *atomic.Int32) native.MCPServer {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "dispatch-error-test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{StructuredContent: map[string]bool{"allowed": true}}, nil
	})
	server.AddTool(&mcp.Tool{Name: native.SessionDispatchPrepareToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		preparations.Add(1)
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "preparation rejected"}}}, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(httpServer.Close)
	return native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: httpServer.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}
}

func assertNoProjectDispatchRecords(t *testing.T, f dispatchRunnerFixture) {
	t.Helper()
	var count int
	if err := f.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM project_dispatch_records`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("invalid MCP input left %d dispatch records", count)
	}
}

func TestLocalDispatchMCPInvalidArgumentsRecoveryVsForbidden(t *testing.T) {
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "bad-arg-work")
	record.SourceMessageID = f.source.MessageID
	var allowed atomic.Bool
	allowed.Store(true)
	var preparations atomic.Int32
	client := openLocalDispatchMCP(t, f, dispatchAuthorizationFixture(t, record, &allowed, &preparations))

	partial := copyDispatchMCPArgs(validLocalDispatchArgs())
	partial["workItemId"] = "bad-arg-work"
	partial["modelRef"] = map[string]any{"gatewayId": "g", "model": ""}
	out := callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, partial, true)
	text := out.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, `"tool_invalid_arguments"`) {
		t.Fatalf("partial modelRef did not return tool_invalid_arguments: %s", text)
	}

	forged := copyDispatchMCPArgs(validLocalDispatchArgs())
	forged["workspaceId"] = "other-workspace"
	forgedOut := callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, forged, true)
	forgedText := forgedOut.Content[0].(*mcp.TextContent).Text
	if forgedText != "tool_invocation_failed" {
		t.Fatalf("forged scope leaked recovery hint: %s", forgedText)
	}

	var prepCalls atomic.Int32
	prepFailClient := openLocalDispatchMCP(t, f, dispatchPreparationErrorFixture(t, &prepCalls))
	prepOut := callLocalSessionTool(t, prepFailClient, native.SessionToolProjectThreadDispatch, validLocalDispatchArgs(), true)
	if prepText := prepOut.Content[0].(*mcp.TextContent).Text; prepText != "tool_invocation_failed" {
		t.Fatalf("preparation failure leaked recovery hint: %s", prepText)
	}
}
