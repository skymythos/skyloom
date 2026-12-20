package platformmcp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
)

func TestSessionCallsAuthorizedRuntimeToolThroughMCPAndBindsWorkspace(t *testing.T) {
	var received agentruntime.RuntimeToolCall
	request := agentruntime.RuntimeRequest{
		TurnID: "turn-1", WorkspaceID: "workspace-a",
		ToolDefinitions: []agentruntime.RuntimeToolDefinition{{
			Kind: agentruntime.RuntimeToolQuery, Name: "development_environments_list", Version: "v1", Description: "List development environments.",
			InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
			OutputSchema: json.RawMessage(`{"type":"object","required":["count"],"properties":{"count":{"type":"integer"}},"additionalProperties":false}`),
			Timeout:      time.Second, MaxOutputBytes: 1024,
		}},
		ToolExecutor: agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			received = call
			return json.RawMessage(`{"count":1}`), nil
		}),
	}
	tools, err := agentruntime.ResolveRuntimeTools(request)
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSession(t.Context(), request.TurnID, request.WorkspaceID, tools)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	output, err := session.CallTool(t.Context(), "development_environments_list__v1", json.RawMessage(`{}`))
	if err != nil || string(output) != `{"count":1}` {
		t.Fatalf("CallTool() = %s, %v", output, err)
	}
	var arguments map[string]any
	if json.Unmarshal(received.Arguments, &arguments) != nil || received.TurnID != "turn-1" || received.WorkspaceID != "workspace-a" || arguments["workspaceId"] != "workspace-a" {
		t.Fatalf("received = %#v", received)
	}
}

func TestSessionAllowsIdentityToolWithoutWorkspaceAndDoesNotInjectIdentity(t *testing.T) {
	var received agentruntime.RuntimeToolCall
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolQuery, Scope: agentruntime.RuntimeToolScopeIdentity,
		Name: "my_environments", Version: "v1", Description: "List the current user's development environments.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object","required":["count"],"properties":{"count":{"type":"integer"}},"additionalProperties":false}`),
		Timeout:      time.Second, MaxOutputBytes: 1024,
	}}, agentruntime.RuntimeToolExecutorFunc(func(_ context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		received = call
		return json.RawMessage(`{"count":2}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSession(t.Context(), "turn-identity", "", tools)
	if err != nil {
		t.Fatalf("NewSession(identity, empty workspace) = %v", err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("session.Close() = %v", err)
		}
	})
	output, err := session.CallTool(t.Context(), "my_environments__v1", json.RawMessage(`{}`))
	if err != nil || string(output) != `{"count":2}` {
		t.Fatalf("CallTool() = %s, %v", output, err)
	}
	if received.TurnID != "turn-identity" || received.WorkspaceID != "" || string(received.Arguments) != `{}` {
		t.Fatalf("identity call received workspace or argument injection: %#v", received)
	}
}

func TestSessionRejectsWorkspaceToolWhenWorkspaceIsEmpty(t *testing.T) {
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolQuery, Scope: agentruntime.RuntimeToolScopeIdentity,
		Name: "my_environments", Version: "v1", Description: "List the current user's environments.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}, {
		Kind: agentruntime.RuntimeToolQuery, Name: "workspace_tasks", Version: "v1", Description: "List tasks.",
		InputSchema:  json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`),
		OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024,
	}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = NewSession(t.Context(), "turn-mixed", "", tools); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("NewSession(workspace tool, empty workspace) = %v, want ErrInvalidSession", err)
	}
}

func TestInteractionMetadataOnlyMarksBoundedLongWaits(t *testing.T) {
	ordinary := interactionMetadata(agentruntime.RuntimeToolDefinition{Timeout: time.Minute})
	if ordinary != nil {
		t.Fatalf("ordinary metadata = %#v", ordinary)
	}
	for _, kind := range []agentruntime.RuntimeInteraction{agentruntime.RuntimeInteractionUserQuestion, agentruntime.RuntimeInteractionDurableJob} {
		metadata := interactionMetadata(agentruntime.RuntimeToolDefinition{Timeout: time.Hour, Interaction: kind})
		interaction, ok := metadata["fusion.io/interaction"].(map[string]any)
		if !ok || interaction["kind"] != string(kind) || interaction["waitPolicy"] != "bounded" || interaction["timeoutSeconds"] != 3600 {
			t.Fatalf("interaction metadata (%s) = %#v", kind, metadata)
		}
	}
}

func TestSessionRejectsWorkspaceOverrideBeforePlatformExecutor(t *testing.T) {
	called := false
	request := agentruntime.RuntimeRequest{
		TurnID: "turn-1", WorkspaceID: "workspace-a",
		ToolDefinitions: []agentruntime.RuntimeToolDefinition{{Kind: agentruntime.RuntimeToolQuery, Name: "workspace_tasks", Version: "v1", Description: "List tasks.", InputSchema: json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`), Timeout: time.Second, MaxOutputBytes: 1024}},
		ToolExecutor: agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
			called = true
			return json.RawMessage(`{}`), nil
		}),
	}
	tools, _ := agentruntime.ResolveRuntimeTools(request)
	session, err := NewSession(t.Context(), request.TurnID, request.WorkspaceID, tools)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	_, err = session.CallTool(t.Context(), "workspace_tasks__v1", json.RawMessage(`{"workspaceId":"workspace-b"}`))
	if !errors.Is(err, ErrToolCall) || called {
		t.Fatalf("CallTool() error = %v, called = %t", err, called)
	}
}

func TestSessionEnforcesRuntimeToolOutputBoundaries(t *testing.T) {
	tests := []struct {
		name           string
		output         json.RawMessage
		maxOutputBytes int
		want           error
	}{
		{name: "maximum bytes", output: json.RawMessage(`{"count":12345}`), maxOutputBytes: 4, want: ErrToolOutputTooLarge},
		{name: "invalid json", output: json.RawMessage(`{"count":`), maxOutputBytes: 1024, want: ErrToolOutputInvalid},
		{name: "output schema", output: json.RawMessage(`{"count":"one"}`), maxOutputBytes: 1024, want: ErrToolOutputInvalid},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
				Kind: agentruntime.RuntimeToolQuery, Name: "bounded", Version: "v1", Description: "bounded",
				InputSchema:  json.RawMessage(`{"type":"object","additionalProperties":false}`),
				OutputSchema: json.RawMessage(`{"type":"object","required":["count"],"properties":{"count":{"type":"integer"}},"additionalProperties":false}`),
				Timeout:      time.Second, MaxOutputBytes: test.maxOutputBytes,
			}}, agentruntime.RuntimeToolExecutorFunc(func(context.Context, agentruntime.RuntimeToolCall) (json.RawMessage, error) {
				return test.output, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			session, err := NewSession(t.Context(), "turn", "workspace", tools)
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			if _, err = session.CallTool(t.Context(), "bounded__v1", json.RawMessage(`{}`)); !errors.Is(err, test.want) {
				t.Fatalf("CallTool() error = %v, want %v", err, test.want)
			}
		})
	}
}

func TestSessionCancelsRuntimeToolAtDefinitionTimeout(t *testing.T) {
	canceled := make(chan struct{})
	tools, err := agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{{
		Kind: agentruntime.RuntimeToolQuery, Name: "slow", Version: "v1", Description: "slow",
		InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
		Timeout: 20 * time.Millisecond, MaxOutputBytes: 1024,
	}}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, _ agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		<-ctx.Done()
		close(canceled)
		return nil, ctx.Err()
	}))
	if err != nil {
		t.Fatal(err)
	}
	session, err := NewSession(t.Context(), "turn", "workspace", tools)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if _, err = session.CallTool(t.Context(), "slow__v1", json.RawMessage(`{}`)); !errors.Is(err, ErrToolTimeout) {
		t.Fatalf("CallTool() error = %v, want %v", err, ErrToolTimeout)
	}
	select {
	case <-canceled:
	default:
		t.Fatal("runtime tool context was not canceled")
	}
}
