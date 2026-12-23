package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestRuntimeToolBindsConversationWorkspaceAndRejectsModelOverride(t *testing.T) {
	var received RuntimeToolCall
	tools, err := buildRuntimeTools([]RuntimeToolDefinition{{
		Kind: RuntimeToolQuery, Name: "development_environments_list", Version: "v1",
		Description:  "List the current user's development environments in the bound Workspace.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, RuntimeToolExecutorFunc(func(_ context.Context, call RuntimeToolCall) (json.RawMessage, error) {
		received = call
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(tools[0].Definition().InputSchema), "workspaceId") {
		t.Fatalf("model-visible schema exposes workspaceId: %s", tools[0].Definition().InputSchema)
	}

	if _, err = tools[0].Execute(t.Context(), RuntimeToolCall{TurnID: "turn-1", WorkspaceID: "workspace-a", Name: "development_environments_list__v1", Arguments: json.RawMessage(`{}`)}); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	var arguments map[string]any
	if json.Unmarshal(received.Arguments, &arguments) != nil || arguments["workspaceId"] != "workspace-a" {
		t.Fatalf("bound arguments = %s", received.Arguments)
	}

	_, err = tools[0].Execute(t.Context(), RuntimeToolCall{TurnID: "turn-1", WorkspaceID: "workspace-a", Name: "development_environments_list__v1", Arguments: json.RawMessage(`{"workspaceId":"workspace-b"}`)})
	if !errors.Is(err, ErrRuntimeToolInvocation) {
		t.Fatalf("workspace override error = %v, want ErrRuntimeToolInvocation", err)
	}
}

func TestRuntimeToolRejectsPlatformBoundIdentityInModelSchema(t *testing.T) {
	_, err := buildRuntimeTools([]RuntimeToolDefinition{{
		Kind: RuntimeToolQuery, Name: "workspace_tasks", Version: "v1", Description: "List tasks.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"workspaceId":{"type":"string"}}}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
		Timeout: time.Second, MaxOutputBytes: 1024,
	}}, RuntimeToolExecutorFunc(func(context.Context, RuntimeToolCall) (json.RawMessage, error) { return json.RawMessage(`{}`), nil }))
	if !errors.Is(err, ErrInvalidRuntimeTool) {
		t.Fatalf("buildRuntimeTools() error = %v, want ErrInvalidRuntimeTool", err)
	}
}
