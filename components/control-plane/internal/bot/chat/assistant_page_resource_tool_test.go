package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type assistantPageQueryServiceFunc func(context.Context, identity.Principal, workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error)

func (query assistantPageQueryServiceFunc) QueryAssistantPageResource(ctx context.Context, principal identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
	return query(ctx, principal, request)
}

func TestAssistantPageResourceToolBindsWorkspaceOutsideModelInput(t *testing.T) {
	var received workspaceagent.AssistantPageResourceQueryRequest
	registration, err := workspaceagent.NewAssistantPageResourceQueryTool(assistantPageQueryServiceFunc(func(_ context.Context, _ identity.Principal, request workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
		received = request
		return workspaceagent.AssistantPageResourceDiagnostic{Outcome: "found", Kind: request.Kind, ID: request.ID, Title: "Task", Status: "running", NextSteps: []string{}}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(registration.Definition.InputSchema), "workspaceId") {
		t.Fatalf("model schema exposes workspaceId: %s", registration.Definition.InputSchema)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: workspaceagent.AssistantPageResourceToolName, Version: workspaceagent.AssistantPageResourceToolVersion})
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	tools, err := registry.ResolveForTurn(identity.WithPrincipal(t.Context(), principal), authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-a", WorkspaceID: "workspace-a"})
	if err != nil {
		t.Fatal(err)
	}
	runtimeTools, err := workspaceagent.ResolveTurnRuntimeTools(workspaceagent.TurnRuntimeTools{QueryTools: tools})
	if err != nil {
		t.Fatal(err)
	}
	output, err := runtimeTools[0].Execute(identity.WithPrincipal(t.Context(), principal), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: workspaceagent.AssistantPageResourceToolName + "__" + workspaceagent.AssistantPageResourceToolVersion, Arguments: json.RawMessage(`{"kind":"task","id":"task-a"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if received.WorkspaceID != "workspace-a" || received.Kind != "task" || received.ID != "task-a" {
		t.Fatalf("bound request = %#v", received)
	}
	if !runtimeTools[0].ValidateOutput(mustJSONValue(t, output)) {
		t.Fatalf("invalid output: %s", output)
	}

	_, err = runtimeTools[0].Execute(identity.WithPrincipal(t.Context(), principal), agentruntime.RuntimeToolCall{TurnID: "turn-a", WorkspaceID: "workspace-a", Name: workspaceagent.AssistantPageResourceToolName + "__" + workspaceagent.AssistantPageResourceToolVersion, Arguments: json.RawMessage(`{"kind":"task","id":"task-a","workspaceId":"workspace-b"}`)})
	if !errors.Is(err, agentruntime.ErrRuntimeToolInvocation) {
		t.Fatalf("workspace override error = %v", err)
	}
}

func TestAssistantPageResourceToolRejectsUnauthorizedWorkspace(t *testing.T) {
	registration, err := workspaceagent.NewAssistantPageResourceQueryTool(assistantPageQueryServiceFunc(func(context.Context, identity.Principal, workspaceagent.AssistantPageResourceQueryRequest) (workspaceagent.AssistantPageResourceDiagnostic, error) {
		t.Fatal("service must not be called")
		return workspaceagent.AssistantPageResourceDiagnostic{}, nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := workspaceagent.NewQueryToolRegistry(registration)
	if err != nil {
		t.Fatal(err)
	}
	authorizer, err := workspaceagent.NewWorkspaceQueryToolAuthorizer(workspaceagent.QueryToolRef{Name: workspaceagent.AssistantPageResourceToolName, Version: workspaceagent.AssistantPageResourceToolVersion})
	if err != nil {
		t.Fatal(err)
	}
	_, err = registry.ResolveForTurn(identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-b"}}), authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-a", WorkspaceID: "workspace-a"})
	if !errors.Is(err, workspaceagent.ErrQueryToolAuthorization) {
		t.Fatalf("ResolveForTurn() error = %v", err)
	}
}

func mustJSONValue(t *testing.T, content []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(content, &value); err != nil {
		t.Fatal(err)
	}
	return value
}
