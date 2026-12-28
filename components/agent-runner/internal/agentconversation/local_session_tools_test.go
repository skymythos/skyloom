package agentconversation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc/metadata"
)

func sessionToolAuthorization(t *testing.T, allowed *atomic.Bool) native.MCPServer {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	server.AddTool(&mcp.Tool{Name: native.SessionToolsAuthorizeToolName, InputSchema: json.RawMessage(`{"type":"object","required":["toolName"],"properties":{"toolName":{"type":"string"}}}`)}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		out := map[string]bool{"allowed": allowed.Load()}
		return &mcp.CallToolResult{StructuredContent: out, Content: []mcp.Content{&mcp.TextContent{Text: `{"allowed":true}`}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	httpServer := httptest.NewServer(handler)
	t.Cleanup(httpServer.Close)
	return native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: httpServer.URL, Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer test"}}}
}

func sessionToolClient(t *testing.T, endpoint native.MCPServer) *mcp.ClientSession {
	t.Helper()
	u := endpoint.URL
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	transport := sessionAuthorizationTransport{headers: endpoint.Headers}
	requestURL, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	transport.endpoint = requestURL.URL
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: u, DisableStandaloneSSE: true, MaxRetries: -1, HTTPClient: &http.Client{Transport: transport}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func localSessionToolFixture(t *testing.T, shared bool) (*Store, *Server, native.RunRequest, *atomic.Bool) {
	t.Helper()
	store := openTest(t)
	input := fixture("local-tools")
	sources := []api.InstructionSource{
		{Kind: "system_skill", ID: "public", Name: "Public", Version: "v1", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("hello")}}},
		{Kind: "selected_skill", ID: "private", Name: "Private", Version: "v1", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("secret")}}},
		{Kind: "installed_skill", ID: "workspace_private:ws:skill:feishu-bill-query", Name: "feishu-bill-query", Version: "0.0.0-saved.a9daf718aec0", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("bill-query-guide")}}},
	}
	if shared {
		sources = append(sources, api.InstructionSource{Kind: "group_context"})
	}
	input.Turn.Instructions = &api.InstructionSnapshot{Sources: sources}
	if _, _, err := store.Accept(t.Context(), input, "key"); err != nil {
		t.Fatal(err)
	}
	if err := store.Start(t.Context(), "workspace", input.Conversation.ID, input.Turn.ID); err != nil {
		t.Fatal(err)
	}
	allowed := &atomic.Bool{}
	allowed.Store(true)
	grant := &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{native.SessionToolSkillRead, native.SessionToolPresentUI}, Authorization: sessionToolAuthorization(t, allowed)}
	run := native.RunRequest{WorkspaceID: "workspace", ConversationID: input.Conversation.ID, TurnID: input.Turn.ID, RuntimeGeneration: 7, SessionTools: grant}
	return store, &Server{store: store, generation: 7}, run, allowed
}

func callLocalSessionTool(t *testing.T, client *mcp.ClientSession, name string, args any, wantError bool) *mcp.CallToolResult {
	t.Helper()
	out, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil || out == nil || out.IsError != wantError {
		t.Fatalf("call %s: %#v %v", name, out, err)
	}
	return out
}

func TestLocalSessionMCPAuthorizationAndFrozenScope(t *testing.T) {
	t.Parallel()
	store, server, run, allowed := localSessionToolFixture(t, true)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request, closeTools, err := server.openLocalSessionTools(ctx, run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	if request.SessionTools != nil || len(request.MCPServers) != 1 {
		t.Fatalf("unexpected request: %+v", request)
	}
	client := sessionToolClient(t, request.MCPServers[0])
	out := callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "public", "path": "SKILL.md"}, false)
	value, _ := json.Marshal(out.StructuredContent)
	if !strings.Contains(string(value), "hello") {
		t.Fatalf("missing frozen content: %s", value)
	}
	callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "private", "path": "SKILL.md"}, true)
	callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "workspace_private:ws:skill:feishu-bill-query", "path": "SKILL.md"}, true)
	allowed.Store(false)
	callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "public"}, true)
	allowed.Store(true)
	presentation := map[string]any{"schemaVersion": "fusion.ui/1", "catalogVersion": "fusion.console/1", "spec": map[string]any{"root": map[string]any{"component": "Summary", "key": "root", "props": map[string]any{"title": "Title", "text": "Text"}}}}
	callLocalSessionTool(t, client, native.SessionToolPresentUI, presentation, false)
	events, err := store.Events(t.Context(), "workspace", run.ConversationID, 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.Type == api.RuntimeUsageEventType {
			count++
		}
	}
	if count != 3 {
		t.Fatalf("expected skill and MCP start/end, got %d", count)
	}
	unknown, unknownErr := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "unknown", Arguments: map[string]any{}})
	if unknownErr == nil && unknown != nil && !unknown.IsError {
		t.Fatal("unknown tool succeeded")
	}
	cancel()
	testConvPollUntil(t, 3*time.Second, 10*time.Millisecond, func() bool {
		response, err := http.Get(request.MCPServers[0].URL)
		if err != nil {
			return true
		}
		_ = response.Body.Close()
		return false
	}, func() {
		t.Fatal("cancelled endpoint remains open")
	})
}

func TestSessionToolCapabilitiesRequireOwnerAndGeneration(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	server := &Server{store: store, generation: 7}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, &api.Request{Operation: api.OperationSessionToolsCapabilities, WorkspaceID: "workspace"})
	var capabilities api.SessionToolsCapabilities
	if err != nil || response.Error != "" || json.Unmarshal(response.Data, &capabilities) != nil || capabilities.RuntimeGeneration != 7 || len(capabilities.Versions) != 3 || capabilities.Versions[0] != native.SessionToolsVersion || capabilities.Versions[1] != native.SessionToolsProjectVersion || capabilities.Versions[2] != native.SessionToolsDispatchVersion {
		t.Fatalf("capability response: %+v %v", response, err)
	}
	ctx = metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "6"))
	if _, err = server.Call(ctx, &api.Request{Operation: api.OperationSessionToolsCapabilities, WorkspaceID: "workspace"}); err == nil {
		t.Fatal("stale generation accepted")
	}
}

func TestLocalSessionMCPRejectsPendingTerminalAndBadGrants(t *testing.T) {
	t.Parallel()
	store, server, run, _ := localSessionToolFixture(t, false)
	invalid := *run.SessionTools
	invalid.Tools = []string{native.SessionToolSkillRead, "unknown"}
	run.SessionTools = &invalid
	if _, _, err := server.openLocalSessionTools(t.Context(), run); err == nil {
		t.Fatal("unknown grant accepted")
	}
	invalid.Tools = []string{native.SessionToolSkillRead, native.SessionToolSkillRead}
	if _, _, err := server.openLocalSessionTools(t.Context(), run); err == nil {
		t.Fatal("duplicate grant accepted")
	}
	invalid.Tools = []string{native.SessionToolSkillRead}
	run.SessionTools = &invalid
	request, closeTools, err := server.openLocalSessionTools(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	response, err := http.Post(request.MCPServers[0].URL, "application/json", strings.NewReader(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad token status: %d", response.StatusCode)
	}
	client := sessionToolClient(t, request.MCPServers[0])
	if _, err = store.db.ExecContext(t.Context(), `INSERT INTO user_questions(id,conversation,turn,workspace,state,wait_state,expires_at,created_at,document) VALUES('question',?,?,?,'pending','waiting',0,0,'{}')`, run.ConversationID, run.TurnID, run.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "public"}, true)
	if _, err = store.db.ExecContext(t.Context(), `DELETE FROM user_questions WHERE id='question'`); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "public"}, false)
	installedOut := callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "workspace_private:ws:skill:feishu-bill-query", "path": "SKILL.md"}, false)
	installedRaw, _ := json.Marshal(installedOut.StructuredContent)
	if !strings.Contains(string(installedRaw), "bill-query-guide") {
		t.Fatalf("expected installed_skill content, got: %s", installedRaw)
	}
	detail, err := store.Detail(t.Context(), run.WorkspaceID, run.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.Cancel(t.Context(), run.WorkspaceID, run.ConversationID, run.TurnID, detail.Turns[0].Revision); err != nil {
		t.Fatal(err)
	}
	callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "public"}, true)
}

func TestRunContextInjectsToolsAfterCapacityAdmission(t *testing.T) {
	t.Parallel()
	store := openTest(t)
	q := fixture("native-local-tools")
	q.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "system_skill", ID: "public", Name: "Public", Version: "v1", Enabled: true, Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("captured")}}}}}
	if _, _, err := store.Accept(t.Context(), q, "key"); err != nil {
		t.Fatal(err)
	}
	allowed := &atomic.Bool{}
	allowed.Store(true)
	executor := &admissionBarrierExecutor{waiting: make(chan struct{}), permit: make(chan struct{}), started: make(chan native.RunRequest, 1), finish: make(chan struct{})}
	server := &Server{store: store, generation: 7, executor: executor, running: map[string]context.CancelFunc{}, activeRequests: map[string]native.RunRequest{}}
	request := native.RunRequest{WorkspaceID: q.Conversation.WorkspaceID, ConversationID: q.Conversation.ID, TurnID: q.Turn.ID, RuntimeGeneration: 7, ActionMode: "automatic", SessionTools: &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{native.SessionToolSkillRead}, Authorization: sessionToolAuthorization(t, allowed)}}
	server.wg.Add(1)
	go server.runContext(t.Context(), request)
	<-executor.waiting
	close(executor.permit)
	var received native.RunRequest
	select {
	case received = <-executor.started:
	case <-time.After(3 * time.Second):
		t.Fatal("admission timed out")
	}
	if received.SessionTools != nil || len(received.MCPServers) != 1 || received.MCPServers[0].Name != native.SessionToolsServerName {
		t.Fatalf("unexpected injected endpoints: %+v", received)
	}
	client := sessionToolClient(t, received.MCPServers[0])
	out := callLocalSessionTool(t, client, native.SessionToolSkillRead, map[string]any{"skillId": "public", "path": "SKILL.md"}, false)
	raw, _ := json.Marshal(out.StructuredContent)
	if !strings.Contains(string(raw), "captured") {
		t.Fatalf("unexpected output: %s", raw)
	}
	close(executor.finish)
	server.wg.Wait()
}

func TestSessionToolGrantAndLocalTokenAreRedacted(t *testing.T) {
	t.Parallel()
	request := native.RunRequest{SessionTools: &native.SessionTools{Authorization: native.MCPServer{Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer grant-secret"}}}}, MCPServers: []native.MCPServer{{Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer local-secret"}}}}}
	values := strings.Join(runtimeRedactionValues(request), "|")
	for _, secret := range []string{"grant-secret", "local-secret"} {
		if !strings.Contains(values, secret) {
			t.Fatalf("missing token for redaction: %s", secret)
		}
	}
}
