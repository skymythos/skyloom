package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestIdentityRuntimeToolExecutesWithoutWorkspaceBinding(t *testing.T) {
	var received RuntimeToolCall
	tools, err := NewRuntimeTools([]RuntimeToolDefinition{{
		Kind: RuntimeToolQuery, Scope: RuntimeToolScopeIdentity, Name: "my_environments", Version: "v1",
		Description:  "List the current user's development environments.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["count"],"properties":{"count":{"type":"integer"}},"additionalProperties":false}`),
		Timeout:      time.Second, MaxOutputBytes: 1024,
	}}, RuntimeToolExecutorFunc(func(_ context.Context, call RuntimeToolCall) (json.RawMessage, error) {
		received = call
		return json.RawMessage(`{"count":2}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	output, err := tools[0].Execute(t.Context(), RuntimeToolCall{
		TurnID: "turn-1", Name: "my_environments__v1", Arguments: json.RawMessage(`{}`),
	})
	if err != nil || string(output) != `{"count":2}` {
		t.Fatalf("Execute() = %s, %v", output, err)
	}
	if received.WorkspaceID != "" || string(received.Arguments) != `{}` {
		t.Fatalf("identity call received injected identity: %#v", received)
	}
}

func TestRuntimeToolsRejectUnknownScope(t *testing.T) {
	_, err := NewRuntimeTools([]RuntimeToolDefinition{{
		Kind: RuntimeToolQuery, Scope: RuntimeToolScope("tenant"), Name: "tenant_data", Version: "v1",
		Description: "Read tenant data.", InputSchema: json.RawMessage(`{"type":"object"}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, RuntimeToolExecutorFunc(func(context.Context, RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if !errors.Is(err, ErrInvalidRuntimeTool) {
		t.Fatalf("NewRuntimeTools() error = %v, want ErrInvalidRuntimeTool", err)
	}
}

func TestIdentityToolSchemaCannotExposeUserOverride(t *testing.T) {
	_, err := NewRuntimeTools([]RuntimeToolDefinition{{
		Kind: RuntimeToolQuery, Scope: RuntimeToolScopeIdentity, Name: "my_environments", Version: "v1",
		Description:  "List the current user's development environments.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{"userId":{"type":"string"}},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, RuntimeToolExecutorFunc(func(context.Context, RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if !errors.Is(err, ErrInvalidRuntimeTool) {
		t.Fatalf("NewRuntimeTools() error = %v, want ErrInvalidRuntimeTool", err)
	}
}

func TestLegacyWorkspaceToolStillRequiresAndBindsWorkspace(t *testing.T) {
	called := false
	tools, err := NewRuntimeTools([]RuntimeToolDefinition{{
		Kind: RuntimeToolQuery, Name: "workspace_tasks", Version: "v1", Description: "List tasks in the current Workspace.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, RuntimeToolExecutorFunc(func(_ context.Context, call RuntimeToolCall) (json.RawMessage, error) {
		called = true
		var arguments map[string]any
		if err := json.Unmarshal(call.Arguments, &arguments); err != nil || arguments["workspaceId"] != "workspace-1" {
			t.Errorf("bound arguments = %s, %v", call.Arguments, err)
		}
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	definition := tools[0].Definition()
	if definition.Scope != "" {
		t.Fatalf("legacy tool scope = %q, want empty", definition.Scope)
	}
	_, err = tools[0].Execute(t.Context(), RuntimeToolCall{TurnID: "turn-1", WorkspaceID: "workspace-1", Name: "workspace_tasks__v1", Arguments: json.RawMessage(`{}`)})
	if err != nil || !called {
		t.Fatalf("workspace Execute() error = %v, called = %t", err, called)
	}
	called = false
	_, err = tools[0].Execute(t.Context(), RuntimeToolCall{TurnID: "turn-1", Name: "workspace_tasks__v1", Arguments: json.RawMessage(`{}`)})
	if !errors.Is(err, ErrRuntimeToolInvocation) || called {
		t.Fatalf("empty-workspace Execute() error = %v, called = %t", err, called)
	}
}
