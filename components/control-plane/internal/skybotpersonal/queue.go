package skybotpersonal

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
	"github.com/jackc/pgx/v5"
)

func (s *Store) Submit(ctx context.Context, owner string, request Inference) (Job, error) {
	if !validInference(request) {
		return Job{}, ErrInvalid
	}
	retiredAdmission := s.retired && !request.canonical
	var job Job
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		enabled, err := lockSettings(ctx, tx)
		if err != nil {
			return err
		}
		state, err := lockOwner(ctx, tx, owner)
		if err != nil {
			if retiredAdmission && errors.Is(err, ErrUnavailable) {
				return ErrRetired
			}
			return err
		}
		existing, err := previousRequest(ctx, tx, owner, request)
		if err != nil {
			return err
		}
		if existing != nil {
			job = *existing
			return nil
		}
		// Canonical Chat/Task 在正式受理前通过 CheckModel。旧记录沿用原设备等待回执。
		if retiredAdmission {
			return ErrRetired
		}
		if !enabled || !state.online || !state.connected || !supportsModel(state.models, request) {
			return ErrUnavailable
		}
		if err = expireOwnerJobs(ctx, tx, state); err != nil {
			return err
		}
		if err = admitInference(ctx, tx, state); err != nil {
			return err
		}
		job, err = enqueue(ctx, tx, state, Job{
			Kind: KindInference, WorkspaceID: request.WorkspaceID, Usage: request.Usage, Runtime: request.Runtime, Model: request.Model, Prompt: request.Prompt,
		}, request.IdempotencyKey, inferenceDigest(request))
		return err
	})
	return job, err
}

func previousRequest(ctx context.Context, tx pgx.Tx, owner string, request Inference) (*Job, error) {
	if request.IdempotencyKey == "" {
		return nil, nil
	}
	job := Job{OwnerID: owner, WorkspaceID: request.WorkspaceID, Kind: KindInference, Usage: request.Usage}
	var digest []byte
	err := tx.QueryRow(ctx, `SELECT id,runtime,model,request_digest FROM skybot_personal_jobs WHERE owner_id=$1 AND workspace_id=$2 AND usage=$3 AND idempotency_key=$4`,
		owner, request.WorkspaceID, request.Usage, request.IdempotencyKey).Scan(&job.ID, &job.Runtime, &job.Model, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(digest, inferenceDigest(request)) {
		return nil, ErrConflict
	}
	return &job, nil
}

func inferenceDigest(request Inference) []byte {
	return secretHash(request.Runtime + "\x00" + request.Model + "\x00" + request.Prompt)
}

func validInference(req Inference) bool {
	if strings.HasPrefix(req.IdempotencyKey, canonicalKeyPrefix) != req.canonical {
		return false
	}
	if !validInferenceInput(req) {
		return false
	}
	if strings.HasPrefix(req.Model, "native:") {
		return (req.Usage == UsageChat || req.Usage == UsageTask) && nativeSelection(req.Runtime, req.Model)
	}
	switch req.Usage {
	case UsageChat:
		return req.Runtime == RuntimePi
	case UsageTask:
		return req.Runtime == RuntimePi || req.Runtime == RuntimeCodex
	default:
		return false
	}
}

func validInferenceInput(req Inference) bool {
	if len(req.WorkspaceID) > 256 || len(req.IdempotencyKey) > 256 {
		return false
	}
	return strings.TrimSpace(req.Prompt) != "" && len(req.Prompt) <= 64<<10 && validModelID(req.Model)
}

func nativeSelection(runtime, model string) bool {
	selected, ok := resource.NativeRuntime(model)
	return ok && selected == runtime
}

func supportsModel(models []Model, request Inference) bool {
	for _, model := range models {
		if model.ID == request.Model && slices.Contains(model.Runtimes, request.Runtime) {
			return true
		}
	}
	return false
}

func admitInference(ctx context.Context, tx pgx.Tx, state deviceState) error {
	var pendingConnection bool
	var count int
	err := tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE kind<>'inference')>0
		FROM skybot_personal_jobs WHERE owner_id=$1 AND device_id=$2 AND state<>'finished'`, state.owner, state.id).Scan(&count, &pendingConnection)
	if err != nil {
		return err
	}
	if pendingConnection {
		return ErrUnavailable
	}
	if count >= 8 {
		return ErrConflict
	}
	return nil
}

// RequestConnection 只派发由配对账号明确发起的连接管理指令。
func (s *Store) RequestConnection(ctx context.Context, owner string, kind string) (Job, error) {
	if kind != KindConnect && kind != KindDisconnect && kind != KindRefresh {
		return Job{}, ErrInvalid
	}
	if s.retired && kind != KindDisconnect {
		return Job{}, ErrRetired
	}
	var job Job
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		if err := requireEnabled(ctx, tx); err != nil {
			return err
		}
		state, err := lockOwner(ctx, tx, owner)
		if err != nil {
			return err
		}
		if !state.online {
			return ErrUnavailable
		}
		job, err = stageConnection(ctx, tx, state, kind)
		return err
	})
	return job, err
}

func stageConnection(ctx context.Context, tx pgx.Tx, state deviceState, kind string) (Job, error) {
	if err := expireOwnerJobs(ctx, tx, state); err != nil {
		return Job{}, err
	}
	existing, err := connectionJob(ctx, tx, state)
	if err != nil {
		return Job{}, err
	}
	if existing != nil {
		if existing.Kind != kind {
			return Job{}, ErrConflict
		}
		return *existing, nil
	}
	if kind != KindRefresh {
		if err := freezeConnection(ctx, tx, state, kind); err != nil {
			return Job{}, err
		}
	}
	return enqueue(ctx, tx, state, Job{Kind: kind}, "", nil)
}

func connectionJob(ctx context.Context, tx pgx.Tx, state deviceState) (*Job, error) {
	var job Job
	err := tx.QueryRow(ctx, `SELECT id,kind FROM skybot_personal_jobs WHERE owner_id=$1 AND device_id=$2
		AND kind<>'inference' AND state<>'finished' LIMIT 1`, state.owner, state.id).Scan(&job.ID, &job.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &job, err
}

func freezeConnection(ctx context.Context, tx pgx.Tx, state deviceState, kind string) error {
	if _, err := tx.Exec(ctx, `UPDATE skybot_personal_jobs SET state='finished',prompt='',finished_at=clock_timestamp(),
		result='{"ok":false,"error":"connection_changed"}'
		WHERE owner_id=$1 AND device_id=$2 AND kind='inference' AND state='queued' AND model NOT LIKE 'native:%'`, state.owner, state.id); err != nil {
		return err
	}
	if kind == KindDisconnect {
		if _, err := tx.Exec(ctx, `UPDATE skybot_personal_jobs SET state='canceling'
			WHERE owner_id=$1 AND device_id=$2 AND kind='inference' AND state='running' AND model NOT LIKE 'native:%'`, state.owner, state.id); err != nil {
			return err
		}
	}
	models := nativeModels(state.models)
	_, err := tx.Exec(ctx, `UPDATE skybot_personal_runners SET connected=$2, models=$3::jsonb,public_error='',
		resources=(SELECT COALESCE(jsonb_agg(value),'[]') FROM jsonb_array_elements(resources) WHERE value->>'id'<>'chatgpt-subscription')
		WHERE owner_id=$1`, state.owner, len(models) > 0, models)
	return err
}

func nativeModels(models []Model) []Model {
	result := make([]Model, 0, len(models))
	for _, model := range models {
		if _, ok := resource.NativeRuntime(model.ID); ok {
			result = append(result, model)
		}
	}
	return result
}

func enqueue(ctx context.Context, tx pgx.Tx, state deviceState, job Job, key string, digest []byte) (Job, error) {
	job.OwnerID = state.owner
	job.ID = randomSecret(16)
	_, err := tx.Exec(ctx, `INSERT INTO skybot_personal_jobs(id,owner_id,device_id,kind,usage,runtime,model,prompt,queued_until,workspace_id,idempotency_key,request_digest)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,clock_timestamp()+$9::interval,$10,$11,$12)`, job.ID, state.owner, state.id, job.Kind, job.Usage,
		job.Runtime, job.Model, job.Prompt, pendingLifetime, job.WorkspaceID, key, digest)
	// 创建回执只返回引用，待执行内容仅通过设备凭据读取。
	job.Prompt = ""
	return job, err
}

func expireOwnerJobs(ctx context.Context, tx pgx.Tx, state deviceState) error {
	if _, err := tx.Exec(ctx, `WITH expired AS (
		UPDATE skybot_personal_jobs SET state='finished',finished_at=clock_timestamp(),prompt='',
			result='{"ok":false,"error":"runner_offline"}'
		WHERE owner_id=$1 AND device_id=$2 AND ((state='queued' AND queued_until<=clock_timestamp())
		OR (state IN ('running','canceling') AND lease_until<=clock_timestamp()))
		RETURNING kind
	)
	UPDATE skybot_personal_runners SET public_error='runner_offline'
	WHERE owner_id=$1 AND EXISTS (SELECT 1 FROM expired WHERE kind<>'inference')`, state.owner, state.id); err != nil {
		return err
	}
	return expireReceipts(ctx, tx, state.owner)
}

func expireReceipts(ctx context.Context, tx pgx.Tx, owner string) error {
	// Canonical records may be recovered after the receipt payload expires.
	// Keep the key and digest so recovery can never replay completed inference.
	_, err := tx.Exec(ctx, `WITH expired AS (
		DELETE FROM skybot_personal_jobs WHERE owner_id=$1 AND state='finished'
		AND finished_at<clock_timestamp()-interval '1 hour' AND idempotency_key NOT LIKE 'canonical:%'
	)
	UPDATE skybot_personal_jobs SET result='{"ok":false,"error":"receipt_expired"}'
	WHERE owner_id=$1 AND state='finished' AND finished_at<clock_timestamp()-interval '1 hour'
	AND idempotency_key LIKE 'canonical:%' AND result->>'error' IS DISTINCT FROM 'receipt_expired'`, owner)
	return err
}

// Wait 等待当前账号自己的结果。取消等待时立即返回，取消在途调用由 Cancel 负责。
func (s *Store) Wait(ctx context.Context, owner, jobID string) (Completion, error) {
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	for {
		result, err := s.readCompletion(ctx, owner, jobID)
		if err != nil {
			return Completion{}, err
		}
		if result != nil {
			return *result, nil
		}
		select {
		case <-ctx.Done():
			return Completion{}, ctx.Err()
		case <-ticker.C:
		}
	}
}

// Result 返回当前账号在当前 Workspace 的任务状态和已完成结果。
func (s *Store) Result(ctx context.Context, owner, workspaceID, jobID string) (string, Completion, error) {
	return s.jobResult(ctx, owner, &workspaceID, jobID)
}

func (s *Store) readCompletion(ctx context.Context, owner, jobID string) (*Completion, error) {
	state, result, err := s.jobResult(ctx, owner, nil, jobID)
	if state != "finished" || err != nil {
		return nil, err
	}
	return &result, nil
}

func (s *Store) jobResult(ctx context.Context, owner string, workspaceID *string, jobID string) (string, Completion, error) {
	var jobState string
	var result *Completion
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		state, err := lockOwner(ctx, tx, owner)
		if err != nil {
			return err
		}
		if err = expireOwnerJobs(ctx, tx, state); err != nil {
			return err
		}
		return noRows(tx.QueryRow(ctx, `SELECT state,result FROM skybot_personal_jobs
			WHERE owner_id=$1 AND device_id=$2 AND id=$3 AND ($4::text IS NULL OR workspace_id=$4)`, owner, state.id, jobID, workspaceID).Scan(&jobState, &result), ErrNotFound)
	})
	if result == nil {
		return jobState, Completion{}, err
	}
	return jobState, *result, err
}

// Cancel 终止尚未领取的指令，或向正在执行的设备发送取消信号。
func (s *Store) Cancel(ctx context.Context, owner, jobID string) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		state, err := lockOwner(ctx, tx, owner)
		if err != nil {
			return err
		}
		return cancelJob(ctx, tx, state, jobID)
	})
}

func cancelJob(ctx context.Context, tx pgx.Tx, state deviceState, jobID string) error {
	query := `UPDATE skybot_personal_jobs SET prompt='',
		state=CASE WHEN state='running' THEN 'canceling' WHEN state='queued' THEN 'finished' ELSE state END,
		finished_at=CASE WHEN state='queued' THEN clock_timestamp() ELSE finished_at END,
		result=CASE WHEN state='queued' THEN '{"ok":false,"error":"canceled"}'::jsonb ELSE result END
		WHERE owner_id=$1 AND device_id=$2 AND id=$3
		RETURNING id`
	var id string
	return noRows(tx.QueryRow(ctx, query, state.owner, state.id, jobID).Scan(&id), ErrNotFound)
}
