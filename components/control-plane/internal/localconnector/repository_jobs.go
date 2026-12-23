package localconnector

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/locksession"
	"github.com/jackc/pgx/v5"
)

const jobColumns = "job_id, user_id::text, workspace_id, conversation_id, turn_id, directory_id, command, args_json, args_sha256, state, exit_code, stdout_tail, stderr_tail, error_message, revision, lease_until, created_at, updated_at"

func scanJob(row interface{ Scan(...any) error }) (Job, error) {
	var j Job
	var rawArgs []byte
	err := row.Scan(
		&j.JobID, &j.UserID, &j.WorkspaceID, &j.ConversationID, &j.TurnID, &j.DirectoryID,
		&j.Command, &rawArgs, &j.ArgsSHA256, &j.State, &j.ExitCode,
		&j.StdoutTail, &j.StderrTail, &j.ErrorMessage, &j.Revision, &j.LeaseUntil,
		&j.CreatedAt, &j.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Job{}, ErrJobNotFound
		}
		return Job{}, err
	}
	if len(rawArgs) > 0 {
		_ = json.Unmarshal(rawArgs, &j.Args)
	}
	if j.Args == nil {
		j.Args = []string{}
	}
	return j, nil
}

func (r *PostgresRepository) CreateOrAttachJob(ctx context.Context, job Job, now time.Time) (Job, error) {
	argsJSON, err := json.Marshal(cloneStrings(job.Args))
	if err != nil {
		return Job{}, err
	}
	q := locksession.Query(ctx, r.pool)
	row := q.QueryRow(ctx,
		"INSERT INTO local_connector_jobs(job_id, user_id, workspace_id, conversation_id, turn_id, directory_id, command, args_json, args_sha256, state, exit_code, stdout_tail, stderr_tail, error_message, revision, lease_until, created_at, updated_at) "+
			"VALUES($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 0, '', '', '', 1, $11, $12, $12) "+
			"ON CONFLICT (job_id) DO NOTHING RETURNING "+jobColumns,
		job.JobID, job.UserID, job.WorkspaceID, job.ConversationID, job.TurnID, job.DirectoryID,
		job.Command, argsJSON, job.ArgsSHA256, job.State, job.LeaseUntil, now,
	)
	inserted, scanErr := scanJob(row)
	if scanErr == nil {
		return inserted, nil
	}
	if !errors.Is(scanErr, ErrJobNotFound) {
		return Job{}, scanErr
	}
	existing, getErr := r.GetJob(ctx, job.UserID, job.JobID)
	if getErr != nil {
		return Job{}, ErrJobConflict
	}
	if !sameJobIdentity(existing, job) {
		return Job{}, ErrJobConflict
	}
	return existing, nil
}

func sameJobIdentity(a, b Job) bool {
	return a.UserID == b.UserID && a.TurnID == b.TurnID && a.DirectoryID == b.DirectoryID &&
		a.Command == b.Command && a.ArgsSHA256 == b.ArgsSHA256
}

func (r *PostgresRepository) FindActiveJob(ctx context.Context, userID, turnID, directoryID, command, argsSHA256 string) (Job, error) {
	return scanJob(locksession.Query(ctx, r.pool).QueryRow(ctx,
		"SELECT "+jobColumns+" FROM local_connector_jobs "+
			"WHERE user_id=$1 AND turn_id=$2 AND directory_id=$3 AND command=$4 AND args_sha256=$5 AND state IN ('waiting_online', 'running') "+
			"ORDER BY created_at DESC LIMIT 1",
		userID, turnID, directoryID, command, argsSHA256,
	))
}

func (r *PostgresRepository) GetJob(ctx context.Context, userID, jobID string) (Job, error) {
	return scanJob(locksession.Query(ctx, r.pool).QueryRow(ctx,
		"SELECT "+jobColumns+" FROM local_connector_jobs WHERE job_id=$1 AND user_id=$2",
		jobID, userID,
	))
}

func (r *PostgresRepository) ListJobs(ctx context.Context, userID string, filter JobListFilter) ([]Job, error) {
	limit := normalizeJobLimit(filter.Limit)
	rows, err := locksession.Query(ctx, r.pool).Query(ctx,
		"SELECT "+jobColumns+" FROM local_connector_jobs "+
			"WHERE user_id=$1 "+
			"AND ($2 = '' OR directory_id = $2) "+
			"AND ($3 = '' OR conversation_id = $3) "+
			"AND ($4 = '' OR turn_id = $4) "+
			"ORDER BY created_at DESC, job_id DESC LIMIT $5",
		userID, filter.DirectoryID, filter.ConversationID, filter.TurnID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Job, 0)
	for rows.Next() {
		job, scanErr := scanJob(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, job)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *PostgresRepository) ApplyJobStatus(ctx context.Context, userID string, payload JobStatusPayload, leaseTTL time.Duration, now time.Time) (Job, error) {
	if !validJobState(payload.State) {
		return Job{}, ErrInvalid
	}
	existing, err := r.GetJob(ctx, userID, payload.JobID)
	if err != nil {
		return Job{}, err
	}
	if err := validateStatusPayload(existing, payload); err != nil {
		return Job{}, err
	}
	if IsTerminalJobState(existing.State) {
		return existing, nil
	}
	var leaseUntil *time.Time
	if payload.State == JobStateRunning && leaseTTL > 0 {
		exp := now.Add(leaseTTL)
		leaseUntil = &exp
	}
	return scanJob(locksession.Query(ctx, r.pool).QueryRow(ctx,
		"UPDATE local_connector_jobs SET state=$3, exit_code=$4, stdout_tail=$5, stderr_tail=$6, error_message=$7, lease_until=$8, revision=revision+1, updated_at=$9 "+
			"WHERE job_id=$1 AND user_id=$2 AND state NOT IN ('succeeded', 'failed', 'cancelled') RETURNING "+jobColumns,
		payload.JobID, userID, payload.State, payload.ExitCode, payload.StdoutTail, payload.StderrTail, payload.ErrorMessage, leaseUntil, now,
	))
}

func validateStatusPayload(existing Job, payload JobStatusPayload) error {
	if payload.ArgsSHA256 != "" && existing.ArgsSHA256 != payload.ArgsSHA256 {
		return ErrJobConflict
	}
	if payload.WorkspaceID != "" && existing.DirectoryID != payload.WorkspaceID {
		return ErrJobConflict
	}
	if payload.Command != "" && existing.Command != payload.Command {
		return ErrJobConflict
	}
	return nil
}

func (r *PostgresRepository) CancelUserActiveJobs(ctx context.Context, userID, reason string, now time.Time) error {
	_, err := locksession.Query(ctx, r.pool).Exec(ctx,
		"UPDATE local_connector_jobs SET state='cancelled', exit_code=-1, error_message=$2, lease_until=NULL, revision=revision+1, updated_at=$3 "+
			"WHERE user_id=$1 AND state IN ('waiting_online', 'running')",
		userID, reason, now,
	)
	return err
}
