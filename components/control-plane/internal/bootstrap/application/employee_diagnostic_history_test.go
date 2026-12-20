package application

import (
	"context"
	"encoding/json"
	"fmt"
	appdiag "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bootstrap/sandboxdiagnostics"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
	diagnosticexecutiontest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/diagnosticexecutiontest"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

func (c *diagnosticLearningChat) ListConversations(_ context.Context, _ iam.Principal, ws string, kind workspaceagent.ConversationType) ([]workspaceagent.Conversation, error) {
	var out []workspaceagent.Conversation
	for _, detail := range c.history {
		if detail.Conversation.WorkspaceID == ws && detail.Conversation.Type == kind {
			out = append(out, detail.Conversation)
		}
	}
	if c.detail.Conversation.WorkspaceID == ws && c.detail.Conversation.Type == kind {
		out = append(out, c.detail.Conversation)
	}
	return out, nil
}

func diagnosticFlowRequest(t *testing.T, record codemode.Record) sandboxdiagnostic.Request {
	t.Helper()
	var scope diagnosticexecution.Scope
	if err := json.Unmarshal([]byte(record.Identity), &scope); err != nil {
		t.Fatal(err)
	}
	return sandboxdiagnostic.Request{UserID: scope.UserID, DelegationID: scope.DelegationID, ContextID: scope.ContextID, Target: scope.Target, Origin: &scope.Origin}
}

func TestDiagnosticLearningCollectionEvidenceShowsOnlyDurableTerminalMetadata(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	source, record := f.execute(t, "receipt", "receipt-work", nil)
	request := diagnosticFlowRequest(t, record)
	f.diagnostics.Repository = diagnosticexecutiontest.NewMemoryRepository()
	service := &appdiag.Service{Executions: f.diagnostics}
	for _, phase := range []string{"accepted", "terminal"} {
		raw, digest, err := f.journal.Artifact(record.ID, phase)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.diagnostics.Accept(t.Context(), request, sandboxdiagnostic.ExecutionArtifact{ExecutionID: record.ID, Phase: phase, Digest: digest, Body: raw}); err != nil {
			t.Fatal(err)
		}
		evidence, err := service.CollectionEvidence(t.Context(), request)
		if err != nil {
			t.Fatal(err)
		}
		if phase == "accepted" {
			if len(evidence) != 0 {
				t.Fatalf("accepted exposed as completed evidence: %+v", evidence)
			}
			continue
		}
		if len(evidence) != 1 || evidence[0].Source != "diagnostic-execution:"+source.DiagnosticExecutionID || !strings.Contains(evidence[0].Text, "诊断验证通过 "+record.ID) || !strings.Contains(evidence[0].Text, "不证明诊断正确") {
			t.Fatalf("terminal confirmation evidence=%+v", evidence)
		}
		encoded, err := json.Marshal(evidence)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{f.code, "bodyRef", "org/diagnostic-executions/", record.Execution.CompiledDigest, string(f.schema)} {
			if strings.Contains(string(encoded), private) {
				t.Fatalf("private execution content leaked: %s", encoded)
			}
		}
	}
	f.allowed = false
	if evidence, err := service.CollectionEvidence(t.Context(), request); err == nil || len(evidence) != 0 {
		t.Fatalf("revoked execution metadata leaked: %+v err=%v", evidence, err)
	}
}

// 分页测试只扩充历史元数据；这些记录不用于 Capture、实际采用或验证诊断结论。
func seedDiagnosticHistoryReceipt(t *testing.T, f *diagnosticLearningFlow, scope diagnosticexecution.Scope, index int) string {
	t.Helper()
	id := fmt.Sprintf("%064x", index)
	execution := fmt.Sprintf("%032x", index)
	_, err := f.diagnostics.Repository.Insert(t.Context(), diagnosticexecution.Receipt{ID: id, Scope: scope, ExecutionID: execution, Phase: "terminal", Ready: true, State: "completed", Digest: codemode.Digest("history metadata fixture"), ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	return execution
}

func TestDiagnosticLearningHistoryPagesMoreThanOneHundredExecutionsInSameTurn(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	first, record := f.execute(t, "shared-turn", "shared-work", nil)
	second, _ := f.execute(t, "shared-turn", "shared-work", nil)
	if first.DiagnosticExecutionID == second.DiagnosticExecutionID {
		t.Fatal("two actual executions collapsed to one identity")
	}
	expected := map[string]bool{first.DiagnosticExecutionID: true, second.DiagnosticExecutionID: true}
	scope := diagnosticexecution.ScopeOf(diagnosticFlowRequest(t, record))
	for index := 1; index <= 101; index++ {
		expected[seedDiagnosticHistoryReceipt(t, f, scope, index)] = true
	}
	cursor := ""
	seen := map[string]bool{}
	for range 20 {
		page, err := f.sources.HistoricalSources(t.Context(), f.p, "root", "ws", "project", cursor, 7)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			id := item.Source.DiagnosticExecutionID
			if !expected[id] || seen[id] || item.EmployeeID != "root" || item.Source.TurnID != "shared-turn" {
				t.Fatalf("lost or duplicated execution identity: %+v", item)
			}
			seen[id] = true
		}
		if !page.HasMore {
			if len(seen) != len(expected) {
				t.Fatalf("history stopped early: seen=%d expected=%d", len(seen), len(expected))
			}
			return
		}
		if page.NextCursor <= cursor {
			t.Fatalf("history cursor did not advance: %+v", page)
		}
		cursor = page.NextCursor
	}
	t.Fatal("history did not terminate")
}

func TestDiagnosticLearningHistoryContinuesAfterEntireAuthorizationFilteredPage(t *testing.T) {
	t.Parallel()
	f := newDiagnosticLearningFlow(t)
	visible, record := f.execute(t, "visible", "visible-work", nil)
	scope := diagnosticexecution.ScopeOf(diagnosticFlowRequest(t, record))
	scope.DelegationID = "revoked-history"
	for index := 1; index <= 100; index++ {
		seedDiagnosticHistoryReceipt(t, f, scope, index)
	}
	authorize := f.diagnostics.Authorize
	f.diagnostics.Authorize = func(ctx context.Context, scope diagnosticexecution.Scope) error {
		if scope.DelegationID == "revoked-history" {
			return diagnosticexecution.ErrDenied
		}
		return authorize(ctx, scope)
	}
	page, err := f.sources.HistoricalSources(t.Context(), f.p, "root", "ws", "project", "", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].Source.DiagnosticExecutionID != visible.DiagnosticExecutionID {
		t.Fatalf("filtered scan page hid later authorized execution: %+v err=%v", page, err)
	}
}

type diagnosticTaskReaderFixture struct {
	snapshot taskcontract.Snapshot
}

func (f *diagnosticTaskReaderFixture) Snapshot(_ context.Context, workspaceID, taskID string) (taskcontract.Snapshot, error) {
	if workspaceID != f.snapshot.WorkspaceID || taskID != f.snapshot.TaskID {
		return taskcontract.Snapshot{}, taskcontract.ErrTaskNotFound
	}
	return f.snapshot, nil
}

func TestDiagnosticLearningTaskWorkUsesAuthorizedTaskAcrossParentWorks(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"same task retries", "different parent works", "foreign task owner", "missing task", "non-task unresolved"} {
		t.Run(scenario, func(t *testing.T) {
			f := newDiagnosticLearningFlow(t)
			f.target.Kind, f.target.ID = "task", "task-a"
			if scenario == "non-task unresolved" {
				f.target.Kind = "project"
			}
			source, _ := f.execute(t, "task-first", "existing-work", nil)
			f.sources.tasks = &diagnosticTaskReaderFixture{snapshot: taskcontract.Snapshot{TaskID: "task-a", WorkspaceID: "ws", CreatedByUserID: "owner"}}
			if scenario != "different parent works" {
				f.chat.detail.Turns[0].WorkRootID = ""
			}
			if scenario == "foreign task owner" {
				f.sources.tasks = &diagnosticTaskReaderFixture{snapshot: taskcontract.Snapshot{TaskID: "task-a", WorkspaceID: "ws", CreatedByUserID: "another-owner"}}
			}
			if scenario == "missing task" {
				f.sources.tasks = &diagnosticTaskReaderFixture{}
			}
			resolved, err := f.sources.Resolve(t.Context(), f.p, source)
			if scenario == "foreign task owner" || scenario == "missing task" {
				if err == nil {
					t.Fatalf("foreign task assigned work: %+v", resolved)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			expected := "task-a"
			if scenario == "non-task unresolved" {
				expected = ""
			}
			if resolved.WorkID != expected || resolved.TestsExecuted || resolved.Outcome != "unknown" {
				t.Fatalf("task work association=%+v expected=%q", resolved, expected)
			}
			if scenario != "same task retries" && scenario != "different parent works" {
				return
			}
			retry, _ := f.execute(t, "task-retry", "retry-work", nil)
			if scenario == "same task retries" {
				f.chat.detail.Turns[1].WorkRootID = ""
			}
			second, err := f.sources.Resolve(t.Context(), f.p, retry)
			if err != nil || second.WorkID != resolved.WorkID {
				t.Fatalf("same task retry created independent work: %+v err=%v", second, err)
			}
		})
	}
}
