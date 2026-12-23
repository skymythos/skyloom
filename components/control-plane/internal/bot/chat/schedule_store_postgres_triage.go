package workspaceagent

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"
	"github.com/jackc/pgx/v5"
)

func formatSandboxGenerationBigInt(gen uint64) string {
	return strconv.FormatUint(min(gen, math.MaxInt64), 10)
}

func (s *PostgresScheduleStore) MarkRunDispatched(ctx context.Context, runID string, status SkybotScheduleRunStatus, conversationID, turnID, inputMessageID string, sandboxGen uint64, heartbeatAt time.Time) error {
	var scheduleID string
	err := s.pool.QueryRow(ctx, `UPDATE skybot_schedule_runs SET
		status=$2,
		conversation_id=CASE WHEN $3<>'' THEN $3 ELSE conversation_id END,
		turn_id=CASE WHEN $4<>'' THEN $4 ELSE turn_id END,
		sandbox_generation=CASE WHEN $5::bigint>0 THEN $5::bigint ELSE sandbox_generation END,
		last_heartbeat_at=$6, next_check_at=$6,
		input_message_id=CASE WHEN $7<>'' THEN $7 ELSE input_message_id END,
		error_code=CASE WHEN error_code='schedule.dispatch_outcome_unknown' THEN '' ELSE error_code END,
		error_message=CASE WHEN error_code='schedule.dispatch_outcome_unknown' THEN '' ELSE error_message END,
		inbox_summary=CASE WHEN error_code='schedule.dispatch_outcome_unknown' THEN '' ELSE inbox_summary END,
		triage_state=CASE WHEN error_code='schedule.dispatch_outcome_unknown' THEN 'none' ELSE triage_state END
		WHERE id=$1 AND
			(status='claimed' OR (status IN ('waking','running') AND conversation_id=$3 AND (turn_id=$4 OR (input_message_id=$7 AND $7<>''))))
			AND (input_message_id='' OR input_message_id=$7)
			RETURNING schedule_id`,
		runID, string(status), conversationID, turnID, formatSandboxGenerationBigInt(sandboxGen), heartbeatAt.UTC(), inputMessageID).Scan(&scheduleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE skybot_schedules SET last_status=$2, updated_at=$3 WHERE id=$1`, scheduleID, string(status), heartbeatAt.UTC())
	return err
}

func (s *PostgresScheduleStore) MarkRunRunningByTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string, sandboxGen uint64, heartbeatAt time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE skybot_schedule_runs SET
		status='running',
		sandbox_generation=CASE WHEN $5::bigint>0 THEN $5::bigint ELSE sandbox_generation END,
		last_heartbeat_at=$6
		WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND turn_id=$4 AND status IN ('claimed','waking','running')`,
		userID, workspaceID, conversationID, turnID, formatSandboxGenerationBigInt(sandboxGen), heartbeatAt.UTC())
	return err
}

func (s *PostgresScheduleStore) TouchRunHeartbeat(ctx context.Context, runID string, heartbeatAt time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE skybot_schedule_runs SET last_heartbeat_at=$2 WHERE id=$1 AND status IN ('claimed','waking','running')`, runID, heartbeatAt.UTC())
	return err
}

func (s *PostgresScheduleStore) FinalizeRun(ctx context.Context, runID string, result ScheduleRunFinalize) error {
	_, err := s.finalizeScheduleRun(ctx, runID, result, ScheduleRunReportSource{})
	return err
}

func (s *PostgresScheduleStore) finalizeScheduleRun(ctx context.Context, runID string, result ScheduleRunFinalize, source ScheduleRunReportSource) (bool, error) {
	fin := result.FinishedAt.UTC()
	if fin.IsZero() {
		fin = time.Now().UTC()
	}
	triage := normalizeFinalTriage(result.Status, result.Outcome, result.TriageState)
	var archivedAt *time.Time
	if triage == ScheduleTriageArchived {
		archivedAt = &fin
	}
	summary := TruncateInboxSummary(result.InboxSummary)
	var scheduleID string
	err := s.pool.QueryRow(ctx, `UPDATE skybot_schedule_runs SET
		status=$2, outcome=$3, triage_state=$4,
		inbox_title=CASE WHEN $5<>'' THEN $5 ELSE inbox_title END,
		inbox_summary=CASE WHEN $6<>'' THEN $6 ELSE inbox_summary END,
		error_code=$7, error_message=$8, finished_at=COALESCE($9, finished_at),
		archived_at=COALESCE($10, archived_at)
		WHERE id=$1 AND (status IN ('claimed','waking','running'))
			AND (NOT $11 OR (status='claimed' AND dispatch_started_at IS NULL AND cancel_requested_at IS NULL))
			AND ($12='' OR (turn_id=$12 AND input_message_id=$13))
		RETURNING schedule_id`,
		runID, string(result.Status), string(result.Outcome), string(triage),
		strings.TrimSpace(result.InboxTitle), summary, result.ErrorCode, result.ErrorMessage, fin, archivedAt, result.RequireUnstarted, source.TurnID, source.MessageID).Scan(&scheduleID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = s.pool.Exec(ctx, `UPDATE skybot_schedules SET last_status=$2, last_error=$3, last_run_at=$4, updated_at=$4 WHERE id=$1`,
		scheduleID, string(result.Status), result.ErrorMessage, fin)
	if err == nil {
		s.notifyRunFinalized(ctx, scheduleID, runID, result)
	}
	return true, err
}

func (s *PostgresScheduleStore) FinalizeRunByTurn(ctx context.Context, userID, workspaceID, conversationID, turnID string, result ScheduleRunFinalize) error {
	var runID string
	err := s.pool.QueryRow(ctx, `SELECT id FROM skybot_schedule_runs
		WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND turn_id=$4 AND status IN ('claimed','waking','running')
		ORDER BY started_at DESC LIMIT 1`, userID, workspaceID, conversationID, turnID).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.FinalizeRun(ctx, runID, result)
}

func (s *PostgresScheduleStore) RecordRunReport(ctx context.Context, source ScheduleRunReportSource, report ScheduleRunReport, now time.Time) (SkybotScheduleRun, error) {
	if !source.Valid() {
		return SkybotScheduleRun{}, ErrInvalid
	}
	var autoArchive bool
	err := s.pool.QueryRow(ctx, `SELECT COALESCE((r.schedule_snapshot->>'autoArchive')::boolean, s.auto_archive)
		FROM skybot_schedule_runs r JOIN skybot_schedules s ON s.id=r.schedule_id
		WHERE r.id=$1 AND r.user_id=$2 AND r.workspace_id=$3 AND r.conversation_id=$4 AND r.turn_id=$5 AND r.input_message_id=$6`,
		source.RunID, source.UserID, source.WorkspaceID, source.ConversationID, source.TurnID, source.MessageID).Scan(&autoArchive)
	if errors.Is(err, pgx.ErrNoRows) {
		return SkybotScheduleRun{}, ErrScheduleNotFound
	}
	if err != nil {
		return SkybotScheduleRun{}, err
	}
	result := reportedScheduleRun(report, autoArchive, now)
	updated, err := s.finalizeScheduleRun(ctx, source.RunID, result, source)
	if err != nil {
		return SkybotScheduleRun{}, err
	}
	run, err := scanScheduleRun(s.pool.QueryRow(ctx, `SELECT `+scheduleRunSelectColumns+` FROM skybot_schedule_runs WHERE id=$1`, source.RunID))
	if err != nil {
		return SkybotScheduleRun{}, err
	}
	if !updated && (!source.Matches(run) || !matchesScheduleReport(run, result)) {
		return SkybotScheduleRun{}, ErrScheduleConflict
	}
	return run, nil
}

func (s *PostgresScheduleStore) ActiveRunForSchedule(ctx context.Context, userID, workspaceID, scheduleID string) (SkybotScheduleRun, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+scheduleRunSelectColumns+` FROM skybot_schedule_runs
		WHERE schedule_id=$1 AND user_id=$2 AND workspace_id=$3 AND status IN ('claimed','waking','running')
		ORDER BY started_at DESC LIMIT 1`, scheduleID, userID, workspaceID)
	return scanScheduleRun(row)
}

func (s *PostgresScheduleStore) ListRuns(ctx context.Context, userID, workspaceID, scheduleID string, limit int) ([]SkybotScheduleRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if _, err := s.Get(ctx, userID, workspaceID, scheduleID); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+scheduleRunSelectColumns+` FROM skybot_schedule_runs WHERE schedule_id=$1 AND user_id=$2 ORDER BY started_at DESC LIMIT $3`, scheduleID, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectScheduleRuns(rows, limit)
}

func collectScheduleRuns(rows pgx.Rows, capHint int) ([]SkybotScheduleRun, error) {
	out := make([]SkybotScheduleRun, 0, capHint)
	for rows.Next() {
		item, err := scanScheduleRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PostgresScheduleStore) ListTriage(ctx context.Context, userID, workspaceID, filter string, limit int) (SkybotScheduleTriagePage, error) {
	if limit <= 0 || limit > 100 {
		limit = 40
	}
	var unread int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM skybot_schedule_runs WHERE workspace_id=$1 AND user_id=$2 AND triage_state='pending_review' AND read_at IS NULL`, workspaceID, userID).Scan(&unread); err != nil {
		return SkybotScheduleTriagePage{}, err
	}
	whereClause := `r.triage_state IN ('pending_review','read')`
	switch filter {
	case "unread":
		whereClause = `r.triage_state = 'pending_review' AND r.read_at IS NULL`
	case "archived":
		whereClause = `r.triage_state = 'archived'`
	}
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.schedule_id, r.user_id, r.workspace_id, r.generation, r.idempotency_key,
		r.scheduled_for, r.collapsed_count, r.status, r.conversation_id, r.turn_id, r.sandbox_generation, r.last_heartbeat_at,
		r.outcome, r.triage_state, r.inbox_title, r.inbox_summary, r.read_at, r.archived_at,
		r.error_code, r.error_message, r.started_at, r.finished_at, s.name, s.session_mode
		FROM skybot_schedule_runs r
		JOIN skybot_schedules s ON s.id = r.schedule_id
		WHERE r.workspace_id=$1 AND r.user_id=$2 AND `+whereClause+`
		ORDER BY r.started_at DESC LIMIT $3`, workspaceID, userID, limit)
	if err != nil {
		return SkybotScheduleTriagePage{}, err
	}
	defer rows.Close()
	items, err := collectTriageItems(rows, limit)
	if err != nil {
		return SkybotScheduleTriagePage{}, err
	}
	return SkybotScheduleTriagePage{Items: items, UnreadCount: unread}, nil
}

func collectTriageItems(rows pgx.Rows, capHint int) ([]SkybotScheduleTriageItem, error) {
	items := make([]SkybotScheduleTriageItem, 0, capHint)
	for rows.Next() {
		var r SkybotScheduleRun
		var status, outcome, triage, schedName, sessionMode string
		var sandboxGen int64
		if err := rows.Scan(
			&r.ID, &r.ScheduleID, &r.UserID, &r.WorkspaceID, &r.Generation, &r.IdempotencyKey,
			&r.ScheduledFor, &r.CollapsedCount, &status, &r.ConversationID, &r.TurnID, &sandboxGen, &r.LastHeartbeatAt,
			&outcome, &triage, &r.InboxTitle, &r.InboxSummary, &r.ReadAt, &r.ArchivedAt,
			&r.ErrorCode, &r.ErrorMessage, &r.StartedAt, &r.FinishedAt, &schedName, &sessionMode,
		); err != nil {
			return nil, err
		}
		r.Status, r.Outcome, r.TriageState = SkybotScheduleRunStatus(status), ScheduleRunOutcome(outcome), ScheduleTriageState(triage)
		if sandboxGen > 0 {
			r.SandboxGeneration = uint64(sandboxGen)
		}
		items = append(items, SkybotScheduleTriageItem{Run: r, ScheduleName: schedName, SessionMode: SkybotScheduleSessionMode(sessionMode)})
	}
	return items, rows.Err()
}

func (s *PostgresScheduleStore) MarkRunRead(ctx context.Context, userID, workspaceID, runID string, read bool, now time.Time) (SkybotScheduleRun, error) {
	nowUTC := now.UTC()
	var row pgx.Row
	if read {
		row = s.pool.QueryRow(ctx, `UPDATE skybot_schedule_runs SET
			triage_state=CASE WHEN triage_state='pending_review' THEN 'read' ELSE triage_state END,
			read_at=COALESCE(read_at, $4)
			WHERE id=$1 AND user_id=$2 AND workspace_id=$3 RETURNING `+scheduleRunSelectColumns,
			runID, userID, workspaceID, nowUTC)
	} else {
		row = s.pool.QueryRow(ctx, `UPDATE skybot_schedule_runs SET
			triage_state=CASE WHEN triage_state<>'archived' THEN 'pending_review' ELSE triage_state END,
			read_at=CASE WHEN triage_state<>'archived' THEN NULL ELSE read_at END
			WHERE id=$1 AND user_id=$2 AND workspace_id=$3 RETURNING `+scheduleRunSelectColumns,
			runID, userID, workspaceID)
	}
	return scanScheduleRun(row)
}

func (s *PostgresScheduleStore) MarkConversationRunsRead(ctx context.Context, userID, workspaceID, conversationID string, now time.Time) (int, error) {
	if strings.TrimSpace(conversationID) == "" {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE skybot_schedule_runs SET triage_state='read', read_at=$4
		WHERE user_id=$1 AND workspace_id=$2 AND conversation_id=$3 AND triage_state='pending_review' AND read_at IS NULL`,
		userID, workspaceID, conversationID, now.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *PostgresScheduleStore) ArchiveRun(ctx context.Context, userID, workspaceID, runID string, now time.Time) (SkybotScheduleRun, error) {
	existing, err := scanScheduleRun(s.pool.QueryRow(ctx, `SELECT `+scheduleRunSelectColumns+` FROM skybot_schedule_runs WHERE id=$1 AND user_id=$2 AND workspace_id=$3`, runID, userID, workspaceID))
	if err != nil {
		return SkybotScheduleRun{}, err
	}
	if existing.Status == ScheduleRunFailed || existing.Outcome == ScheduleOutcomeFailed {
		return SkybotScheduleRun{}, ErrScheduleFailureArchive
	}
	nowUTC := now.UTC()
	return scanScheduleRun(s.pool.QueryRow(ctx, `UPDATE skybot_schedule_runs SET
		triage_state='archived', archived_at=$4, read_at=COALESCE(read_at, $4)
		WHERE id=$1 AND user_id=$2 AND workspace_id=$3 RETURNING `+scheduleRunSelectColumns,
		runID, userID, workspaceID, nowUTC))
}

const (
	batchMarkReadByIDsSQL = `UPDATE skybot_schedule_runs SET
		triage_state='read', read_at=COALESCE(read_at, $3)
		WHERE user_id=$1 AND workspace_id=$2 AND id = ANY($4::text[])
		AND triage_state='pending_review' AND read_at IS NULL`
	batchMarkReadAllSQL = `UPDATE skybot_schedule_runs SET
		triage_state='read', read_at=COALESCE(read_at, $3)
		WHERE user_id=$1 AND workspace_id=$2
		AND triage_state='pending_review' AND read_at IS NULL`
	// 批量归档绝不触碰失败记录，确保失败告警永远不被隐藏。
	batchArchiveByIDsSQL = `UPDATE skybot_schedule_runs SET
		triage_state='archived', archived_at=$3, read_at=COALESCE(read_at, $3)
		WHERE user_id=$1 AND workspace_id=$2 AND id = ANY($4::text[])
		AND status<>'failed' AND outcome<>'failed'
		AND triage_state IN ('pending_review','read')`
	batchArchiveAllSQL = `UPDATE skybot_schedule_runs SET
		triage_state='archived', archived_at=$3, read_at=COALESCE(read_at, $3)
		WHERE user_id=$1 AND workspace_id=$2
		AND status<>'failed' AND outcome<>'failed'
		AND triage_state IN ('pending_review','read')`
)

func (s *PostgresScheduleStore) BatchTriageRuns(ctx context.Context, userID, workspaceID, action string, runIDs []string, now time.Time) (int, error) {
	cleanIDs := cleanScheduleRunIDs(runIDs)
	nowUTC := now.UTC()
	switch action {
	case "mark_read":
		return s.execBatchTriage(ctx, batchMarkReadByIDsSQL, batchMarkReadAllSQL, userID, workspaceID, cleanIDs, nowUTC)
	case "archive":
		return s.execBatchTriage(ctx, batchArchiveByIDsSQL, batchArchiveAllSQL, userID, workspaceID, cleanIDs, nowUTC)
	default:
		return 0, ErrInvalid
	}
}

func cleanScheduleRunIDs(runIDs []string) []string {
	cleanIDs := make([]string, 0, len(runIDs))
	for _, id := range runIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			cleanIDs = append(cleanIDs, trimmed)
		}
	}
	return cleanIDs
}

func (s *PostgresScheduleStore) execBatchTriage(ctx context.Context, byIDsSQL, allSQL, userID, workspaceID string, cleanIDs []string, nowUTC time.Time) (int, error) {
	if len(cleanIDs) > 0 {
		tag, err := s.pool.Exec(ctx, byIDsSQL, userID, workspaceID, nowUTC, cleanIDs)
		if err != nil {
			return 0, err
		}
		return int(tag.RowsAffected()), nil
	}
	tag, err := s.pool.Exec(ctx, allSQL, userID, workspaceID, nowUTC)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

func (s *PostgresScheduleStore) ClaimRunsForCheck(ctx context.Context, now time.Time, limit int) ([]SkybotScheduleRun, error) {
	if limit <= 0 || limit > 200 {
		limit = defaultReconcileBatchSize
	}
	rows, err := s.pool.Query(ctx, `WITH due AS (
		SELECT id, COALESCE(next_check_at, started_at) AS check_at
		FROM skybot_schedule_runs
		WHERE status IN ('claimed','waking','running') AND COALESCE(next_check_at, started_at)<=$1
		ORDER BY check_at, id LIMIT $2 FOR UPDATE SKIP LOCKED
	), claimed AS (
		UPDATE skybot_schedule_runs r SET next_check_at=$3
		FROM due WHERE r.id=due.id RETURNING r.*, due.check_at
	)
	SELECT `+scheduleRunSelectColumns+` FROM claimed ORDER BY check_at, id`, now.UTC(), limit, now.UTC().Add(schedule.CheckLease))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectScheduleRuns(rows, limit)
}

func (s *PostgresScheduleStore) BeginRunDispatch(ctx context.Context, runID string, sandboxGen uint64, at time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE skybot_schedule_runs
		SET dispatch_started_at=$2, next_check_at=$3, sandbox_generation=$4::bigint
		WHERE id=$1 AND status='claimed' AND schedule_snapshot IS NOT NULL
			AND dispatch_started_at IS NULL AND cancel_requested_at IS NULL
			AND EXISTS (SELECT 1 FROM skybot_schedules s WHERE s.id=skybot_schedule_runs.schedule_id
				AND s.generation=skybot_schedule_runs.generation AND s.deleted_at IS NULL
                AND (s.status<>'paused' OR (skybot_schedule_runs.schedule_snapshot->>'status'='paused'
                    AND skybot_schedule_runs.idempotency_key='skybot-schedule-manual:'||s.id||':'||skybot_schedule_runs.id))
				FOR SHARE)`,
		runID, at.UTC(), at.UTC().Add(schedule.ClaimLease), formatSandboxGenerationBigInt(sandboxGen))
	return tag.RowsAffected() > 0, err
}

func (s *PostgresScheduleStore) SetRunNeedsReview(ctx context.Context, runID string, code, message string) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE skybot_schedule_runs
		SET error_code=$2, error_message=$3, inbox_summary=$3,
			triage_state='pending_review', read_at=NULL, archived_at=NULL
		WHERE id=$1 AND status IN ('claimed','waking','running') AND error_code<>$2
			AND cancel_requested_at IS NULL`, runID, code, message)
	return tag.RowsAffected() > 0, err
}

func (s *PostgresScheduleStore) RequestRunCancellation(ctx context.Context, runID string, reason schedule.CancelReason, at time.Time) (SkybotScheduleRun, error) {
	return scanScheduleRun(s.pool.QueryRow(ctx, `UPDATE skybot_schedule_runs SET
		cancel_requested_at=COALESCE(cancel_requested_at,$2),
		cancel_reason=CASE WHEN cancel_requested_at IS NULL THEN $3 ELSE cancel_reason END,
		error_code='schedule.cancel_pending',
		error_message='取消请求已记录，正在核对执行结果。'
		WHERE id=$1 AND status IN ('claimed','waking','running')
		RETURNING `+scheduleRunSelectColumns, runID, at.UTC(), string(reason)))
}
