package workspaceagent_test

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type sessionAuthorizationBridge struct {
	tools  []agentruntime.RuntimeTool
	closed bool
}

func (b *sessionAuthorizationBridge) Open(_ context.Context, _ iam.Principal, _, _, _ string, tools []agentruntime.RuntimeTool) (native.MCPServer, func(), error) {
	b.tools = tools
	return native.MCPServer{URL: "https://example.test/mcp", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer token"}}}, func() { b.closed = true }, nil
}

func TestLocalSessionToolsAuthorizeCurrentPrincipalAndScope(t *testing.T) {
	f := newDiscoveryFixture(t)
	bridge := &sessionAuthorizationBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = bridge
	f.worker.ConfigPtrForTest().Repository = nil // 探针不得读取会话状态或写入事件。
	lifetime, cancel := context.WithCancel(t.Context())
	grant, closeGrant, err := f.worker.LocalSessionTools(lifetime, f.principal, f.run, f.accepted, native.SessionToolsVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGrant()
	if !native.ValidSessionTools(&grant) || !slices.Equal(grant.Tools, []string{native.SessionToolPresentUI, workspaceagent.NativeAskUserTool}) || len(bridge.tools) != 1 {
		t.Fatalf("invalid local grant: %+v", grant)
	}
	probe := bridge.tools[0]
	call := agentruntime.RuntimeToolCall{Name: native.SessionToolsAuthorizeToolName, TurnID: f.run.TurnID, WorkspaceID: f.run.WorkspaceID, Arguments: json.RawMessage(`{"toolName":"skymythos_ui_present__v1"}`)}
	if out, err := probe.Execute(t.Context(), call); err != nil || string(out) != `{"allowed":true}` {
		t.Fatalf("authorized probe: %s %v", out, err)
	}
	call.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"ask-1","phase":"acquire"}`)
	if _, err := probe.Execute(t.Context(), call); err != nil {
		t.Fatalf("authorized question probe: %v", err)
	}
	call.Arguments = json.RawMessage(`{"toolName":"skymythos_ask_user__v1","interactionId":"ask-1","phase":"release"}`)
	if _, err := probe.Execute(t.Context(), call); err != nil {
		t.Fatalf("question release: %v", err)
	}
	call.Arguments = json.RawMessage(`{"toolName":"skymythos_ui_present__v1"}`)
	for _, raw := range []string{`{"toolName":"system_skill_read__v1"}`, `{"toolName":"skymythos_ui_present__v1","extra":true}`, `{"toolName":"skymythos_ui_present__v1","workspaceId":"workspace-a"}`} {
		invalid := call
		invalid.Arguments = json.RawMessage(raw)
		if _, err := probe.Execute(t.Context(), invalid); err == nil {
			t.Fatalf("accepted invalid arguments %s", raw)
		}
	}
	for _, mutate := range []func(*agentruntime.RuntimeToolCall){
		func(c *agentruntime.RuntimeToolCall) { c.TurnID = "other" },
		func(c *agentruntime.RuntimeToolCall) { c.WorkspaceID = "other" },
	} {
		invalid := call
		mutate(&invalid)
		if _, err := probe.Execute(t.Context(), invalid); err == nil {
			t.Fatal("accepted foreign scope")
		}
	}
	f.principals.principal.WorkspaceIDs = nil
	if _, err := probe.Execute(t.Context(), call); err == nil {
		t.Fatal("revoked principal retained access")
	}
	f.principals.principal = f.principal
	cancel()
	if _, err := probe.Execute(t.Context(), call); err == nil {
		t.Fatal("expired grant retained access")
	}
}

func TestLocalSessionToolsSharedGroupFiltersSelectedSkills(t *testing.T) {
	ctx, f := newGroupDiscoveryFixture(t)
	bridge := &sessionAuthorizationBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = bridge
	f.accepted.Turn.Instructions.Sources = append(f.accepted.Turn.Instructions.Sources, api.InstructionSource{Kind: "selected_skill", ID: "private", Enabled: true})
	grant, closeGrant, err := f.worker.LocalSessionTools(ctx, f.principal, f.run, f.accepted, native.SessionToolsVersion)
	if err != nil {
		t.Fatal(err)
	}
	closeGrant()
	if slices.Contains(grant.Tools, native.SessionToolSkillRead) || !slices.Contains(grant.Tools, workspaceagent.NativeAskUserTool) || !bridge.closed {
		t.Fatal("private skill enabled or grant not closed")
	}
}

func TestLocalCapabilitiesMovesOnlyGrantedTools(t *testing.T) {
	f := newDiscoveryFixture(t)
	f.accepted.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "system_skill", ID: "skill", Enabled: true}}}
	_, _, closeOld, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	closeOld()
	old := toolNames(f.bridge.tools)
	if !slices.Contains(old, native.SessionToolPresentUI) || !slices.Contains(old, native.SessionToolSkillRead) || !slices.Contains(old, workspaceagent.NativeAskUserTool) {
		t.Fatalf("old runner missing tools: %v", old)
	}
	f.bridge.tools = nil
	f.run.SessionTools = &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{native.SessionToolPresentUI, native.SessionToolSkillRead, workspaceagent.NativeAskUserTool}, Authorization: native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: "https://example.test/mcp", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer token"}}}}
	installTestSessionGate(f)
	servers, _, closeNew, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	closeNew()
	for _, server := range servers {
		if server.Name == "skymythos-platform-interaction" {
			t.Fatal("migrated question retained remote endpoint")
		}
	}
	got := toolNames(f.bridge.tools)
	for _, name := range old {
		if slices.Contains(f.run.SessionTools.Tools, name) {
			if slices.Contains(got, name) {
				t.Fatalf("local tool still remote: %s", name)
			}
		} else if !slices.Contains(got, name) {
			t.Fatalf("unrelated tool removed: %s", name)
		}
	}
	f.run.SessionTools.Version = 99
	if _, _, _, err = f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted); err == nil {
		t.Fatal("accepted unknown grant version")
	}
}

func TestLocalCapabilitiesQuestionOnlyMigrationKeepsOtherTools(t *testing.T) {
	f := newDiscoveryFixture(t)
	f.accepted.Turn.Instructions = &api.InstructionSnapshot{Sources: []api.InstructionSource{{Kind: "system_skill", ID: "skill", Enabled: true}}}
	f.run.SessionTools = &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{workspaceagent.NativeAskUserTool}, Authorization: native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: "https://example.test/mcp", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer token"}}}}
	installTestSessionGate(f)
	servers, _, closeEndpoints, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeEndpoints()
	names := toolNames(f.bridge.tools)
	if slices.Contains(names, workspaceagent.NativeAskUserTool) || !slices.Contains(names, native.SessionToolPresentUI) || !slices.Contains(names, native.SessionToolSkillRead) {
		t.Fatalf("question-only migration changed unrelated tools: %v", names)
	}
	for _, server := range servers {
		if server.Name == "skymythos-platform-interaction" {
			t.Fatal("migrated question retained remote endpoint")
		}
	}
}

func TestLocalCapabilitiesAllLocalAllowsEmptyRemoteDirectory(t *testing.T) {
	f := newDiscoveryFixture(t)
	f.worker.ConfigPtrForTest().ProjectTools = nil
	f.run.SessionTools = &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{native.SessionToolPresentUI, workspaceagent.NativeAskUserTool}, Authorization: native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: "https://example.test/mcp", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer token"}}}}
	installTestSessionGate(f)
	servers, _, closeEndpoints, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	if len(servers) != 0 || closeEndpoints == nil {
		t.Fatalf("empty remote directory: %v", servers)
	}
	closeEndpoints()
}

func TestLocalCapabilitiesKeepsOtherQuestionInteractions(t *testing.T) {
	f := newDiscoveryFixture(t)
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolCommand, Name: "platform_operation_invoke", Version: "v1", Description: "Confirm operation",
		InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
		Timeout: time.Hour, MaxOutputBytes: 1024, Interaction: agentruntime.RuntimeInteractionUserQuestion,
	}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	operations := &nativeAssistantOperationFixture{tools: tools}
	f.worker.ConfigPtrForTest().AssistantOperations = operations
	f.accepted.Conversation.AgentBotID = "assistant"
	f.run.SessionTools = &native.SessionTools{Version: native.SessionToolsVersion, Tools: []string{workspaceagent.NativeAskUserTool}, Authorization: native.MCPServer{Name: native.SessionToolsAuthorizationServerName, URL: "https://example.test/mcp", Headers: []native.HTTPHeader{{Name: "Authorization", Value: "Bearer token"}}}}
	installTestSessionGate(f)
	servers, _, closeEndpoints, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatal(err)
	}
	defer closeEndpoints()
	if operations.ask != workspaceagent.NativeAskUserTool || !slices.Contains(toolNames(f.bridge.opened[0]), "platform_operation_invoke__v1") {
		t.Fatal("platform operation lost its question capability")
	}
	if len(servers) != 2 || servers[1].Name != "skymythos-platform-interaction" {
		t.Fatalf("missing platform interaction endpoint: %+v", servers)
	}
	seenNames := []string{native.SessionToolsServerName, "skymythos-user-question", "skymythos-project"}
	for _, server := range servers {
		if slices.Contains(seenNames, server.Name) {
			t.Fatalf("remote endpoint name collides with a local or previous endpoint: %q", server.Name)
		}
		seenNames = append(seenNames, server.Name)
	}
}

func toolNames(tools []agentruntime.RuntimeTool) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Definition().ProviderName())
	}
	return names
}

func installTestSessionGate(f *discoveryFixture) {
	f.worker.LocalInteractionsPtrForTest().Store(workspaceagent.LocalInteractionKey(f.principal.SubjectID, f.run), &workspaceagent.SessionInteractionGate{})
}

func TestBrowserSessionGrantIsLocalAndRechecksAuthorization(t *testing.T) {
	f := newDiscoveryFixture(t)
	bridge := &sessionAuthorizationBridge{}
	f.worker.ConfigPtrForTest().SessionCapabilities = bridge
	grant, closeGrant, err := f.worker.LocalSessionTools(t.Context(), f.principal, f.run, f.accepted, native.SessionToolsBrowserVersion)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGrant()
	if !slices.Contains(grant.Tools, native.SessionToolBrowser) || !native.ValidSessionTools(&grant) {
		t.Fatalf("invalid grant: %+v", grant)
	}
	call := agentruntime.RuntimeToolCall{Name: native.SessionToolsAuthorizeToolName, TurnID: f.run.TurnID, WorkspaceID: f.run.WorkspaceID, Arguments: json.RawMessage(`{"toolName":"skymythos_browser_use__v1"}`)}
	if _, err := bridge.tools[0].Execute(t.Context(), call); err != nil {
		t.Fatal(err)
	}
	f.principals.principal.WorkspaceIDs = nil
	if _, err := bridge.tools[0].Execute(t.Context(), call); err == nil {
		t.Fatal("revoked browser grant accepted")
	}
	f.principals.principal = f.principal
	f.run.SessionTools = &grant
	_, _, closeCapabilities, err := f.worker.LocalCapabilities(t.Context(), f.principal, f.run, f.accepted)
	if err != nil {
		t.Fatalf("local-only browser rejected: %v", err)
	}
	closeCapabilities()
}
