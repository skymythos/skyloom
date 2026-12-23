package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
	"time"
)

type recordingQueryExecutor struct {
	calls []workspaceagent.QueryToolCall
}

func (e *recordingQueryExecutor) ExecuteQuery(_ context.Context, call workspaceagent.QueryToolCall) (json.RawMessage, error) {
	e.calls = append(e.calls, call)
	return json.RawMessage(`{"status":"running"}`), nil
}

type fixedQueryAuthorizer struct {
	request workspaceagent.QueryToolAuthorizationRequest
	refs    []workspaceagent.QueryToolRef
}

func (a *fixedQueryAuthorizer) AuthorizedQueryTools(_ context.Context, request workspaceagent.QueryToolAuthorizationRequest) ([]workspaceagent.QueryToolRef, error) {
	a.request = request
	return a.refs, nil
}

func TestQueryToolRegistryProjectsOnlyExactAuthorizedVersions(t *testing.T) {
	t.Parallel()

	executor := &recordingQueryExecutor{}
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{
		Definition: workspaceagent.QueryToolDefinition{
			Name:           "get_task_status",
			Version:        "v1",
			Description:    "Read the current status of one task.",
			InputSchema:    json.RawMessage(`{"type":"object","properties":{"taskId":{"type":"string"}},"required":["taskId"],"additionalProperties":false}`),
			OutputSchema:   json.RawMessage(`{"type":"object","properties":{"status":{"type":"string"}},"required":["status"]}`),
			Timeout:        time.Second,
			MaxOutputBytes: 1024,
		},
		Executor: executor,
	})
	if err != nil {
		t.Fatalf("NewQueryToolRegistry() error = %v", err)
	}

	authorizer := &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: "get_task_status", Version: "v1"}}}
	tools, err := registry.ResolveForTurn(t.Context(), authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-1", WorkspaceID: "workspace-1"})
	if err != nil {
		t.Fatalf("ResolveForTurn() error = %v", err)
	}
	if len(tools) != 1 || tools[0].Definition().Name != "get_task_status" || tools[0].Definition().Version != "v1" {
		t.Fatalf("ResolveForTurn() = %#v", tools)
	}
	if got, want := tools[0].Definition().ProviderName(), "get_task_status__v1"; got != want {
		t.Fatalf("ProviderName() = %q, want %q", got, want)
	}

	authorizer.refs = []workspaceagent.QueryToolRef{{Name: "get_task_status", Version: "v2"}}
	_, err = registry.ResolveForTurn(t.Context(), authorizer, workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-2", WorkspaceID: "workspace-1"})
	if !errors.Is(err, workspaceagent.ErrQueryToolUnavailable) {
		t.Fatalf("ResolveAuthorized(v2) error = %v, want ErrQueryToolUnavailable", err)
	}
}

func TestQueryToolRegistryRejectsInvalidOrUnsafeDefinitions(t *testing.T) {
	t.Parallel()

	executor := &recordingQueryExecutor{}
	valid := workspaceagent.QueryToolRegistration{
		Definition: workspaceagent.QueryToolDefinition{
			Name: "read_resource", Version: "v1", Description: "Read a resource.",
			InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
			Timeout: time.Second, MaxOutputBytes: 1024,
		},
		Executor: executor,
	}
	cases := []struct {
		name         string
		registration workspaceagent.QueryToolRegistration
	}{
		{name: "missing executor", registration: workspaceagent.QueryToolRegistration{Definition: valid.Definition}},
		{name: "invalid name", registration: workspaceagent.QueryToolRegistration{Definition: func() workspaceagent.QueryToolDefinition {
			value := valid.Definition
			value.Name = "delete-resource"
			return value
		}(), Executor: executor}},
		{name: "invalid version", registration: workspaceagent.QueryToolRegistration{Definition: func() workspaceagent.QueryToolDefinition {
			value := valid.Definition
			value.Version = "v1.0"
			return value
		}(), Executor: executor}},
		{name: "invalid input schema", registration: workspaceagent.QueryToolRegistration{Definition: func() workspaceagent.QueryToolDefinition {
			value := valid.Definition
			value.InputSchema = json.RawMessage(`[]`)
			return value
		}(), Executor: executor}},
		{name: "platform-bound workspace in model schema", registration: workspaceagent.QueryToolRegistration{Definition: func() workspaceagent.QueryToolDefinition {
			value := valid.Definition
			value.InputSchema = json.RawMessage(`{"type":"object","properties":{"workspaceId":{"type":"string"}}}`)
			return value
		}(), Executor: executor}},
		{name: "unbounded timeout", registration: workspaceagent.QueryToolRegistration{Definition: func() workspaceagent.QueryToolDefinition {
			value := valid.Definition
			value.Timeout = 31 * time.Second
			return value
		}(), Executor: executor}},
		{name: "unbounded output", registration: workspaceagent.QueryToolRegistration{Definition: func() workspaceagent.QueryToolDefinition {
			value := valid.Definition
			value.MaxOutputBytes = 64<<10 + 1
			return value
		}(), Executor: executor}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := workspaceagent.NewQueryToolRegistry(test.registration)
			if !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
				t.Fatalf("NewQueryToolRegistry() error = %v, want ErrInvalidQueryTool", err)
			}
		})
	}
}

func TestQueryToolRegistryResolvesCurrentTurnThroughPlatformAuthorizer(t *testing.T) {
	t.Parallel()

	executor := &recordingQueryExecutor{}
	registry, err := workspaceagent.NewQueryToolRegistry(workspaceagent.QueryToolRegistration{
		Definition: workspaceagent.QueryToolDefinition{
			Name: "get_task_status", Version: "v1", Description: "Read one task status.",
			InputSchema: json.RawMessage(`{"type":"object"}`), OutputSchema: json.RawMessage(`{"type":"object"}`),
			Timeout: time.Second, MaxOutputBytes: 1024,
		},
		Executor: executor,
	})
	if err != nil {
		t.Fatal(err)
	}
	authorizer := &fixedQueryAuthorizer{refs: []workspaceagent.QueryToolRef{{Name: "get_task_status", Version: "v1"}}}
	scope := workspaceagent.QueryToolAuthorizationRequest{TurnID: "turn-1", WorkspaceID: "workspace-1"}
	tools, err := registry.ResolveForTurn(t.Context(), authorizer, scope)
	if err != nil {
		t.Fatalf("ResolveForTurn() error = %v", err)
	}
	if authorizer.request != scope || len(tools) != 1 || tools[0].Definition().ProviderName() != "get_task_status__v1" {
		t.Fatalf("ResolveForTurn() request = %#v, tools = %#v", authorizer.request, tools)
	}
}
