package agentsservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func toolRun(t *testing.T, store PostgresStore) automation.Run {
	t.Helper()
	run := automation.Run{ID: "automation-tools", WorkspaceID: "w", Digest: "frozen", Status: "running", CreatedBy: "owner", ExecutionGeneration: 1, RuntimeGeneration: 1, WriterEpoch: 1, TraceVersion: 1}
	if _, err := store.CreateRun(t.Context(), run, "tool-test", "digest"); err != nil {
		t.Fatal(err)
	}
	return run
}

// 真正 PostgreSQL 验证增量游标、重复同步、正文隔离、访问审计和跨工作区拒绝。
func TestPostgresToolCallsPersistPageAndAudit(t *testing.T) {
	store := coworkTestStore(t)
	run := toolRun(t, store)
	at := time.Now().UTC()
	calls := []automation.ToolCall{}
	for i := 1; i <= 102; i++ {
		calls = append(calls, automation.ToolCall{ID: fmt.Sprintf("%064d", i), NodeID: "a", AttemptID: "a1", Attempt: 1, Generation: 1, RuntimeGeneration: 1, Sequence: uint64(i), Status: "in_progress", ObservedAt: at, UpdatedAt: at, Input: &automation.ToolContent{Text: "private arguments"}})
	}
	if err := store.SaveToolCalls(t.Context(), run, calls); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveToolCalls(t.Context(), run, calls); err != nil {
		t.Fatal(err)
	}
	seq, err := store.ToolCursor(t.Context(), "w", run.ID, 1)
	if err != nil || seq != 102 {
		t.Fatal(seq, err)
	}
	page, err := store.ListToolCalls(t.Context(), "w", run.ID, "", "", 0)
	if err != nil || len(page.Items) != 100 || page.NextCursor == "" || page.Items[0].Input != nil {
		t.Fatal(page, err)
	}
	service := Service{Store: store}
	owner := principal(iam.WorkspaceMember)
	owner.SubjectID = "owner"
	rest, err := service.ListToolCalls(t.Context(), owner, "w", run.ID, "a", "a1", page.NextCursor)
	if err != nil || len(rest.Items) != 2 || rest.NextCursor != "" || !rest.ContentAllowed {
		t.Fatal(rest, err)
	}
	call, err := service.ToolCallContent(t.Context(), owner, "w", run.ID, calls[0].ID)
	if err != nil || call.Input.Text != "private arguments" {
		t.Fatal(call, err)
	}
	var count int
	if err = store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM automation_tool_content_access`).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	other := owner
	other.SubjectID = "other"
	if _, err = service.ToolCallContent(t.Context(), other, "w", run.ID, calls[0].ID); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, err = service.ListToolCalls(t.Context(), owner, "other", run.ID, "", "", ""); err == nil {
		t.Fatal("cross workspace")
	}
	calls[0].Sequence = 103
	calls[0].Status = "completed"
	calls[0].Output = &automation.ToolContent{Text: "0"}
	if err = store.SaveToolCalls(t.Context(), run, calls[:1]); err != nil {
		t.Fatal(err)
	}
	if err = store.SaveToolCalls(t.Context(), run, calls[1:]); err != nil {
		t.Fatal(err)
	}
	got, err := store.ReadToolCall(t.Context(), "w", run.ID, calls[0].ID, "owner")
	if err != nil || got.Sequence != 103 || got.Status != "completed" || got.Output.Text != "0" {
		t.Fatal(got, err)
	}
}

func TestPostgresToolCallsRejectStaleGenerationAndMarkUnknown(t *testing.T) {
	store := coworkTestStore(t)
	run := toolRun(t, store)
	newer := run
	newer.ExecutionGeneration = 2
	raw, _ := json.Marshal(newer)
	if _, err := store.Pool.Exec(t.Context(), `UPDATE cowork_dag_runs SET body=$1 WHERE id=$2`, raw, run.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveToolCalls(t.Context(), run, nil); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	service := Service{Store: store}
	member := principal(iam.WorkspaceMember)
	for _, cursor := range []string{"-1", "bad"} {
		if _, err := service.ListToolCalls(t.Context(), member, "w", run.ID, "", "", cursor); !errors.Is(err, ErrInvalid) {
			t.Fatal(cursor, err)
		}
	}
	call := visibleToolCall(automation.Run{Status: "failed"}, automation.ToolCall{Status: "in_progress"})
	if call.Status != "unknown" || call.FinishedAt != nil {
		t.Fatal(call)
	}
	done := visibleToolCall(automation.Run{Status: "failed"}, automation.ToolCall{Status: "completed"})
	if done.Status != "completed" {
		t.Fatal(done)
	}
	if _, err := service.ToolCallContent(t.Context(), member, "w", run.ID, "short"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	admin := principal(iam.WorkspaceAdmin)
	if _, err := service.ToolCallContent(t.Context(), admin, "w", run.ID, "short"); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := store.Pool.Exec(t.Context(), `DROP TABLE automation_tool_content_access`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadToolCall(t.Context(), "w", run.ID, fmt.Sprintf("%064d", 1), "owner"); err == nil {
		t.Fatal("audit failed open")
	}
}
