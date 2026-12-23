package agentconversation

import (
	"context"
	"encoding/hex"
	"slices"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// diagnoseThread 复用真实投影与同代 Turn，在一个只读快照内取证；不以最新成功覆盖历史失败。
func (s *Store) diagnoseThread(ctx context.Context, q api.Request) (api.ThreadDiagnostic, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.ThreadDiagnostic{}, err
	}
	defer func() { _ = tx.Rollback() }()
	th, err := s.thread(ctx, tx, q.WorkspaceID, q.ConversationID)
	if err != nil {
		return api.ThreadDiagnostic{}, err
	}
	if q.ProjectID != "" && q.ProjectID != th.ProjectID {
		return api.ThreadDiagnostic{}, ErrNotFound
	}
	turns, err := threadGenerationTurns(ctx, tx, th)
	if err != nil {
		return api.ThreadDiagnostic{}, err
	}
	d := projectThreadDiagnostic(th, turns)
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM events WHERE conversation=? AND json_extract(document,'$.type')='thread.publication'`, th.ID).Scan(&d.PublicationReceipts)
	if err != nil {
		return api.ThreadDiagnostic{}, err
	}
	return d, tx.Commit()
}

func projectThreadDiagnostic(th api.Thread, turns []api.Turn) api.ThreadDiagnostic {
	d := api.ThreadDiagnostic{ID: th.ID, ProjectID: th.ProjectID, Title: th.Title, State: th.State,
		ExecutionGeneration: th.ExecutionGeneration, RequirementsRevision: th.RequirementsRevision, OperationRevision: th.OperationRevision,
		ActiveTurnCount: th.ActiveTurnCount, LastTurnStatus: diagnosticTurnStatus(th.LastTurnStatus), CurrentTurnCount: len(turns),
		FailedTurns: []api.ThreadTurnDiagnostic{}, RecentTurns: []api.ThreadTurnDiagnostic{}, Repositories: []api.ThreadRepositoryDiagnostic{},
		Limitations: []string{"Thread 原生执行不等于 DAG Task，没有可推断的 WorkNode/attempt。", "登记提交与发布回执不是实时 Git/PR 状态；未读取命令输出、错误正文或仓库现场。"}}
	if th.Overview != nil {
		o := th.Overview
		d.ExecutionState, d.ReviewState, d.BoardColumn = o.ExecutionState, o.ReviewState, o.BoardColumn
		if o.Blocker != nil {
			d.BlockerCode = diagnosticValue(o.Blocker.Code, "failed", "unknown", "workspace_failed", "missing_delivery", "changes_requested", "input_required")
			d.BlockerOwner = diagnosticValue(o.Blocker.Owner, "main_agent", "user")
		}
		d.Delivery = diagnosticDelivery(o.LatestDelivery)
	}
	populateDiagnosticTurns(&d, turns)
	for i, repository := range th.Repositories {
		if i >= 20 {
			d.Truncated = true
			break
		}
		d.Repositories = append(d.Repositories, diagnosticRepository(i, th.Name, repository))
	}
	return d
}

func populateDiagnosticTurns(d *api.ThreadDiagnostic, turns []api.Turn) {
	for _, turn := range slices.Backward(turns) {
		t := diagnosticTurn(turn)
		if len(d.RecentTurns) < 3 {
			d.RecentTurns = append(d.RecentTurns, t)
		}
		if turn.Status != "failed" {
			continue
		}
		d.FailedTurnCount++
		if len(d.FailedTurns) < 8 {
			d.FailedTurns = append(d.FailedTurns, t)
		}
	}
	d.Truncated = len(turns) > len(d.RecentTurns) || d.FailedTurnCount > len(d.FailedTurns)
}

func diagnosticValue(value string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return "unknown"
}

func diagnosticTurnStatus(value string) string {
	return diagnosticValue(value, "", "queued", "running", "succeeded", "failed", "canceled")
}

func diagnosticTurn(t api.Turn) api.ThreadTurnDiagnostic {
	d := api.ThreadTurnDiagnostic{ID: t.ID, Status: diagnosticTurnStatus(t.Status), ExecutionGeneration: t.ExecutionGeneration, CompletedAt: t.CompletedAt}
	if t.Status == "failed" {
		d.FailureCode = diagnosticValue(t.FailureCode, "agent_server_interrupted", "thread_blocked", "thread_pass_limit", "thread_status_invalid", "runtime_failed", "session_start_failed", "agent_execution_failed", "cancelled", "stop_reason")
		if d.FailureCode == "unknown" {
			d.FailureCode = "unclassified"
		}
	}
	return d
}

func diagnosticDelivery(value *api.DeliveryRevision) *api.ThreadDeliveryDiagnostic {
	if value == nil {
		return nil
	}
	d := &api.ThreadDeliveryDiagnostic{ID: value.ID, TurnID: value.TurnID, ExecutionStatus: diagnosticTurnStatus(value.ExecutionStatus), MissingEvidence: []string{}, TestsStatus: "unknown"}
	for _, missing := range value.MissingEvidence {
		d.MissingEvidence = append(d.MissingEvidence, diagnosticValue(missing, "final_output", "repository_snapshot"))
	}
	for _, verification := range value.Verification {
		if verification.Name == "tests" {
			d.TestsStatus = diagnosticValue(verification.Status, "not_run", "passed", "failed")
		}
	}
	return d
}

func diagnosticRepository(index int, name string, r api.ThreadRepository) api.ThreadRepositoryDiagnostic {
	d := api.ThreadRepositoryDiagnostic{Index: index, RegistrationIssues: []string{}}
	if _, err := hex.DecodeString(r.Head); err == nil && (len(r.Head) == 40 || len(r.Head) == 64) {
		d.RegisteredHead = r.Head
	}
	for _, field := range []struct{ value, issue string }{{r.RemoteURL, "missing_remote_url"}, {r.Branch, "missing_branch"}, {r.BaseBranch, "missing_base_branch"}, {r.WorktreePath, "missing_worktree_path"}} {
		if field.value == "" {
			d.RegistrationIssues = append(d.RegistrationIssues, field.issue)
		}
	}
	if r.Branch != "" && r.Branch != "skybot/"+name {
		d.RegistrationIssues = append(d.RegistrationIssues, "branch_mismatch")
	}
	if r.Branch != "" && r.Branch == r.BaseBranch {
		d.RegistrationIssues = append(d.RegistrationIssues, "branch_equals_base")
	}
	return d
}
