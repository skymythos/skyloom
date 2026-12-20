package application

import (
	"context"
	"errors"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type diagnosticTraceStore struct {
	diagnosticRunStore
	calls []automation.ToolCall
}

func (s diagnosticTraceStore) ToolCursor(context.Context, string, string, uint64) (uint64, error) {
	return 0, nil
}
func (s diagnosticTraceStore) SaveToolCalls(context.Context, automation.Run, []automation.ToolCall) error {
	return errors.New("unexpected write")
}
func (s diagnosticTraceStore) ListToolCalls(context.Context, string, string, string, string, int64) (automation.ToolCallPage, error) {
	return automation.ToolCallPage{Items: s.calls, NextCursor: "more"}, nil
}
func (s diagnosticTraceStore) ReadToolCall(context.Context, string, string, string, string) (automation.ToolCall, error) {
	return automation.ToolCall{}, errors.New("unexpected content access")
}

func TestAutomationDiagnosticSavedTraceFiltersRuntimeAndExecutionAndBoundsPage(t *testing.T) {
	t.Parallel()
	run := automation.Run{ID: "run-a", WorkspaceID: "workspace-a", CreatedBy: "user-a", RuntimeGeneration: 4, ExecutionGeneration: 2}
	store := diagnosticTraceStore{diagnosticRunStore: diagnosticRunStore{run: run}}
	store.calls = append(store.calls, automation.ToolCall{RuntimeGeneration: 3, Generation: 2, Name: "old-runtime"}, automation.ToolCall{RuntimeGeneration: 4, Generation: 1, Name: "old-execution"})
	for range 25 {
		store.calls = append(store.calls, automation.ToolCall{RuntimeGeneration: 4, Generation: 2, Name: "read", Status: "completed", NodeID: "node-a", AttemptID: "attempt-a"})
	}
	service := &appdiag.Service{Automation: &agentsservice.Service{Store: store}}
	p := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	target := sandboxdiagnostic.Target{Kind: "automation", ID: "run-a", WorkspaceID: "workspace-a", Generation: 4, ExecutionGeneration: 2, NodeID: "node-a", AttemptID: "attempt-a"}
	evidence := service.AutomationSavedTrace(t.Context(), p, target)
	if len(evidence) != 20 {
		t.Fatalf("evidence count=%d", len(evidence))
	}
	for _, item := range evidence {
		if strings.Contains(item.Text, "old-") {
			t.Fatalf("wrong scope=%+v", item)
		}
	}
	if _, err := service.Automation.AuthorizeDiagnosticRun(t.Context(), p, "workspace-a", "run-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Automation.AuthorizeDiagnosticRun(t.Context(), p, "other", "run-a"); err == nil {
		t.Fatal("cross-workspace run accepted")
	}
}
