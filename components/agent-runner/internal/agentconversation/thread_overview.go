package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/threadwait"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// projectThreadOverview 聚合本代全部必需 Turn；最新成功不能覆盖并行运行或失败。
func (s *Store) projectThreadOverview(ctx context.Context, q queryer, th *api.Thread) error {
	// 必须在展示种类规范化前覆盖能力，不能把未知 kind 或持久伪造值当成执行授权。
	th.NativeLoopAllowed = th.Kind == "" || th.Kind == "execution"
	if th.Kind == "discussion" {
		th.Source = "user"
		return s.discussionOverview(ctx, q, th)
	}
	th.Kind, th.Source = "execution", "agent"
	turns, err := threadGenerationTurns(ctx, q, *th)
	if err != nil {
		return err
	}
	o := &api.ThreadOverview{ExecutionState: "idle", ReviewState: "none", BoardColumn: "todo", ExecutionGeneration: th.ExecutionGeneration, RequirementsRevision: th.RequirementsRevision}
	queued, running, failed, cancelled := threadTurnCounts(turns)
	unknown := unknownThreadTurns(turns)
	applyThreadExecution(o, turns, queued, running, failed, cancelled)
	if unknown > 0 {
		o.ExecutionState, o.BoardColumn = "unknown", "blocked"
	}
	if o.BoardColumn == "blocked" {
		o.Blocker = &api.ThreadBlocker{Code: o.ExecutionState, Reason: "执行结果需要核对", Owner: "main_agent", NextAction: "检查执行证据并安排后续处理"}
	}
	waitingMembers, err := threadwait.HasOpenForGenerationTx(ctx, q, th.ID, th.ExecutionGeneration)
	if err != nil {
		return err
	}
	unsettled := running + queued + failed + cancelled + unknown
	if waitingMembers || (len(turns) > 0 && turns[len(turns)-1].Status == "yielded") {
		unsettled++
	}
	if err = applyThreadDelivery(ctx, q, *th, o, unsettled); err != nil {
		return err
	}
	if err = applyThreadWait(ctx, q, *th, o); err != nil {
		return err
	}
	if _, err = threadwait.ApplyOverviewWaitTx(ctx, q, *th, turns, o); err != nil {
		return err
	}
	if th.State == api.ThreadFailed {
		o.ExecutionState, o.BoardColumn = "unknown", "blocked"
		o.Blocker = &api.ThreadBlocker{Code: "workspace_failed", Reason: "工作空间准备失败", Owner: "main_agent", NextAction: "恢复工作空间"}
	}
	if err = applyThreadProgress(ctx, q, *th, o); err != nil {
		return err
	}
	if err = applyThreadLinkedTasks(ctx, q, *th, o); err != nil {
		return err
	}
	th.Overview = o
	return nil
}

func applyThreadLinkedTasks(ctx context.Context, q queryer, th api.Thread, o *api.ThreadOverview) (err error) {
	rows, err := q.QueryContext(ctx, `SELECT e.document FROM events e JOIN turns t ON t.id=e.turn WHERE t.conversation=? AND COALESCE(json_extract(t.document,'$.executionGeneration'),0)=? AND json_extract(e.document,'$.type')='agent.acp' AND json_extract(e.document,'$.data.kind')='tool' AND json_extract(e.document,'$.data.status')='completed' ORDER BY e.cursor DESC LIMIT 64`, th.ID, th.ExecutionGeneration)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	seen := map[string]bool{}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return err
		}
		task, ok := parseLinkedTaskEvent(raw)
		if !ok || seen[task.TaskID] {
			continue
		}
		seen[task.TaskID] = true
		o.LinkedTasks = append(o.LinkedTasks, task)
		if len(o.LinkedTasks) >= 8 {
			break
		}
	}
	return rows.Err()
}

func parseLinkedTaskEvent(raw []byte) (api.ThreadLinkedTask, bool) {
	var env api.Event
	if json.Unmarshal(raw, &env) != nil {
		return api.ThreadLinkedTask{}, false
	}
	var ev native.Event
	if json.Unmarshal(env.Data, &ev) != nil || !isWorkflowToolEvent(ev) {
		return api.ThreadLinkedTask{}, false
	}
	var payload struct {
		Content string `json:"content"`
	}
	if json.Unmarshal(ev.Data, &payload) != nil || strings.TrimSpace(payload.Content) == "" {
		return api.ThreadLinkedTask{}, false
	}
	var out struct {
		TaskID     string `json:"taskId"`
		Title      string `json:"title"`
		TaskStatus string `json:"taskStatus"`
		Status     string `json:"status"`
		Link       string `json:"link"`
	}
	if json.Unmarshal([]byte(payload.Content), &out) != nil || strings.TrimSpace(out.TaskID) == "" {
		return api.ThreadLinkedTask{}, false
	}
	status := strings.TrimSpace(out.TaskStatus)
	if status == "" {
		status = strings.TrimSpace(out.Status)
	}
	return api.ThreadLinkedTask{
		TaskID: out.TaskID,
		Title:  strings.TrimSpace(out.Title),
		Status: status,
		Link:   strings.TrimSpace(out.Link),
	}, true
}

func isWorkflowToolEvent(ev native.Event) bool {
	if ev.MCP != nil && (ev.MCP.Tool == "prepare_workflow__v1" || ev.MCP.Tool == "start_workflow__v1") {
		return true
	}
	return strings.Contains(ev.Title, "prepare_workflow") || strings.Contains(ev.Title, "start_workflow")
}

func threadGenerationTurns(ctx context.Context, q queryer, th api.Thread) ([]api.Turn, error) {
	rows, err := q.QueryContext(ctx, `SELECT document FROM turns WHERE conversation=? ORDER BY ordinal`, th.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var turns []api.Turn
	for rows.Next() {
		var raw []byte
		var t api.Turn
		if err = rows.Scan(&raw); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if json.Unmarshal(raw, &t) != nil {
			_ = rows.Close()
			return nil, ErrInvalid
		}
		if t.ExecutionGeneration == th.ExecutionGeneration {
			turns = append(turns, t)
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	return turns, nil
}
func threadTurnCounts(turns []api.Turn) (queued, running, failed, cancelled int) {
	for _, t := range turns {
		switch t.Status {
		case "queued":
			queued++
		case "running":
			running++
		case "failed":
			failed++
		case "canceled":
			cancelled++
		}
	}
	return
}
func applyThreadDelivery(ctx context.Context, q queryer, th api.Thread, o *api.ThreadOverview, unsettled int) error {
	d, e := threadDelivery(ctx, q, th, "")
	if e != nil && !errors.Is(e, ErrNotFound) {
		return e
	}
	if e != nil || d.ExecutionGeneration != th.ExecutionGeneration || d.RequirementsRevision != th.RequirementsRevision {
		if o.ExecutionState == "succeeded" {
			o.BoardColumn = "blocked"
			o.Blocker = &api.ThreadBlocker{Code: "missing_delivery", Reason: "缺少当前代次的交付证据", Owner: "main_agent", NextAction: "补齐交付证据"}
		}
		return nil
	}
	o.LatestDelivery = &d
	o.ReviewState = "pending"
	if unsettled != 0 {
		return nil
	}
	o.BoardColumn = "review"
	status, err := boundDeliveryReview(ctx, q, th, d)
	if err != nil {
		return err
	}
	applyAcceptedReview(status, o)
	if status == api.ThreadReviewRejected {
		o.ReviewState, o.BoardColumn = "changes_requested", "blocked"
		o.Blocker = &api.ThreadBlocker{Code: "changes_requested", Reason: th.ReviewNote, Owner: "main_agent", NextAction: "安排原Thread按验收缺口返工"}
		return nil
	}
	if status == "" {
		return applyEscalatedReworkBlocker(ctx, q, th, d, o)
	}
	return nil
}

func applyEscalatedReworkBlocker(ctx context.Context, q queryer, th api.Thread, d api.DeliveryRevision, o *api.ThreadOverview) error {
	reason, escalated, err := reworkEscalationRecorded(ctx, q, th, d)
	if err != nil || !escalated {
		return err
	}
	o.BoardColumn = "blocked"
	o.Blocker = &api.ThreadBlocker{Code: "rework_limit_reached", Reason: reason, Owner: "user", NextAction: "请人工审阅当前交付并决定接受或给出明确修改指示"}
	return nil
}

func boundDeliveryReview(ctx context.Context, q queryer, th api.Thread, d api.DeliveryRevision) (api.ThreadReviewStatus, error) {
	var raw []byte
	err := q.QueryRowContext(ctx, `SELECT document FROM project_thread_reviews WHERE thread=? AND json_extract(document,'$.deliveryId')=? AND json_extract(document,'$.deliveryDigest')=? AND COALESCE(json_extract(document,'$.executionGeneration'),0)=? AND COALESCE(json_extract(document,'$.requirementsRevision'),0)=? ORDER BY rowid DESC LIMIT 1`, th.ID, d.ID, d.Digest, d.ExecutionGeneration, d.RequirementsRevision).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var review api.ThreadReview
	if json.Unmarshal(raw, &review) != nil {
		return "", ErrInvalid
	}
	return review.Status, nil
}

func unknownThreadTurns(turns []api.Turn) int {
	count := 0
	for _, turn := range turns {
		switch turn.Status {
		case "queued", "running", "succeeded", "failed", "canceled", "yielded":
		default:
			count++
		}
	}
	return count
}
func applyThreadExecution(o *api.ThreadOverview, turns []api.Turn, queued, running, failed, cancelled int) {
	switch {
	case running > 0:
		o.ExecutionState, o.BoardColumn = "running", "progress"
	case queued > 0:
		o.ExecutionState = "queued"
	case failed > 0:
		o.ExecutionState, o.BoardColumn = "failed", "blocked"
	case cancelled > 0:
		o.ExecutionState, o.BoardColumn = "cancelled", "cancelled"
		if threadStopPending(turns) {
			o.ExecutionState, o.BoardColumn = "cancel_requested", "progress"
		}
	case len(turns) > 0:
		o.ExecutionState = "succeeded"
	}
}

func threadStopPending(turns []api.Turn) bool {
	for _, turn := range turns {
		if turn.Status == "canceled" && !turn.ExecutionStopped {
			return true
		}
	}
	return false
}

func applyAcceptedReview(status api.ThreadReviewStatus, o *api.ThreadOverview) {
	if status == api.ThreadReviewAccepted {
		o.ReviewState, o.BoardColumn = "accepted", "done"
	}
}

// discussionOverview 只投影真实聊天执行与等待状态，不生成交付或验收。
func (s *Store) discussionOverview(ctx context.Context, q queryer, th *api.Thread) error {
	turns, err := threadGenerationTurns(ctx, q, *th)
	if err != nil {
		return err
	}
	o := &api.ThreadOverview{ExecutionState: "idle"}
	queued, running, failed, cancelled := threadTurnCounts(turns)
	if queued+running == 0 && len(turns) > 0 {
		turns = turns[len(turns)-1:]
		queued, running, failed, cancelled = threadTurnCounts(turns)
	}
	applyThreadExecution(o, turns, queued, running, failed, cancelled)
	if unknownThreadTurns(turns) > 0 {
		o.ExecutionState = "unknown"
	}
	if err = applyThreadWait(ctx, q, *th, o); err != nil {
		return err
	}
	o.BoardColumn = ""
	th.Overview = o
	return nil
}
