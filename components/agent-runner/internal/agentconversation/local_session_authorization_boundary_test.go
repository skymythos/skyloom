package agentconversation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type failingAuthorizationFixture struct {
	server       *httptest.Server
	mode         atomic.Int32
	checks       atomic.Int32
	preparations atomic.Int32
}

func newFailingAuthorizationFixture(t *testing.T) *failingAuthorizationFixture {
	t.Helper()
	f := &failingAuthorizationFixture{}
	provider := mcp.NewServer(&mcp.Implementation{Name: "authorization-boundary", Version: "1"}, nil)
	provider.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		f.checks.Add(1)
		switch f.mode.Load() {
		case 1:
			return &mcp.CallToolResult{StructuredContent: map[string]bool{"allowed": false}}, nil
		case 2:
			return &mcp.CallToolResult{StructuredContent: map[string]any{"allowed": "yes"}}, nil
		case 3:
			return &mcp.CallToolResult{StructuredContent: map[string]any{}}, nil
		case 4:
			return &mcp.CallToolResult{IsError: true}, nil
		default:
			return &mcp.CallToolResult{StructuredContent: map[string]bool{"allowed": true}}, nil
		}
	})
	provider.AddTool(&mcp.Tool{Name: native.SessionDispatchPrepareToolName, InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		f.preparations.Add(1)
		return &mcp.CallToolResult{StructuredContent: map[string]any{}}, nil
	})
	f.server = httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return provider }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(f.server.Close)
	return f
}
func (f *failingAuthorizationFixture) endpoint() native.MCPServer {
	return native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: f.server.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}
}
func openBoundaryProjectTools(t *testing.T, f dispatchRunnerFixture, provider *failingAuthorizationFixture) (native.MCPServer, func()) {
	t.Helper()
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectMemoryRemember, native.SessionToolProjectThreadDispatch}, Dispatch: &f.authority, Authorization: provider.endpoint()}
	server := &Server{store: f.store, generation: 7}
	request, closeTools, err := server.openLocalSessionTools(t.Context(), native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 7, SessionTools: grant})
	if err != nil {
		t.Fatal(err)
	}
	if len(request.MCPServers) != 1 {
		t.Fatalf("endpoint count: %d", len(request.MCPServers))
	}
	return request.MCPServers[0], closeTools
}
func assertNoBoundaryWrites(t *testing.T, f dispatchRunnerFixture) {
	t.Helper()
	var count int
	if err := f.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM project_dispatch_records WHERE workspace=? AND project=?`, f.authority.WorkspaceID, f.authority.ProjectID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("dispatch persisted: %d %v", count, err)
	}
	value, err := f.store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.recall", WorkspaceID: f.authority.WorkspaceID, ProjectID: f.authority.ProjectID, Value: encode(api.ProjectMemoryRecallRequest{Query: "sensitive-write"})})
	if err != nil {
		t.Fatal(err)
	}
	if len(value.([]api.ProjectMemory)) != 0 {
		t.Fatalf("memory write persisted: %+v", value)
	}
}
func TestLocalSessionAuthorizationFailureBlocksProjectWrites(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name          string
		mode          int32
		closeProvider bool
	}{{"denied", 1, false}, {"wrong response type", 2, false}, {"missing response field", 3, false}, {"tool error", 4, false}, {"network closed", 0, true}} {
		t.Run(test.name, func(t *testing.T) {
			f := newDispatchRunnerFixture(t)
			provider := newFailingAuthorizationFixture(t)
			endpoint, closeTools := openBoundaryProjectTools(t, f, provider)
			defer closeTools()
			client := sessionToolClient(t, endpoint)
			provider.mode.Store(test.mode)
			if test.closeProvider {
				provider.server.Close()
			}
			callLocalSessionTool(t, client, native.SessionToolProjectMemoryRemember, map[string]any{"title": "sensitive-write", "content": "must not persist"}, true)
			callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, map[string]any{"workItemId": "blocked", "operationRevision": 1, "objective": "work", "acceptanceCriteria": []string{"verified"}}, true)
			if provider.preparations.Load() != 0 {
				t.Fatal("unauthorized call reached dispatch provider")
			}
			if !test.closeProvider && provider.checks.Load() < 2 {
				t.Fatalf("authorization not checked: %d", provider.checks.Load())
			}
			assertNoBoundaryWrites(t, f)
		})
	}
}
func TestLocalSessionTerminalTurnAndClosedEndpointCannotPublishWrites(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	provider := newFailingAuthorizationFixture(t)
	endpoint, closeTools := openBoundaryProjectTools(t, f, provider)
	client := sessionToolClient(t, endpoint)
	if err := f.store.AppendNative(t.Context(), f.parent.WorkspaceID, f.parent.ID, f.source.ID, native.Event{Sequence: 1, Kind: "completed"}); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectMemoryRemember, map[string]any{"title": "sensitive-write", "content": "must not persist"}, true)
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, map[string]any{"workItemId": "terminal", "operationRevision": 1, "objective": "work", "acceptanceCriteria": []string{"verified"}}, true)
	if provider.checks.Load() != 0 || provider.preparations.Load() != 0 {
		t.Fatal("terminal turn reached authorization or provider")
	}
	closeTools()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result, err := client.CallTool(ctx, &mcp.CallToolParams{Name: native.SessionToolProjectMemoryRemember, Arguments: map[string]any{"title": "sensitive-write", "content": "must not persist"}})
	if err == nil && result != nil && !result.IsError {
		t.Fatal("closed endpoint reported a successful write")
	}
	assertNoBoundaryWrites(t, f)
}
func TestLocalSessionWrongRuntimeOrProjectCannotReachProvider(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	provider := newFailingAuthorizationFixture(t)
	grant := &native.SessionTools{Version: native.SessionToolsDispatchVersion, Tools: []string{native.SessionToolProjectThreadDispatch}, Dispatch: &f.authority, Authorization: provider.endpoint()}
	server := &Server{store: f.store, generation: 7}
	request := native.RunRequest{WorkspaceID: f.authority.WorkspaceID, ConversationID: f.parent.ID, TurnID: f.source.ID, RuntimeGeneration: 6, SessionTools: grant}
	if _, _, err := server.openLocalSessionTools(t.Context(), request); err == nil {
		t.Fatal("stale runtime opened endpoint")
	}
	wrong := f.authority
	wrong.ProjectID = "other-project"
	grant.Dispatch = &wrong
	request.RuntimeGeneration = 7
	if _, _, err := server.openLocalSessionTools(t.Context(), request); err == nil {
		t.Fatal("foreign project opened endpoint")
	}
	if provider.checks.Load() != 0 || provider.preparations.Load() != 0 {
		t.Fatal("invalid scope reached provider")
	}
	assertNoBoundaryWrites(t, f)
}

func TestLocalSessionClosedStoreFailsBeforeAuthorizationAndWrite(t *testing.T) {
	t.Parallel()
	f := newDispatchRunnerFixture(t)
	provider := newFailingAuthorizationFixture(t)
	endpoint, closeTools := openBoundaryProjectTools(t, f, provider)
	client := sessionToolClient(t, endpoint)
	if err := f.store.Close(); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolProjectMemoryRemember, map[string]any{"title": "sensitive-write", "content": "must not persist"}, true)
	callLocalSessionTool(t, client, native.SessionToolProjectThreadDispatch, map[string]any{"workItemId": "closed", "operationRevision": 1, "objective": "work", "acceptanceCriteria": []string{"verified"}}, true)
	closeTools()
	if provider.checks.Load() != 0 || provider.preparations.Load() != 0 {
		t.Fatal("closed Store reached provider")
	}
	reopened, err := Open(f.store.root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reopened.Close() }()
	var count int
	if err = reopened.db.QueryRowContext(t.Context(), `SELECT count(*) FROM project_dispatch_records WHERE workspace=? AND project=?`, f.authority.WorkspaceID, f.authority.ProjectID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("closed Store persisted dispatch: %d %v", count, err)
	}
}
