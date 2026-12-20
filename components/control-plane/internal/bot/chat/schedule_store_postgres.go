package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/schedule"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const scheduleSelectColumns = `s.id, s.user_id, s.workspace_id, s.project_id, s.conversation_id, s.name,
	s.schedule_kind, s.status, s.cron_expr, s.run_at, s.until_at, s.schedule_spec_json, s.timezone, s.prompt,
	s.session_mode, s.auto_archive, s.action_mode, s.max_duration_seconds, s.model_authored_prompt, s.completed_reason,
	s.runtime_id, s.model_gateway_id, s.model_id, s.enabled, s.generation, s.grace_seconds, s.retention_keep_runs,
	s.capture_memory, s.next_run_at, s.last_run_at, s.last_status, s.last_error,
	COALESCE((SELECT COUNT(*) FROM skybot_schedule_runs r WHERE r.schedule_id = s.id AND r.triage_state = 'pending_review' AND r.read_at IS NULL), 0),
	COALESCE((SELECT r.id FROM skybot_schedule_runs r WHERE r.schedule_id = s.id AND r.status IN ('claimed','waking','running') ORDER BY r.started_at DESC LIMIT 1), ''),
	COALESCE((SELECT r.inbox_title FROM skybot_schedule_runs r WHERE r.schedule_id = s.id AND r.status IN ('completed','failed') ORDER BY r.started_at DESC LIMIT 1), ''),
	COALESCE((SELECT r.inbox_summary FROM skybot_schedule_runs r WHERE r.schedule_id = s.id AND r.status IN ('completed','failed') ORDER BY r.started_at DESC LIMIT 1), ''),
	COALESCE((SELECT r.outcome FROM skybot_schedule_runs r WHERE r.schedule_id = s.id AND r.status IN ('completed','failed') ORDER BY r.started_at DESC LIMIT 1), ''),
	s.created_at, s.updated_at`

const scheduleRunSelectColumns = `id, schedule_id, user_id, workspace_id, generation, idempotency_key,
	scheduled_for, collapsed_count, status, conversation_id, turn_id, sandbox_generation, last_heartbeat_at,
	outcome, triage_state, inbox_title, inbox_summary, read_at, archived_at,
	error_code, error_message, started_at, finished_at, input_message_id, schedule_snapshot, dispatch_started_at, next_check_at, cancel_requested_at, cancel_reason`

// PostgresScheduleStore 基于 PostgreSQL 与短事务 FOR UPDATE SKIP LOCKED 管理多副本定时抢占与 Inbox 投影。
type PostgresScheduleStore struct {
	pool       *pgxpool.Pool
	notifierMu sync.RWMutex
	notifier   SkybotScheduleRunNotifier
}

// NewPostgresScheduleStore 创建基于 pgxpool 的个人定时任务存储。
func NewPostgresScheduleStore(pool *pgxpool.Pool) (*PostgresScheduleStore, error) {
	if pool == nil {
		return nil, ErrInvalid
	}
	return &PostgresScheduleStore{pool: pool}, nil
}

func scanSchedule(row scanner) (SkybotSchedule, error) {
	var s SkybotSchedule
	var kind, status, sessionMode, actionMode, latestOutcome string
	var spec []byte
	err := row.Scan(
		&s.ID, &s.UserID, &s.WorkspaceID, &s.ProjectID, &s.ConversationID, &s.Name,
		&kind, &status, &s.CronExpr, &s.RunAt, &s.UntilAt, &spec, &s.Timezone, &s.Prompt,
		&sessionMode, &s.AutoArchive, &actionMode, &s.MaxDurationSeconds, &s.ModelAuthoredPrompt, &s.CompletedReason,
		&s.RuntimeID, &s.ModelGatewayID, &s.ModelID, &s.Enabled, &s.Generation, &s.GraceSeconds, &s.RetentionKeepRuns,
		&s.CaptureMemory, &s.NextRunAt, &s.LastRunAt, &s.LastStatus, &s.LastError,
		&s.UnreadCount, &s.ActiveRunID, &s.LatestRunTitle, &s.LatestRunSummary, &latestOutcome,
		&s.CreatedAt, &s.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SkybotSchedule{}, ErrScheduleNotFound
	}
	s.ScheduleKind = SkybotScheduleKind(kind)
	s.Status = SkybotScheduleStatus(status)
	s.SessionMode = SkybotScheduleSessionMode(sessionMode)
	s.ActionMode = ActionMode(actionMode)
	if latestOutcome != "" && latestOutcome != string(ScheduleOutcomeNone) {
		s.LatestRunOutcome = ScheduleRunOutcome(latestOutcome)
	}
	if len(spec) > 0 {
		s.ScheduleSpec = json.RawMessage(spec)
	}
	return s, err
}

func scanScheduleRun(row scanner) (SkybotScheduleRun, error) {
	var r SkybotScheduleRun
	var status, outcome, triage string
	var sandboxGen int64
	var snapshot []byte
	err := row.Scan(
		&r.ID, &r.ScheduleID, &r.UserID, &r.WorkspaceID, &r.Generation, &r.IdempotencyKey,
		&r.ScheduledFor, &r.CollapsedCount, &status, &r.ConversationID, &r.TurnID, &sandboxGen, &r.LastHeartbeatAt,
		&outcome, &triage, &r.InboxTitle, &r.InboxSummary, &r.ReadAt, &r.ArchivedAt,
		&r.ErrorCode, &r.ErrorMessage, &r.StartedAt, &r.FinishedAt, &r.InputMessageID, &snapshot, &r.DispatchStartedAt, &r.NextCheckAt, &r.CancelRequestedAt, &r.CancelReason,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return SkybotScheduleRun{}, ErrScheduleNotFound
	}
	r.Status = SkybotScheduleRunStatus(status)
	r.Outcome = ScheduleRunOutcome(outcome)
	r.TriageState = ScheduleTriageState(triage)
	if sandboxGen > 0 {
		r.SandboxGeneration = uint64(sandboxGen)
	}
	if err == nil && len(snapshot) != 0 {
		err = json.Unmarshal(snapshot, &r.ScheduleSnapshot)
	}
	return r, err
}

func nullableJSON(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	return []byte(raw)
}

func (s *PostgresScheduleStore) Create(ctx context.Context, userID, workspaceID string, input SkybotScheduleInput, now time.Time) (SkybotSchedule, error) {
	clean, nextRun, err := ValidateScheduleInput(input, now)
	if err != nil {
		return SkybotSchedule{}, err
	}
	id, err := newID("skybot-sched-")
	if err != nil {
		return SkybotSchedule{}, err
	}
	status := ScheduleStatusPaused
	var nextPtr *time.Time
	if clean.Enabled {
		status = ScheduleStatusActive
		nextPtr = &nextRun
	}
	nowUTC := now.UTC()
	_, err = s.pool.Exec(ctx, `INSERT INTO skybot_schedules (
		id, user_id, workspace_id, project_id, conversation_id, name,
		schedule_kind, status, cron_expr, run_at, until_at, schedule_spec_json, timezone, prompt,
		session_mode, auto_archive, action_mode, max_duration_seconds, model_authored_prompt,
		runtime_id, model_gateway_id, model_id, enabled, generation, grace_seconds, retention_keep_runs,
		capture_memory, next_run_at, created_at, updated_at
	) VALUES (
		$1,$2,$3,$4,$5,$6,
		$7,$8,$9,$10,$11,$12,$13,$14,
		$15,$16,$17,$18,$19,
		$20,$21,$22,$23,1,$24,$25,
		$26,$27,$28,$28
	)`,
		id, userID, workspaceID, clean.ProjectID, clean.ConversationID, clean.Name,
		string(clean.ScheduleKind), string(status), clean.CronExpr, clean.RunAt, clean.UntilAt, nullableJSON(clean.ScheduleSpec), clean.Timezone, clean.Prompt,
		string(clean.SessionMode), clean.AutoArchive, string(clean.ActionMode), clean.MaxDurationSeconds, clean.ModelAuthoredPrompt,
		clean.RuntimeID, clean.ModelGatewayID, clean.ModelID, clean.Enabled, clean.GraceSeconds, clean.RetentionKeepRuns,
		clean.CaptureMemory, nextPtr, nowUTC)
	if err != nil {
		return SkybotSchedule{}, err
	}
	return s.Get(ctx, userID, workspaceID, id)
}

func (s *PostgresScheduleStore) Get(ctx context.Context, userID, workspaceID, scheduleID string) (SkybotSchedule, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+scheduleSelectColumns+` FROM skybot_schedules s WHERE s.id=$1 AND s.user_id=$2 AND s.workspace_id=$3 AND s.deleted_at IS NULL`, scheduleID, userID, workspaceID)
	return scanSchedule(row)
}

func (s *PostgresScheduleStore) GetByID(ctx context.Context, scheduleID string) (SkybotSchedule, error) {
	row := s.pool.QueryRow(ctx, `SELECT `+scheduleSelectColumns+` FROM skybot_schedules s WHERE s.id=$1 AND s.deleted_at IS NULL`, scheduleID)
	return scanSchedule(row)
}

func (s *PostgresScheduleStore) List(ctx context.Context, userID, workspaceID string) ([]SkybotSchedule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+scheduleSelectColumns+` FROM skybot_schedules s WHERE s.user_id=$1 AND s.workspace_id=$2 AND s.deleted_at IS NULL ORDER BY s.created_at DESC`, userID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SkybotSchedule, 0)
	for rows.Next() {
		item, scanErr := scanSchedule(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PostgresScheduleStore) Update(ctx context.Context, userID, workspaceID, scheduleID string, input SkybotScheduleInput, now time.Time) (SkybotSchedule, error) {
	clean, nextRun, err := ValidateScheduleInput(input, now)
	if err != nil {
		return SkybotSchedule{}, err
	}
	status := ScheduleStatusPaused
	var nextPtr *time.Time
	if clean.Enabled {
		status = ScheduleStatusActive
		nextPtr = &nextRun
	}
	tag, err := s.pool.Exec(ctx, `UPDATE skybot_schedules SET
		project_id=$4, conversation_id=$5, name=$6, schedule_kind=$7, status=$8, cron_expr=$9,
		run_at=$10, until_at=$11, schedule_spec_json=$12, timezone=$13, prompt=$14,
		session_mode=$15, auto_archive=$16, action_mode=$17, max_duration_seconds=$18,
		runtime_id=$19, model_gateway_id=$20, model_id=$21, enabled=$22, completed_reason=CASE WHEN $22 THEN '' ELSE completed_reason END,
		generation=generation+1, grace_seconds=$23, retention_keep_runs=$24, capture_memory=$25,
		next_run_at=$26, updated_at=$27
		WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL`,
		scheduleID, userID, workspaceID, clean.ProjectID, clean.ConversationID, clean.Name, string(clean.ScheduleKind), string(status), clean.CronExpr,
		clean.RunAt, clean.UntilAt, nullableJSON(clean.ScheduleSpec), clean.Timezone, clean.Prompt,
		string(clean.SessionMode), clean.AutoArchive, string(clean.ActionMode), clean.MaxDurationSeconds,
		clean.RuntimeID, clean.ModelGatewayID, clean.ModelID, clean.Enabled,
		clean.GraceSeconds, clean.RetentionKeepRuns, clean.CaptureMemory, nextPtr, now.UTC())
	if err != nil {
		return SkybotSchedule{}, err
	}
	if tag.RowsAffected() == 0 {
		return SkybotSchedule{}, ErrScheduleNotFound
	}
	return s.Get(ctx, userID, workspaceID, scheduleID)
}

func (s *PostgresScheduleStore) Complete(ctx context.Context, userID, workspaceID, scheduleID, reason string, now time.Time) (SkybotSchedule, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE skybot_schedules SET
		status='completed', enabled=FALSE, next_run_at=NULL, completed_reason=$4, generation=generation+1, updated_at=$5
		WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL`,
		scheduleID, userID, workspaceID, strings.TrimSpace(reason), now.UTC())
	if err != nil {
		return SkybotSchedule{}, err
	}
	if tag.RowsAffected() == 0 {
		return SkybotSchedule{}, ErrScheduleNotFound
	}
	return s.Get(ctx, userID, workspaceID, scheduleID)
}

func (s *PostgresScheduleStore) Delete(ctx context.Context, userID, workspaceID, scheduleID string, now time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE skybot_schedules SET status='deleted', enabled=FALSE, next_run_at=NULL, deleted_at=$4, updated_at=$4 WHERE id=$1 AND user_id=$2 AND workspace_id=$3 AND deleted_at IS NULL`, scheduleID, userID, workspaceID, now.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrScheduleNotFound
	}
	return nil
}

// ClaimDue 使用短事务 FOR UPDATE SKIP LOCKED 抢占到期调度，立即提交释放行锁后再交由后台异步派发。
func (s *PostgresScheduleStore) ClaimDue(ctx context.Context, now time.Time, limit int) ([]ClaimedScheduleRun, error) {
	if limit <= 0 {
		limit = 32
	}
	nowUTC := now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	due, err := queryDueSchedulesTx(ctx, tx, nowUTC, limit)
	if err != nil {
		return nil, err
	}
	claimed := make([]ClaimedScheduleRun, 0, len(due))
	for _, item := range due {
		res, ok, claimErr := claimScheduleTx(ctx, tx, item, nowUTC)
		if claimErr != nil {
			return nil, claimErr
		}
		if ok {
			claimed = append(claimed, res)
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return claimed, nil
}

func queryDueSchedulesTx(ctx context.Context, tx pgx.Tx, nowUTC time.Time, limit int) ([]SkybotSchedule, error) {
	rows, err := tx.Query(ctx, `SELECT `+scheduleSelectColumns+` FROM skybot_schedules s
		WHERE s.enabled = TRUE AND s.status = 'active' AND s.deleted_at IS NULL AND s.next_run_at IS NOT NULL AND s.next_run_at <= $1
		ORDER BY s.next_run_at ASC, s.id ASC LIMIT $2 FOR UPDATE OF s SKIP LOCKED`, nowUTC, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SkybotSchedule, 0, limit)
	for rows.Next() {
		item, scanErr := scanSchedule(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func claimScheduleTx(ctx context.Context, tx pgx.Tx, item SkybotSchedule, nowUTC time.Time) (ClaimedScheduleRun, bool, error) {
	scheduledFor := item.NextRunAt.UTC()
	nextPtr, collapsed, completed, err := ComputeNextScheduleFire(item, scheduledFor, nowUTC)
	if err != nil {
		_, execErr := tx.Exec(ctx, `UPDATE skybot_schedules SET status='paused', enabled=FALSE, next_run_at=NULL, last_status='failed', last_error='invalid schedule configuration', updated_at=$2 WHERE id=$1`, item.ID, nowUTC)
		return ClaimedScheduleRun{}, false, execErr
	}
	applyNextFireState(&item, nextPtr, completed, nowUTC)
	if _, err = tx.Exec(ctx, `UPDATE skybot_schedules SET status=$2, enabled=$3, next_run_at=$4, completed_reason=$5, updated_at=$6 WHERE id=$1`,
		item.ID, string(item.Status), item.Enabled, item.NextRunAt, item.CompletedReason, nowUTC); err != nil {
		return ClaimedScheduleRun{}, false, err
	}
	return insertClaimedRunTx(ctx, tx, item, scheduledFor, collapsed, nowUTC)
}

func insertClaimedRunTx(ctx context.Context, tx pgx.Tx, item SkybotSchedule, scheduledFor time.Time, collapsed int, nowUTC time.Time) (ClaimedScheduleRun, bool, error) {
	var inFlight bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM skybot_schedule_runs WHERE schedule_id=$1 AND status IN ('claimed','waking','running'))`, item.ID).Scan(&inFlight); err != nil {
		return ClaimedScheduleRun{}, false, err
	}
	runID, err := newID("skybot-srun-")
	if err != nil {
		return ClaimedScheduleRun{}, false, err
	}
	if inFlight {
		idem := ScheduleIdempotencyKey(item.ID, item.Generation, scheduledFor) + ":skip:" + runID
		_, err = tx.Exec(ctx, `INSERT INTO skybot_schedule_runs (id, schedule_id, user_id, workspace_id, generation, idempotency_key, scheduled_for, collapsed_count, status, started_at, finished_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'skipped_running',$9,$9)`, runID, item.ID, item.UserID, item.WorkspaceID, item.Generation, idem, scheduledFor, collapsed, nowUTC)
		return ClaimedScheduleRun{}, false, err
	}
	idem := ScheduleIdempotencyKey(item.ID, item.Generation, scheduledFor)
	run, err := scanScheduleRun(tx.QueryRow(ctx, `INSERT INTO skybot_schedule_runs (id, schedule_id, user_id, workspace_id, generation, idempotency_key, scheduled_for, collapsed_count, status, last_heartbeat_at, started_at, schedule_snapshot, next_check_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'claimed',$9,$9,$10,$11) RETURNING `+scheduleRunSelectColumns,
		runID, item.ID, item.UserID, item.WorkspaceID, item.Generation, idem, scheduledFor, collapsed, nowUTC, item, nowUTC.Add(schedule.ClaimLease)))
	if err != nil {
		return ClaimedScheduleRun{}, false, err
	}
	return ClaimedScheduleRun{Schedule: item, Run: run}, true, nil
}

func (s *PostgresScheduleStore) ClaimManual(ctx context.Context, userID, workspaceID, scheduleID string, now time.Time) (ClaimedScheduleRun, error) {
	nowUTC := now.UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ClaimedScheduleRun{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	item, err := scanSchedule(tx.QueryRow(ctx, `SELECT `+scheduleSelectColumns+` FROM skybot_schedules s WHERE s.id=$1 AND s.user_id=$2 AND s.workspace_id=$3 AND s.deleted_at IS NULL FOR UPDATE OF s`, scheduleID, userID, workspaceID))
	if err != nil {
		return ClaimedScheduleRun{}, err
	}
	var inFlight bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM skybot_schedule_runs WHERE schedule_id=$1 AND status IN ('claimed','waking','running'))`, item.ID).Scan(&inFlight); err != nil {
		return ClaimedScheduleRun{}, err
	}
	if inFlight {
		return ClaimedScheduleRun{}, ErrScheduleConflict
	}
	runID, err := newID("skybot-srun-")
	if err != nil {
		return ClaimedScheduleRun{}, err
	}
	idem := "skybot-schedule-manual:" + item.ID + ":" + runID
	run, err := scanScheduleRun(tx.QueryRow(ctx, `INSERT INTO skybot_schedule_runs (id, schedule_id, user_id, workspace_id, generation, idempotency_key, scheduled_for, collapsed_count, status, last_heartbeat_at, started_at, schedule_snapshot, next_check_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,0,'claimed',$7,$7,$8,$9) RETURNING `+scheduleRunSelectColumns,
		runID, item.ID, item.UserID, item.WorkspaceID, item.Generation, idem, nowUTC, item, nowUTC.Add(schedule.ClaimLease)))
	if err != nil {
		return ClaimedScheduleRun{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ClaimedScheduleRun{}, err
	}
	return ClaimedScheduleRun{Schedule: item, Run: run}, nil
}
