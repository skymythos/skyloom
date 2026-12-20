package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type employeeCapabilityFailureCatalog struct{ err error }

func (catalog employeeCapabilityFailureCatalog) SearchEmployeeCapabilities(context.Context, identity.Principal, workspaceagent.EmployeeCapabilitySearchRequest) ([]workspaceagent.EmployeeCapabilityCandidate, error) {
	return nil, catalog.err
}

func (catalog employeeCapabilityFailureCatalog) GetEmployeeCapability(context.Context, identity.Principal, workspaceagent.EmployeeCapabilityGetRequest) (workspaceagent.EmployeeCapabilityCandidate, error) {
	return workspaceagent.EmployeeCapabilityCandidate{}, catalog.err
}

func TestEmployeeCapabilityToolsRejectMissingCatalog(t *testing.T) {
	if _, err := workspaceagent.NewEmployeeCapabilitySearchTool(nil); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
		t.Fatalf("search without catalog: %v", err)
	}
	if _, err := workspaceagent.NewEmployeeCapabilityGetTool(nil); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
		t.Fatalf("get without catalog: %v", err)
	}
}

func TestEmployeeCapabilityToolsDistinguishFailureFromEmptyCatalog(t *testing.T) {
	failure := errors.New("catalog storage unavailable")
	ctx := identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}})
	search, err := workspaceagent.NewEmployeeCapabilitySearchTool(employeeCapabilityFailureCatalog{err: failure})
	if err != nil {
		t.Fatal(err)
	}
	get, err := workspaceagent.NewEmployeeCapabilityGetTool(employeeCapabilityFailureCatalog{err: failure})
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range []workspaceagent.QueryToolRegistration{search, get} {
		if _, err := tool.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{}`)}); !errors.Is(err, failure) {
			t.Fatalf("dependency failure was lost: %v", err)
		}
		if _, err := tool.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(`[]`)}); !errors.Is(err, workspaceagent.ErrInvalidQueryTool) {
			t.Fatalf("malformed arguments: %v", err)
		}
	}
	empty, err := workspaceagent.NewEmployeeCapabilitySearchTool(employeeCapabilityFailureCatalog{})
	if err != nil {
		t.Fatal(err)
	}
	output, err := empty.Executor.ExecuteQuery(ctx, workspaceagent.QueryToolCall{WorkspaceID: "workspace-a", Arguments: json.RawMessage(`{"query":"missing"}`)})
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Candidates []workspaceagent.EmployeeCapabilityCandidate `json:"candidates"`
		Count      int                                          `json:"count"`
		Query      string                                       `json:"query"`
		NextStep   string                                       `json:"nextStep"`
		Guidance   string                                       `json:"guidance"`
	}
	if err := json.Unmarshal(output, &result); err != nil || result.Candidates == nil || len(result.Candidates) != 0 || result.Count != 0 || result.Query != "missing" || result.NextStep != "prepare_employee_create" || result.Guidance == "" {
		t.Fatalf("empty catalog must return an empty candidates array: %s, %v", output, err)
	}
}
