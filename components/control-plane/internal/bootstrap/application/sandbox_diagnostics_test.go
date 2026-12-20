package application

import (
	"context"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	diagnostics "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnostics"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	executionrun "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
)

type diagnosticRunStore struct {
	agentsservice.Store
	run automation.Run
}

func (s diagnosticRunStore) GetRun(context.Context, string, string) (automation.Run, error) {
	return s.run, nil
}

type diagnosticJournalStore struct {
	agentsservice.JournalStore
	journal automation.RunJournal
}

func (s diagnosticJournalStore) GetJournal(context.Context, string, string) (automation.RunJournal, error) {
	return s.journal, nil
}

func TestAutomationDiagnosticKeepsRuntimeAndAttemptScope(t *testing.T) {
	t.Parallel()
	run := automation.Run{RuntimeGeneration: 4, ExecutionGeneration: 2, Nodes: []automation.NodeResult{{ID: "node-a", AttemptID: "attempt-3", Generation: 2, Status: "running"}}}
	for _, test := range []struct {
		name   string
		target sandboxdiagnostic.Target
		live   bool
	}{
		{name: "unique", live: true},
		{name: "old runtime", target: sandboxdiagnostic.Target{Generation: 3}},
		{name: "old execution", target: sandboxdiagnostic.Target{ExecutionGeneration: 1}},
		{name: "old attempt", target: sandboxdiagnostic.Target{NodeID: "node-a", AttemptID: "attempt-2"}},
		{name: "wrong node", target: sandboxdiagnostic.Target{NodeID: "other"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			target, live := appdiag.SelectAutomationDiagnosticTarget(run, test.target)
			if live != test.live {
				t.Fatalf("target=%+v live=%v", target, live)
			}
			if test.target.AttemptID != "" && target.AttemptID != test.target.AttemptID {
				t.Fatal("historical attempt replaced")
			}
		})
	}
	run.Nodes = append(run.Nodes, automation.NodeResult{ID: "node-b", AttemptID: "attempt-b"})
	if _, live := appdiag.SelectAutomationDiagnosticTarget(run, sandboxdiagnostic.Target{}); live {
		t.Fatal("ambiguous run widened to whole sandbox")
	}
}

func TestAutomationDiagnosticAfterReclamationUsesJournalWithoutModelOrRestart(t *testing.T) {
	t.Parallel()
	transport, err := diagnostics.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	run := automation.Run{ID: "run-a", CreatedBy: "user-a", WorkspaceID: "workspace-a", Status: "failed", RuntimeGeneration: 4, ExecutionGeneration: 2, Nodes: []automation.NodeResult{{ID: "node-a", AttemptID: "attempt-a", Generation: 2, Status: "failed", Error: "read failed"}}}
	journal := automation.RunJournal{Run: executionrun.Run{Fence: executionrun.Fence{RunID: "run-a", RuntimeGeneration: 4, ExecutionGeneration: 2}, WorkspaceID: "workspace-a", Sequence: 19, Attempts: []executionrun.Attempt{{ID: "attempt-a", NodeID: "node-a", Status: "failed", Error: "saved error"}}}}
	delegate := &appdiag.Service{Transport: transport, Automation: &agentsservice.Service{Store: diagnosticRunStore{run: run}, Journals: diagnosticJournalStore{journal: journal}}}
	p := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	other := iam.Principal{SubjectID: "other-member", WorkspaceIDs: []string{"workspace-a"}}
	if _, authErr := delegate.Automation.AuthorizeDiagnosticRun(t.Context(), other, "workspace-a", "run-a"); authErr == nil {
		t.Fatal("metadata-only member gained native diagnostic content access")
	}
	request := sandboxdiagnostic.Request{UserID: p.SubjectID, DelegationID: "diagnostic-a", ContextID: "context-a", Question: "分析失败", Target: sandboxdiagnostic.Target{Kind: "automation", ID: "run-a", WorkspaceID: "workspace-a"}}
	report, err := delegate.DiagnoseSandbox(t.Context(), p, request)
	if err != nil || report.Status != "completed" || !strings.Contains(report.Text, "未进入原 Sandbox") {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	if len(report.Evidence) < 3 || report.Target.AttemptID != "attempt-a" || report.Target.Generation != 4 {
		t.Fatalf("evidence=%+v", report)
	}
	request.Target.Generation = 3
	old, err := delegate.DiagnoseSandbox(t.Context(), p, request)
	if err != nil {
		t.Fatalf("old runtime queried live sandbox: %v", err)
	}
	for _, evidence := range old.Evidence {
		if evidence.Source == "persisted_automation_journal" {
			t.Fatal("current journal attributed to old runtime")
		}
	}
	request.Target.Generation = 0
	run.Status, run.Nodes[0].Status = "running", "running"
	delegate.Automation.Store = diagnosticRunStore{run: run}
	runningReport, err := delegate.DiagnoseSandbox(t.Context(), p, request)
	if err != nil || runningReport.Status != "completed" || len(runningReport.Evidence) < 3 {
		t.Fatalf("running automation diagnostic=%+v err=%v", runningReport, err)
	}
	request.Target.WorkspaceID = "other"
	if _, err = delegate.DiagnoseSandbox(t.Context(), p, request); err == nil {
		t.Fatal("foreign workspace accepted")
	}
}
