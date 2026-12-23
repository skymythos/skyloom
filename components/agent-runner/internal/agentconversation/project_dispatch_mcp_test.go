package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func dispatchAuthorizationFixture(t *testing.T, record api.ProjectDispatchRecord, allowed *atomic.Bool, preparations *atomic.Int32) native.MCPServer {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "dispatch-test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{StructuredContent: map[string]bool{"allowed": allowed.Load()}}, nil
	})
	server.AddTool(&mcp.Tool{Name: native.SessionDispatchPrepareToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		preparations.Add(1)
		return &mcp.CallToolResult{StructuredContent: record}, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(httpServer.Close)
	return native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: httpServer.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}
}
func TestRunnerDispatchMCPRealEndpoints(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "issue/123")
	record.SourceMessageID = f.source.MessageID
	var allowed atomic.Bool
	allowed.Store(true)
	var preparations atomic.Int32
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectThreadDispatch, native.SessionToolProjectThreadDispatchGet, native.SessionToolProjectThreadDispatchStop}, Dispatch: &f.authority, Authorization: dispatchAuthorizationFixture(t, record, &allowed, &preparations)}
	server := &Server{store: f.store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant})
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	if len(request.MCPServers) != 1 || request.MCPServers[0].Name != "skymythos-project" || len(request.MCPServers[0].ReadOnlyTools) != 1 || request.MCPServers[0].ReadOnlyTools[0] != native.SessionToolProjectThreadDispatchGet {
		t.Fatalf("endpoint metadata: %+v", request.MCPServers)
	}
	client := sessionToolClient(t, request.MCPServers[0])
	listing, err := client.ListTools(t.Context(), nil)
	if err != nil || len(listing.Tools) != 3 {
		t.Fatalf("directory: %+v %v", listing, err)
	}
	args := map[string]any{"workItemId": "issue/123", "operationRevision": 1, "objective": "实现任务", "acceptanceCriteria": []string{"通过验证"}, "repositories": []string{}, "runtimeId": "codex"}
	out := callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	raw, _ := json.Marshal(out.StructuredContent)
	if strings.Contains(string(raw), "submitKey") || strings.Contains(string(raw), "authority") || strings.Contains(string(raw), "sourceTurn") {
		t.Fatalf("private record exposed: %s", raw)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	if preparations.Load() != 1 {
		t.Fatalf("idempotent replay made %d preparations", preparations.Load())
	}
	tx, err := f.store.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := dispatchRecord(t.Context(), tx, f.authority, "issue/123", 1)
	if err != nil {
		t.Fatal(err)
	}
	saved.AuthorizedUntil = time.Now().Add(time.Minute)
	if err = saveProjectDispatch(t.Context(), tx, saved); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	saved, err = f.store.claimLocalDispatch(t.Context(), map[string]time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	thread, err := server.prepareLocalDispatchThread(t.Context(), saved)
	if err != nil {
		t.Fatal(err)
	}
	if thread.WorkItemID != "issue/123" || strings.Contains(thread.RootPath, "issue/123") {
		t.Fatalf("business ID escaped into directory: %+v", thread)
	}
	if err = f.store.saveLocalDispatch(t.Context(), saved); err != nil {
		t.Fatal(err)
	}
	get := map[string]any{"workItemId": "issue/123", "operationRevision": 1}
	out = callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatchGet, get, false)
	var operation api.ProjectDispatchOperation
	raw, _ = json.Marshal(out.StructuredContent)
	if err = json.Unmarshal(raw, &operation); err != nil || operation.ID != record.Operation.ID {
		t.Fatalf("get: %s %v", raw, err)
	}
	stop := map[string]any{"workItemId": "issue/123", "operationRevision": 1, "expectedRevision": operation.Revision + 1, "requestSha256": operation.RequestSHA256}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatchStop, stop, true)
	stop["expectedRevision"] = operation.Revision
	binding, err := f.store.Binding(t.Context(), f.parent.WorkspaceID, f.parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	binding, err = f.store.ActionMode(t.Context(), f.parent.WorkspaceID, f.parent.ID, "confirm_each", binding.ActionModeRevision)
	if err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatchStop, stop, true)
	if _, err = f.store.ActionMode(t.Context(), f.parent.WorkspaceID, f.parent.ID, "automatic", binding.ActionModeRevision); err != nil {
		t.Fatal(err)
	}
	callScopedMCPRequest(t, request.MCPServers[0], native.SessionToolProjectThreadDispatchStop, stop, "forged")
	callScopedMCPRequest(t, request.MCPServers[0], native.SessionToolProjectThreadDispatchStop, stop, "other-forged")
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatchStop, stop, true)
	allowed.Store(false)
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatchGet, get, true)
	allowed.Store(true)
	if err = f.store.AppendNative(t.Context(), f.parent.WorkspaceID, f.parent.ID, f.source.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	args["workItemId"] = "terminal-work"
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, true)
	if preparations.Load() != 1 {
		t.Fatal("terminal MCP turn invoked preparation")
	}
}

func TestRunnerDispatchMCPUsesDeliveredMainInputSource(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	parent, turn := mainInputFixture(t, store)
	authority := api.ProjectDispatchAuthority{OrganizationID: "org", UserID: "owner", WorkspaceID: parent.WorkspaceID, ProjectID: parent.ProjectID, ParentConversationID: parent.ID, Epoch: 1}
	fixture := dispatchRunnerFixture{store, authority, parent, turn}
	if _, err := fixture.call(t.Context(), api.DispatchActivate, api.ProjectDispatchCommand{}); err != nil {
		t.Fatal(err)
	}
	input, _, err := store.AcceptMainInput(t.Context(), mainInputCandidate(parent, "extra-source"), "extra-source")
	if err != nil {
		t.Fatal(err)
	}
	record := fixture.record(t, "extra-work")
	record.SourceMessageID = input.Message.ID
	var allowed atomic.Bool
	allowed.Store(true)
	var preparations atomic.Int32
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectThreadDispatch}, Dispatch: &authority, Authorization: dispatchAuthorizationFixture(t, record, &allowed, &preparations)}
	server := &Server{store: store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: authority.WorkspaceID, ConversationID: parent.ID, TurnID: turn.ID, RuntimeGeneration: 7, SessionTools: grant})
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	args := map[string]any{"workItemId": "extra-work", "operationRevision": 1, "objective": "实现任务", "acceptanceCriteria": []string{"通过验证"}, "repositories": []string{}, "runtimeId": "codex"}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, true)
	if err = store.AppendNative(t.Context(), parent.WorkspaceID, parent.ID, turn.ID, native.Event{Sequence: 1, Kind: "input", InputID: input.Message.ID, InputState: api.MainInputDelivered}); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	result, err := fixture.call(t.Context(), api.DispatchGet, api.ProjectDispatchCommand{WorkItemID: "extra-work", OperationRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	if result.(api.ProjectDispatchRecord).SourceMessageID != input.Message.ID {
		t.Fatal("delivered source not frozen")
	}
}

func TestRunnerDispatchMCPAcceptsFullResponsesFieldsWithEmptyModelRef(t *testing.T) {
	f := newDispatchRunnerFixture(t)
	normalized, err := projectdispatch.Normalize(api.ProjectDispatchRequest{
		WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID, ParentConversationID: f.authority.ParentConversationID,
		WorkItemID: "responses-empty-model-ref", OperationRevision: 1, ExpectedRevision: 0,
		Title: "评估优化方向", Objective: "调查 skill 并提出优化方向", Context: "仅调查与建议",
		AcceptanceCriteria: []string{"阅读实际文件"}, Repositories: []string{"repositories/repo-1744db53e6d228f2/skills"},
		RuntimeID: "pi", ModelRef: &api.ThreadModelRef{}, Priority: 50,
	})
	if err != nil {
		t.Fatal(err)
	}
	id := projectdispatch.ID(f.authority, normalized)
	record := api.ProjectDispatchRecord{
		Authority: f.authority, Input: normalized, InputSHA256: projectdispatch.InputDigest(normalized),
		SourceTurn: f.source.ID, SourceMessageID: f.source.MessageID, EnvironmentGeneration: 7, SubmitKey: "dispatch-submit-" + id,
		Operation: api.ProjectDispatchOperation{
			ProjectDispatchRequest: normalized, ID: id, ThreadID: projectdispatch.ThreadID(f.authority, normalized.WorkItemID),
			UserID: f.authority.UserID, OrganizationID: f.authority.OrganizationID, RequestSHA256: projectdispatch.Hash(normalized), Phase: "pending_capacity",
		},
	}
	var allowed atomic.Bool
	allowed.Store(true)
	var preparations atomic.Int32
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectThreadDispatch}, Dispatch: &f.authority, Authorization: dispatchAuthorizationFixture(t, record, &allowed, &preparations)}
	server := &Server{store: f.store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant})
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	args := map[string]any{
		"acceptanceCriteria": []string{"阅读实际文件"}, "context": "仅调查与建议",
		"dependencies": []any{}, "existingThreadId": "", "expectedRevision": 0,
		"modelRef":  map[string]any{"gatewayId": "", "model": ""},
		"objective": "调查 skill 并提出优化方向", "operationRevision": 1, "priority": 50,
		"repositories": []string{"repositories/repo-1744db53e6d228f2/skills"},
		"runtimeId":    "pi", "title": "评估优化方向", "workItemId": "responses-empty-model-ref",
	}
	out := callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	var operation api.ProjectDispatchOperation
	raw, _ := json.Marshal(out.StructuredContent)
	if json.Unmarshal(raw, &operation) != nil || operation.ModelRef != nil || operation.ID != id || preparations.Load() != 1 {
		t.Fatalf("full responses dispatch failed: %s preparations=%d", raw, preparations.Load())
	}
}

func TestRunnerDispatchMCPReturnsZeroWriteRejectionsAndBlocksForgedCodes(t *testing.T) {
	f := newDispatchRunnerFixture(t)
	record := f.record(t, "retry-work")
	record.SourceMessageID = f.source.MessageID
	type boxedResponse struct{ value any }
	var response atomic.Value
	response.Store(boxedResponse{map[string]any{"status": "rejected", "code": "invalid_repository_selection", "message": "仓库路径无效", "availableRepositories": []string{"repo-id/skills"}}})
	server := mcp.NewServer(&mcp.Implementation{Name: "dispatch-reject-test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{StructuredContent: map[string]bool{"allowed": true}}, nil
	})
	server.AddTool(&mcp.Tool{Name: native.SessionDispatchPrepareToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{StructuredContent: response.Load().(boxedResponse).value}, nil
	})
	httpServer := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(httpServer.Close)
	auth := native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: httpServer.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectThreadDispatch}, Dispatch: &f.authority, Authorization: auth}
	srv := &Server{store: f.store, generation: 7}
	request, closeTools, err := srv.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant})
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	client := sessionToolClient(t, request.MCPServers[0])
	args := map[string]any{"workItemId": "retry-work", "operationRevision": 1, "objective": "实现任务", "acceptanceCriteria": []string{"通过验证"}, "repositories": []string{"repo-id"}, "runtimeId": "codex"}
	out := callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	raw, _ := json.Marshal(out.StructuredContent)
	if !strings.Contains(string(raw), `"invalid_repository_selection"`) {
		t.Fatalf("expected structured repository rejection, got %s", raw)
	}
	if _, err = f.store.ProjectDispatch(t.Context(), api.Request{Operation: api.DispatchGet, WorkspaceID: f.authority.WorkspaceID, Value: encode(api.ProjectDispatchCommand{Authority: f.authority, WorkItemID: "retry-work", OperationRevision: 1})}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rejected dispatch persisted record: %v", err)
	}
	response.Store(boxedResponse{map[string]any{"status": "rejected", "code": "model_runtime_unavailable", "message": "模型与运行器不兼容"}})
	out = callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	raw, _ = json.Marshal(out.StructuredContent)
	if !strings.Contains(string(raw), `"model_runtime_unavailable"`) {
		t.Fatalf("expected model rejection, got %s", raw)
	}
	for _, forged := range []map[string]any{
		{"status": "rejected", "code": "unknown_code", "message": "x"},
		{"status": "rejected", "code": "model_runtime_unavailable", "message": ""},
		{"status": "rejected", "code": "model_runtime_unavailable", "message": "x", "extra": true},
	} {
		response.Store(boxedResponse{forged})
		bad := callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, true)
		if text := bad.Content[0].(*mcp.TextContent).Text; text != "tool_invocation_failed" {
			t.Fatalf("forged rejection %v returned %s", forged, text)
		}
	}
	response.Store(boxedResponse{record})
	args["repositories"] = []string{}
	out = callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, args, false)
	var op api.ProjectDispatchOperation
	raw, _ = json.Marshal(out.StructuredContent)
	if json.Unmarshal(raw, &op) != nil || op.ID != record.Operation.ID {
		t.Fatalf("retry with same workItemId failed: %s", raw)
	}
}
