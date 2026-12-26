package workspaceagent_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/mcpgateway"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type stubSelectedMCP struct {
	servers  []native.MCPServer
	calls    int
	purposes []string
}

func (s *stubSelectedMCP) ResolveSelectedMCP(ctx context.Context, _ iam.Principal, _, _ string, _ *artifactruntime.Selection) ([]native.MCPServer, error) {
	s.calls++
	s.purposes = append(s.purposes, mcpgateway.BindingPurpose(ctx))
	return s.servers, nil
}

func TestResolveEinoMCPToolsDiscoversAndExecutesGatewayTools(t *testing.T) {
	srv := mcp.NewServer(&mcp.Implementation{Name: "lark-mock", Version: "1"}, nil)
	srv.AddTool(&mcp.Tool{
		Name:        "lark_doc-read_with_a_very_long_identifier_exceeding_forty_eight_chars",
		Description: "Read Lark document",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"doc":{"type":"string"}},"required":["doc"]}`),
	}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "doc:" + string(req.Params.Arguments)}},
		}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if r.Header.Get("Authorization") != "Bearer lease-tok" {
			return nil
		}
		return srv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	httpSrv := httptest.NewServer(handler)
	defer httpSrv.Close()

	resolver := &stubSelectedMCP{
		servers: []native.MCPServer{{
			CapabilityID:   "builtin-lark",
			CapabilityName: "lark",
			Name:           "selected-lark",
			URL:            strings.Replace(httpSrv.URL, "127.0.0.1", "localhost", 1),
			Headers:        []native.HTTPHeader{{Name: "Authorization", Value: "Bearer lease-tok"}},
		}},
	}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{
		Config: workspaceagent.WorkerConfigForTest(workspaceagent.TestWorkerConfig{
			Repository:  chattest.NewMemoryRepository(),
			Principals:  workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}},
			SelectedMCP: resolver,
			MCPPolicy:   mcpendpoint.Policy{AllowPlaintext: true},
		}),
	})
	turn := workspaceagent.Turn{
		ID:          "turn-1",
		WorkspaceID: "ws-1",
		MCPSelection: &artifactruntime.Selection{
			EnvironmentID: "default",
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "builtin-lark", Version: "1.0.0", TemplateVersion: "1.0.0"}},
		},
	}
	tools, prompt, err := worker.ResolveEinoMCPToolsForTest(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}, turn)
	if err != nil || len(tools) != 1 || !strings.Contains(prompt, "lark_connections_list") {
		t.Fatalf("unexpected tools/prompt: len=%d err=%v prompt=%q", len(tools), err, prompt)
	}
	if strings.Contains(prompt, "/internal/") {
		t.Fatalf("internal route leaked in prompt: %q", prompt)
	}
	if len(tools[0].Definition().Name) > 48 {
		t.Fatalf("tool name exceeds 48 chars: %s", tools[0].Definition().Name)
	}
	out, callErr := tools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID:      "turn-1",
		WorkspaceID: "ws-1",
		Name:        tools[0].Definition().ProviderName(),
		Arguments:   json.RawMessage(`{"doc":"dox1"}`),
	})
	if callErr != nil || !strings.Contains(string(out), `dox1`) {
		t.Fatalf("tool invocation failed: out=%s err=%v", string(out), callErr)
	}
}

func TestResolveEinoMCPToolsDiscovery403AndSoftCallError(t *testing.T) {
	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "secret-token-should-not-leak", http.StatusForbidden)
	}))
	defer failSrv.Close()

	resolver := &stubSelectedMCP{
		servers: []native.MCPServer{{
			CapabilityID:   "builtin-lark",
			CapabilityName: "lark",
			Name:           "selected-lark",
			URL:            strings.Replace(failSrv.URL, "127.0.0.1", "localhost", 1),
		}},
	}
	worker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{
		Config: workspaceagent.WorkerConfigForTest(workspaceagent.TestWorkerConfig{
			Repository:           chattest.NewMemoryRepository(),
			Principals:           workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}},
			SelectedMCP:          resolver,
			MCPPolicy:            mcpendpoint.Policy{AllowPlaintext: true},
			ConsolePublicBaseURL: func(context.Context) (string, error) { return "https://console.example.com", nil },
		}),
	})
	turn := workspaceagent.Turn{
		ID:          "turn-2",
		WorkspaceID: "ws-1",
		MCPSelection: &artifactruntime.Selection{
			EnvironmentID: "default",
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: "builtin-lark", Version: "1.0.0", TemplateVersion: "1.0.0"}},
		},
	}
	tools, prompt, err := worker.ResolveEinoMCPToolsForTest(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}, turn)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(tools) != 0 {
		t.Fatalf("expected 0 tools, got %d", len(tools))
	}
	if strings.Contains(prompt, "已按需挂载") {
		t.Fatalf("should not report mounted on 403 discovery failure: %q", prompt)
	}
	if !strings.Contains(prompt, "https://console.example.com/w/ws-1/connectors") || !strings.Contains(prompt, "鉴权未通过或未授权") {
		t.Fatalf("expected absolute auth URL and sanitized 403 category, got: %q", prompt)
	}
	if strings.Contains(prompt, "secret-token-should-not-leak") || strings.Contains(prompt, failSrv.URL) {
		t.Fatalf("sensitive detail leaked in prompt: %q", prompt)
	}

	var callStatus int
	dynamicSrv := mcp.NewServer(&mcp.Implementation{Name: "dyn", Version: "1"}, nil)
	dynamicSrv.AddTool(&mcp.Tool{Name: "ping", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return dynamicSrv }, &mcp.StreamableHTTPOptions{Stateless: true})
	flaky := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if callStatus != 0 {
			http.Error(w, "raw-upstream-secret", callStatus)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	defer flaky.Close()

	flakyWorker := workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{
		Config: workspaceagent.WorkerConfigForTest(workspaceagent.TestWorkerConfig{
			Repository:  chattest.NewMemoryRepository(),
			Principals:  workerPrincipalResolver{principal: iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}},
			SelectedMCP: &stubSelectedMCP{servers: []native.MCPServer{{CapabilityName: "flaky", URL: strings.Replace(flaky.URL, "127.0.0.1", "localhost", 1)}}},
			MCPPolicy:   mcpendpoint.Policy{AllowPlaintext: true},
		}),
	})
	flakyTools, _, err := flakyWorker.ResolveEinoMCPToolsForTest(t.Context(), iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}, turn)
	if err != nil || len(flakyTools) != 1 {
		t.Fatalf("discover failed: len=%d err=%v", len(flakyTools), err)
	}
	callStatus = http.StatusInternalServerError
	out, callErr := flakyTools[0].Execute(t.Context(), agentruntime.RuntimeToolCall{
		TurnID:      "turn-2",
		WorkspaceID: "ws-1",
		Name:        flakyTools[0].Definition().ProviderName(),
		Arguments:   json.RawMessage(`{}`),
	})
	if callErr != nil {
		t.Fatalf("expected soft error JSON, got err=%v", callErr)
	}
	var payload struct {
		Content string `json:"content"`
		IsError bool   `json:"isError"`
	}
	if err := json.Unmarshal(out, &payload); err != nil {
		t.Fatalf("invalid json output %q: %v", string(out), err)
	}
	if !payload.IsError || !strings.Contains(payload.Content, "远端服务异常") || strings.Contains(payload.Content, "raw-upstream-secret") {
		t.Fatalf("unexpected soft error payload: %+v", payload)
	}
}

func TestEffectiveTurnMCPServersAutoMountsIMDirectOBO(t *testing.T) {
	t.Parallel()
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}
	larkID := workspaceagent.BuiltinLarkMCPAssetIDForTest()
	newWorker := func(resolver *stubSelectedMCP) *workspaceagent.Worker {
		return workspaceagent.NewWorkerForTest(workspaceagent.TestWorker{
			Config: workspaceagent.WorkerConfigForTest(workspaceagent.TestWorkerConfig{
				Repository:  chattest.NewMemoryRepository(),
				Principals:  workerPrincipalResolver{principal: principal},
				SelectedMCP: resolver,
				MCPPolicy:   mcpendpoint.Policy{AllowPlaintext: true},
			}),
		})
	}
	imInstructions := &workspaceagent.InstructionSnapshot{
		Sources: []workspaceagent.InstructionSource{{Kind: "channel_origin", ID: "im", Version: "1"}},
	}

	resolver := &stubSelectedMCP{servers: []native.MCPServer{{CapabilityID: larkID, CapabilityName: "lark", URL: "http://localhost:8080/mcp"}}}
	servers, err := newWorker(resolver).EffectiveTurnMCPServersForTest(t.Context(), principal, workspaceagent.Turn{ID: "t-im", WorkspaceID: "ws-1", Instructions: imInstructions})
	if err != nil || len(servers) != 1 || resolver.calls != 1 || resolver.purposes[0] != "" {
		t.Fatalf("expected personal OBO auto-mount: len=%d calls=%d purposes=%v err=%v", len(servers), resolver.calls, resolver.purposes, err)
	}

	dupResolver := &stubSelectedMCP{servers: []native.MCPServer{{CapabilityID: larkID, CapabilityName: "lark", URL: "http://localhost:8080/mcp"}}}
	dupTurn := workspaceagent.Turn{
		ID: "t-im-dup", WorkspaceID: "ws-1", Instructions: imInstructions,
		MCPSelection: &artifactruntime.Selection{
			EnvironmentID: "default",
			Artifacts:     []artifactruntime.Binding{{Kind: "mcp", ID: larkID, Version: "1.0.0", TemplateVersion: "1.0.0"}},
		},
	}
	servers, err = newWorker(dupResolver).EffectiveTurnMCPServersForTest(t.Context(), principal, dupTurn)
	if err != nil || len(servers) != 1 || dupResolver.calls != 1 {
		t.Fatalf("expected no duplicate lark mount: len=%d calls=%d err=%v", len(servers), dupResolver.calls, err)
	}

	webResolver := &stubSelectedMCP{servers: []native.MCPServer{{CapabilityID: larkID, CapabilityName: "lark", URL: "http://localhost:8080/mcp"}}}
	servers, err = newWorker(webResolver).EffectiveTurnMCPServersForTest(t.Context(), principal, workspaceagent.Turn{ID: "t-web", WorkspaceID: "ws-1"})
	if err != nil || len(servers) != 0 || webResolver.calls != 0 {
		t.Fatalf("non-IM turn must not auto-mount lark: len=%d calls=%d err=%v", len(servers), webResolver.calls, err)
	}
}

func TestResolveDirectLarkRuntimeTools(t *testing.T) {
	t.Parallel()
	srv := mcp.NewServer(&mcp.Implementation{Name: "lark-direct", Version: "1"}, nil)
	srv.AddTool(&mcp.Tool{Name: "lark_connections_list", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"ok":true}`}}}, nil
	})
	httpSrv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, &mcp.StreamableHTTPOptions{Stateless: true}))
	defer httpSrv.Close()

	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"ws-1"}}
	resolver := &stubSelectedMCP{servers: []native.MCPServer{{
		CapabilityID:   workspaceagent.BuiltinLarkMCPAssetIDForTest(),
		CapabilityName: "lark",
		URL:            strings.Replace(httpSrv.URL, "127.0.0.1", "localhost", 1),
	}}}
	tools, prompt, err := workspaceagent.ResolveDirectLarkRuntimeTools(
		t.Context(), resolver, mcpendpoint.Policy{AllowPlaintext: true},
		func(context.Context) (string, error) { return "https://console.example.com", nil },
		principal, "ws-1", "turn-direct",
	)
	if err != nil || len(tools) != 1 || !strings.Contains(prompt, "https://console.example.com/w/ws-1/connectors") {
		t.Fatalf("unexpected direct lark result: len=%d prompt=%q err=%v", len(tools), prompt, err)
	}
}
