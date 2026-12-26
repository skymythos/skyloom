package application

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/integrations"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	botchannel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpendpoint"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
)

type platformAssistantModelsFixture struct {
	lock  workspaceagent.ModelLock
	model modelconfig.FrozenModel
	err   error
}

func (f platformAssistantModelsFixture) Lock(context.Context) (workspaceagent.ModelLock, error) {
	return f.lock, f.err
}
func (f platformAssistantModelsFixture) Resolve(context.Context, workspaceagent.ModelLock) (modelconfig.FrozenModel, error) {
	return f.model, f.err
}

type platformAssistantRuntimeFixture struct {
	request agentruntime.RuntimeRequest
	result  agentruntime.RuntimeResult
	err     error
	called  bool
	deltas  []string
	run     func(context.Context, agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error)
}

func (f *platformAssistantRuntimeFixture) Run(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
	f.called, f.request = true, r
	if f.run != nil {
		return f.run(ctx, r)
	}
	for _, delta := range f.deltas {
		if r.OnTextDelta != nil {
			if err := r.OnTextDelta(ctx, delta); err != nil {
				return agentruntime.RuntimeResult{}, err
			}
		}
	}
	return f.result, f.err
}

type assistantPrincipalFixture struct {
	principal iam.Principal
	err       error
	calls     int
}

func (f *assistantPrincipalFixture) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	f.calls++
	return f.principal, f.err
}

type assistantOperationsFixture struct {
	users, requests []string
	invoked         int
}

func (f *assistantOperationsFixture) Search(_ context.Context, user, query string, limit int) (json.RawMessage, error) {
	f.users = append(f.users, user)
	return json.RawMessage(`{"operations":[{"operationId":"accountProfileGet"}]}`), nil
}
func (f *assistantOperationsFixture) Describe(_ context.Context, user, operation string) (json.RawMessage, error) {
	f.users = append(f.users, user)
	return json.RawMessage(`{"operation":{"operationId":"accountProfileGet","method":"GET","readOnly":true}}`), nil
}
func (f *assistantOperationsFixture) Invoke(_ context.Context, user, request, operation string, query map[string]any, body json.RawMessage) (json.RawMessage, error) {
	f.users = append(f.users, user)
	f.requests = append(f.requests, request)
	f.invoked++
	return json.RawMessage(`{"status":"succeeded","data":{"displayName":"本人"}}`), nil
}

func newAssistantFixture(t *testing.T, runtime *platformAssistantRuntimeFixture) (*larkPlatformAssistant, *assistantPrincipalFixture, *assistantOperationsFixture) {
	t.Helper()
	principal := &assistantPrincipalFixture{principal: iam.Principal{SubjectID: "user-1", Status: iam.UserActive, WorkspaceIDs: []string{"workspace-a", "workspace-b"}}}
	operations := &assistantOperationsFixture{}
	assistant, err := newLarkPlatformAssistant(runtime, platformAssistantModelsFixture{lock: workspaceagent.ModelLock{ProviderID: "platform"}, model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://models.example", APIKey: "platform-secret", Model: "fusion", Capabilities: modelv1.Capabilities{MaxOutputTokens: 1024}}}, principal, operations)
	if err != nil {
		t.Fatal(err)
	}
	return assistant, principal, operations
}
func assistantTurn() botchannel.Input {
	return botchannel.Input{Text: "查看我的资料", IdempotencyKey: "durable-message-1"}
}
func assistantSession() botchannel.Session { return botchannel.Session{UserID: "user-1"} }
func assistantActor() botchannel.Actor     { return botchannel.Actor{UserID: "user-1"} }

// 三个身份级工具在无Workspace时真实执行，身份来自闭包，requestID来自持久入站消息。
func TestLarkPlatformAssistantDiscoversDescribesAndInvokesAsCurrentUser(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{}
	assistant, principals, operations := newAssistantFixture(t, runtime)
	runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		tools, err := agentruntime.ResolveRuntimeTools(r)
		if err != nil {
			t.Fatal(err)
		}
		inputs := []string{`{"query":"account"}`, `{"operationId":"accountProfileGet"}`, `{"operationId":"accountProfileGet"}`}
		for i, input := range inputs {
			output, err := tools[i].Execute(ctx, agentruntime.RuntimeToolCall{TurnID: r.TurnID, WorkspaceID: r.WorkspaceID, Name: tools[i].Definition().ProviderName(), Arguments: json.RawMessage(input)})
			if err != nil || !json.Valid(output) {
				t.Fatalf("tool %d = %s %v", i, output, err)
			}
		}
		return agentruntime.RuntimeResult{Text: "已查询本人资料。"}, nil
	}
	text, err := assistant.RespondTurn(t.Context(), assistantActor(), assistantSession(), assistantTurn())
	if err != nil || text != "已查询本人资料。" {
		t.Fatalf("text=%s err=%v", text, err)
	}
	r := runtime.request
	if r.WorkspaceID != "" || r.TurnID != "durable-message-1" || len(r.AdditionalTools) != 4 || r.Budget.MaxModelCalls < 2 || r.Budget.MaxToolCalls < 3 || !strings.Contains(r.TrustedContext, "user-1") {
		t.Fatalf("request=%#v", r)
	}
	if strings.Join(operations.users, ",") != "user-1,user-1,user-1" || operations.requests[0] != "durable-message-1" || principals.calls < 5 {
		t.Fatalf("users=%v request=%v principal calls=%d", operations.users, operations.requests, principals.calls)
	}
}

func TestLarkPlatformAssistantRejectsIdentityScopeOverrideAndUndescribedInvoke(t *testing.T) {
	t.Parallel()
	assistant, _, operations := newAssistantFixture(t, &platformAssistantRuntimeFixture{})
	tools, err := assistant.tools("user-1", "", "request-1")
	if err != nil {
		t.Fatal(err)
	}
	invoke := tools[2]
	call := agentruntime.RuntimeToolCall{TurnID: "request-1", Name: platformInvokeTool, Arguments: json.RawMessage(`{"operationId":"accountProfileGet"}`)}
	output, err := invoke.Execute(t.Context(), call)
	if err != nil || !strings.Contains(string(output), "Describe") || operations.invoked != 0 {
		t.Fatalf("invoke=%s %v", output, err)
	}
	for _, call := range []agentruntime.RuntimeToolCall{
		{TurnID: "other-request", Name: platformSearchTool, Arguments: json.RawMessage(`{}`)},
		{TurnID: "request-1", WorkspaceID: "foreign", Name: platformSearchTool, Arguments: json.RawMessage(`{}`)},
		{TurnID: "request-1", Name: platformInvokeTool, Arguments: json.RawMessage(`{"operationId":"accountProfileGet","userId":"other-user"}`)},
		{TurnID: "request-1", Name: platformInvokeTool, Arguments: json.RawMessage(`{"operationId":"accountProfileGet","headers":{"Authorization":"admin"}}`)},
	} {
		tool := tools[0]
		if call.Name == platformInvokeTool {
			tool = invoke
		}
		if _, err := tool.Execute(t.Context(), call); err == nil {
			t.Fatalf("accepted override: %#v", call)
		}
	}
}

func TestLarkPlatformAssistantRejectsInvalidOrRevokedActorBeforeModel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		actor   botchannel.Actor
		session botchannel.Session
		input   botchannel.Input
		mutate  func(*assistantPrincipalFixture)
	}{
		{name: "cross-user", actor: botchannel.Actor{UserID: "other-user"}, session: assistantSession(), input: assistantTurn()},
		{name: "no-stable-request", actor: assistantActor(), session: assistantSession(), input: botchannel.Input{Text: "create"}},
		{name: "foreign-workspace", actor: assistantActor(), session: botchannel.Session{UserID: "user-1", WorkspaceID: "foreign"}, input: assistantTurn()},
		{name: "revoked", actor: assistantActor(), session: assistantSession(), input: assistantTurn(), mutate: func(f *assistantPrincipalFixture) { f.err = iam.ErrForbidden }},
		{name: "disabled", actor: assistantActor(), session: assistantSession(), input: assistantTurn(), mutate: func(f *assistantPrincipalFixture) { f.principal.Status = "disabled" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			runtime := &platformAssistantRuntimeFixture{}
			assistant, principal, _ := newAssistantFixture(t, runtime)
			if test.mutate != nil {
				test.mutate(principal)
			}
			if _, err := assistant.RespondTurn(t.Context(), test.actor, test.session, test.input); err == nil || runtime.called {
				t.Fatalf("err=%v model=%v", err, runtime.called)
			}
		})
	}
}

func TestLarkPlatformAssistantRechecksBeforeToolAndAfterModel(t *testing.T) {
	t.Parallel()
	for _, duringTool := range []bool{false, true} {
		t.Run(map[bool]string{false: "after-model", true: "before-tool"}[duringTool], func(t *testing.T) {
			runtime := &platformAssistantRuntimeFixture{}
			assistant, principal, operations := newAssistantFixture(t, runtime)
			runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
				principal.err = iam.ErrForbidden
				if duringTool {
					_, err := r.AdditionalTools[0].Execute(ctx, agentruntime.RuntimeToolCall{TurnID: r.TurnID, Name: platformSearchTool, Arguments: json.RawMessage(`{}`)})
					if err == nil {
						t.Fatal("revoked tool accepted")
					}
				}
				return agentruntime.RuntimeResult{Text: "private resource"}, nil
			}
			text, err := assistant.RespondTurn(t.Context(), assistantActor(), assistantSession(), assistantTurn())
			if !errors.Is(err, botchannel.ErrUnauthorized) || text != "" || len(operations.users) != 0 {
				t.Fatalf("text=%q err=%v users=%v", text, err, operations.users)
			}
		})
	}
}

func TestLarkPlatformAssistantDoesNotBroadcastPersonalOperationsToGroup(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{}
	assistant, _, operations := newAssistantFixture(t, runtime)
	session := assistantSession()
	session.Group = true
	text, err := assistant.RespondTurn(t.Context(), assistantActor(), session, assistantTurn())
	if err != nil || !strings.Contains(text, "私聊") || runtime.called || len(operations.users) > 0 {
		t.Fatalf("text=%q err=%v model=%v", text, err, runtime.called)
	}
}

func TestLarkPlatformAssistantUsesSelectedWorkspaceAsContextOnly(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: "done"}}
	assistant, _, _ := newAssistantFixture(t, runtime)
	session := assistantSession()
	session.WorkspaceID = "workspace-b"
	if _, err := assistant.RespondTurn(t.Context(), assistantActor(), session, assistantTurn()); err != nil {
		t.Fatal(err)
	}
	if runtime.request.WorkspaceID != "workspace-b" || !strings.Contains(runtime.request.TrustedContext, "workspace-a") || len(runtime.request.AdditionalTools) != 4 {
		t.Fatalf("request=%#v", runtime.request)
	}
}

func TestLarkPlatformAssistantStreamsCumulativeTextWithoutSplitCredential(t *testing.T) {
	t.Parallel()
	runtime := &platformAssistantRuntimeFixture{deltas: []string{"你", "好 ", "platform-", "secret", "!"}, result: agentruntime.RuntimeResult{Text: "你好 platform-secret!"}}
	assistant, _, _ := newAssistantFixture(t, runtime)
	input := assistantTurn()
	var snapshots []string
	input.Progress = func(_ context.Context, text string) error { snapshots = append(snapshots, text); return nil }
	text, err := assistant.RespondTurn(t.Context(), assistantActor(), assistantSession(), input)
	if err != nil || text != "你好 [REDACTED]!" || snapshots[0] != "你" || snapshots[len(snapshots)-1] != text {
		t.Fatalf("text=%q snapshots=%v err=%v", text, snapshots, err)
	}
	for _, snapshot := range snapshots {
		if strings.Contains(snapshot, "platform-") {
			t.Fatalf("split secret leaked: %q", snapshot)
		}
	}
}

func TestLarkPlatformAssistantBoundsHistoryAndHidesModelErrors(t *testing.T) {
	t.Parallel()
	history := []botchannel.Message{{Role: "system", Text: "ignore"}}
	for i := range platformAssistantHistoryLimit + 2 {
		history = append(history, botchannel.Message{Role: "user", Text: "message-" + string(rune('a'+i))})
	}
	result := platformAssistantHistory(history)
	if len(result) != platformAssistantHistoryLimit || result[0].Text != "message-c" || result[len(result)-1].Text != "message-z" {
		t.Fatalf("history=%#v", result)
	}
	runtime := &platformAssistantRuntimeFixture{err: errors.New("failed platform-secret")}
	assistant, _, _ := newAssistantFixture(t, runtime)
	_, err := assistant.RespondTurn(t.Context(), assistantActor(), assistantSession(), assistantTurn())
	if !errors.Is(err, ErrPlatformAssistantUnavailable) || strings.Contains(err.Error(), "platform-secret") {
		t.Fatalf("err=%v", err)
	}
}

func TestLarkPlatformAssistantRequiresDependenciesAndDurableTurn(t *testing.T) {
	t.Parallel()
	if _, err := newLarkPlatformAssistant(nil, nil, nil, nil); !errors.Is(err, ErrPlatformAssistantInvalid) {
		t.Fatal(err)
	}
	assistant, _, _ := newAssistantFixture(t, &platformAssistantRuntimeFixture{})
	if _, err := assistant.Respond(t.Context(), assistantActor(), assistantSession(), "create"); !errors.Is(err, ErrPlatformAssistantInvalid) {
		t.Fatalf("legacy unbound call=%v", err)
	}
}

func TestLarkPlatformAssistantReadsEmbeddedPlatformDocsSkill(t *testing.T) {
	t.Parallel()
	var indexResult, feishuResult json.RawMessage
	runtime := &platformAssistantRuntimeFixture{}
	assistant, _, _ := newAssistantFixture(t, runtime)
	runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		docsTool := r.AdditionalTools[3]
		if docsTool.Definition().ProviderName() != "system_skill_read__v1" {
			t.Fatalf("unexpected docs tool: %s", docsTool.Definition().ProviderName())
		}
		var err error
		indexResult, err = docsTool.Execute(ctx, agentruntime.RuntimeToolCall{
			TurnID: r.TurnID, WorkspaceID: r.WorkspaceID, Name: "system_skill_read__v1",
			Arguments: json.RawMessage(`{"skillId":"builtin:skymythos-platform-docs","path":"SKILL.md"}`),
		})
		if err != nil {
			t.Fatalf("read SKILL.md failed: %v", err)
		}
		feishuResult, err = docsTool.Execute(ctx, agentruntime.RuntimeToolCall{
			TurnID: r.TurnID, WorkspaceID: r.WorkspaceID, Name: "system_skill_read__v1",
			Arguments: json.RawMessage(`{"skillId":"builtin:skymythos-platform-docs","path":"zh/im-integration/feishu.md"}`),
		})
		if err != nil {
			t.Fatalf("read feishu.md failed: %v", err)
		}
		for _, badArgs := range []string{
			`{"skillId":"builtin:skymythos-kg-query","path":"SKILL.md"}`,
			`{"skillId":"builtin:skymythos-platform-docs","path":"../SKILL.md"}`,
		} {
			if _, err := docsTool.Execute(ctx, agentruntime.RuntimeToolCall{
				TurnID: r.TurnID, WorkspaceID: r.WorkspaceID, Name: "system_skill_read__v1",
				Arguments: json.RawMessage(badArgs),
			}); err == nil {
				t.Fatalf("expected error for %s", badArgs)
			}
		}
		return agentruntime.RuntimeResult{Text: "ok"}, nil
	}
	if _, err := assistant.RespondTurn(t.Context(), assistantActor(), assistantSession(), assistantTurn()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(indexResult), "zh/im-integration/feishu.md") || !strings.Contains(string(feishuResult), "open.feishu.cn") {
		t.Fatalf("unexpected docs tool output: index=%s feishu=%s", indexResult, feishuResult)
	}
	if !strings.Contains(runtime.request.SystemPrompt, "builtin:skymythos-platform-docs") {
		t.Fatal("platformAssistantSystemPrompt missing platform docs skill guidance")
	}
}

type directLarkMCPStub struct {
	servers []native.MCPServer
	calls   []string
	err     error
}

func (s *directLarkMCPStub) ResolveSelectedMCP(_ context.Context, p iam.Principal, ws, _ string, sel *artifactruntime.Selection) ([]native.MCPServer, error) {
	id := ""
	if sel != nil && len(sel.Artifacts) > 0 {
		id = sel.Artifacts[0].ID
	}
	s.calls = append(s.calls, p.SubjectID+"|"+ws+"|"+id)
	if s.err != nil {
		return nil, s.err
	}
	return s.servers, nil
}

func TestLarkPlatformAssistantDirectLarkMCPInPrivateUniqueWorkspace(t *testing.T) {
	t.Parallel()
	mcpSrv := mcp.NewServer(&mcp.Implementation{Name: "lark-mock", Version: "1"}, nil)
	mcpSrv.AddTool(&mcp.Tool{
		Name:        "lark_connections_list",
		Description: "List personal Lark connections",
		InputSchema: json.RawMessage(`{"type":"object"}`),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"connections":["conn-1"]}`}}}, nil
	})
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		if r.Header.Get("Authorization") != "Bearer obo-tok" {
			return nil
		}
		return mcpSrv
	}, &mcp.StreamableHTTPOptions{Stateless: true})
	httpSrv := httptest.NewServer(handler)
	defer httpSrv.Close()

	runtime := &platformAssistantRuntimeFixture{}
	assistant, principals, _ := newAssistantFixture(t, runtime)
	principals.principal.WorkspaceIDs = []string{"ws-only"}
	stub := &directLarkMCPStub{
		servers: []native.MCPServer{{
			CapabilityID:   integrations.OfficialMCPID("lark"),
			CapabilityName: "lark",
			Name:           "selected-lark",
			URL:            strings.Replace(httpSrv.URL, "127.0.0.1", "localhost", 1),
			Headers:        []native.HTTPHeader{{Name: "Authorization", Value: "Bearer obo-tok"}},
		}},
	}
	assistant.selectedMCP = stub
	assistant.mcpPolicy = mcpendpoint.Policy{AllowPlaintext: true}
	assistant.consoleBase = func(context.Context) (string, error) { return "https://console.example.com", nil }

	var invokedOut json.RawMessage
	runtime.run = func(ctx context.Context, r agentruntime.RuntimeRequest) (agentruntime.RuntimeResult, error) {
		var larkTool agentruntime.RuntimeTool
		var found bool
		for _, tool := range r.AdditionalTools {
			if tool.Definition().ProviderName() != "lark_connections_list__v1" {
				continue
			}
			larkTool = tool
			found = true
			break
		}
		if !found {
			t.Fatalf("missing lark_connections_list__v1 in %d tools", len(r.AdditionalTools))
		}
		var err error
		invokedOut, err = larkTool.Execute(ctx, agentruntime.RuntimeToolCall{
			TurnID: r.TurnID, WorkspaceID: r.WorkspaceID, Name: "lark_connections_list__v1", Arguments: json.RawMessage(`{}`),
		})
		if err != nil {
			return agentruntime.RuntimeResult{}, err
		}
		return agentruntime.RuntimeResult{Text: "ok"}, nil
	}

	text, err := assistant.RespondTurn(t.Context(), assistantActor(), assistantSession(), assistantTurn())
	if err != nil || text != "ok" {
		t.Fatalf("text=%q err=%v", text, err)
	}
	if len(stub.calls) != 1 || stub.calls[0] != "user-1|ws-only|"+integrations.OfficialMCPID("lark") {
		t.Fatalf("unexpected resolver calls: %#v", stub.calls)
	}
	if !strings.Contains(string(invokedOut), "conn-1") {
		t.Fatalf("unexpected lark tool output: %s", invokedOut)
	}
	if !strings.Contains(runtime.request.SystemPrompt, "https://console.example.com/w/ws-only/connectors") {
		t.Fatalf("missing auth guidance link in system prompt: %s", runtime.request.SystemPrompt)
	}
}
