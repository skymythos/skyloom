package skybotpersonal

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	resource "github.com/SkyMythos-ai/fusion-harness/contracts/skybotpersonal/v1"
	"github.com/jackc/pgx/v5"
)

var modelIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)

func validModelID(id string) bool { return modelIDPattern.MatchString(id) }

// Claim 领取同一设备上最早的待执行指令。已领取的指令永不自动重发。
func (s *Store) Claim(ctx context.Context, bearer string) (*Job, error) {
	var job *Job
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		enabled, err := lockSettings(ctx, tx)
		if err != nil {
			return err
		}
		state, err := prepareDevice(ctx, tx, bearer)
		if err != nil {
			return err
		}
		if !enabled {
			return nil
		}
		job, err = claimJob(ctx, tx, state)
		return err
	})
	return job, err
}

func prepareDevice(ctx context.Context, tx pgx.Tx, bearer string) (deviceState, error) {
	state, err := lockDevice(ctx, tx, bearer)
	if err != nil {
		return deviceState{}, err
	}
	if err = expireOwnerJobs(ctx, tx, state); err != nil {
		return deviceState{}, err
	}
	return state, touchDevice(ctx, tx, state)
}

func claimJob(ctx context.Context, tx pgx.Tx, state deviceState) (*Job, error) {
	job := Job{OwnerID: state.owner}
	err := tx.QueryRow(ctx, `SELECT j.id,j.kind,j.usage,j.runtime,j.model,j.prompt,j.workspace_id
		FROM skybot_personal_jobs j WHERE j.owner_id=$1 AND j.device_id=$2 AND j.state='queued'
		AND NOT EXISTS(SELECT 1 FROM skybot_personal_jobs a WHERE a.owner_id=$1 AND a.device_id=$2
		AND a.state IN ('running','canceling'))
		ORDER BY j.created_at,j.id LIMIT 1`, state.owner, state.id).Scan(&job.ID, &job.Kind, &job.Usage, &job.Runtime, &job.Model, &job.Prompt, &job.WorkspaceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE skybot_personal_jobs SET state='running',prompt='',lease_until=clock_timestamp()+$4::interval
		WHERE owner_id=$1 AND device_id=$2 AND id=$3`, state.owner, state.id, job.ID, presenceLifetime)
	return &job, err
}

// ActiveJob 返回当前设备持有的活跃指令归属，用于续租前重新校验 Workspace 权限。
func (s *Store) ActiveJob(ctx context.Context, bearer, jobID string) (*Job, error) {
	if len(bearer) != 43 {
		return nil, ErrUnauthorized
	}
	var job Job
	err := s.pool.QueryRow(ctx, `
		SELECT r.owner_id, COALESCE(j.id,''), COALESCE(j.workspace_id,''), COALESCE(j.usage,''), COALESCE(j.kind,'')
		FROM skybot_personal_runners r
		LEFT JOIN skybot_personal_jobs j ON j.owner_id=r.owner_id AND j.device_id=r.device_id AND j.id=$2
			AND j.state IN ('running','canceling') AND j.lease_until>clock_timestamp()
		WHERE r.token_hash=$1`, secretHash(bearer), jobID).Scan(&job.OwnerID, &job.ID, &job.WorkspaceID, &job.Usage, &job.Kind)
	if err != nil {
		return nil, noRows(err, ErrUnauthorized)
	}
	if job.ID == "" {
		return nil, nil
	}
	return &job, nil
}

// Heartbeat 续租本轮正在运行的指令，同时检查是否应停止本地执行。
func (s *Store) Heartbeat(ctx context.Context, bearer, jobID string) (bool, error) {
	canceled := true
	err := s.transaction(ctx, func(tx pgx.Tx) error {
		state, err := prepareDevice(ctx, tx, bearer)
		if err != nil {
			return err
		}
		var jobState string
		err = tx.QueryRow(ctx, `UPDATE skybot_personal_jobs SET lease_until=clock_timestamp()+$4::interval
			WHERE owner_id=$1 AND device_id=$2 AND id=$3 AND state IN ('running','canceling')
			RETURNING state`, state.owner, state.id, jobID, presenceLifetime).Scan(&jobState)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		canceled = jobState != "running"
		return err
	})
	return canceled, err
}

// Complete 保存已签发给当前设备的结果，连接指令只写入脱敏投影。
func (s *Store) Complete(ctx context.Context, bearer, jobID string, result Completion) error {
	return s.transaction(ctx, func(tx pgx.Tx) error {
		state, err := prepareDevice(ctx, tx, bearer)
		if err != nil {
			return err
		}
		return completeJob(ctx, tx, state, jobID, result)
	})
}

func completeJob(ctx context.Context, tx pgx.Tx, state deviceState, jobID string, result Completion) error {
	var kind, jobState string
	err := tx.QueryRow(ctx, `SELECT kind,state FROM skybot_personal_jobs
		WHERE owner_id=$1 AND device_id=$2 AND id=$3`, state.owner, state.id, jobID).Scan(&kind, &jobState)
	if err != nil {
		return noRows(err, ErrNotFound)
	}
	if jobState == "finished" {
		// 已结束的结果不可改写；允许设备在响应丢失后重复确认。
		return nil
	}
	if jobState != "running" && jobState != "canceling" {
		return ErrConflict
	}
	result = normalizeCompletion(kind, jobState, result)
	if kind != KindInference {
		if err = updateConnectionProjection(ctx, tx, state, result); err != nil {
			return err
		}
	} else if err = updateResourceUsage(ctx, tx, state, result.Resources); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE skybot_personal_jobs SET state='finished',prompt='',result=$4::jsonb,finished_at=clock_timestamp()
		WHERE owner_id=$1 AND device_id=$2 AND id=$3`, state.owner, state.id, jobID, result)
	return err
}

func updateProjection(ctx context.Context, tx pgx.Tx, state deviceState, result Completion) error {
	models := result.Models
	if models == nil {
		models = []Model{}
	}
	resources := result.Resources
	if resources == nil {
		resources = []resource.Resource{}
	}
	_, err := tx.Exec(ctx, `UPDATE skybot_personal_runners SET connected=$3,models=$4::jsonb,public_error=$5,resources=$6::jsonb
		WHERE owner_id=$1 AND device_id=$2`, state.owner, state.id, result.Connected, models, result.Error, resources)
	return err
}

func normalizeCompletion(kind, jobState string, result Completion) Completion {
	if jobState == "canceling" {
		return Completion{Error: "canceled"}
	}
	if !result.OK {
		return Completion{Error: publicError(result.Error, kind), Resources: normalizeResources(result.Resources)}
	}
	if kind == KindInference {
		if strings.TrimSpace(result.Reply) == "" || len(result.Reply) > 1<<20 {
			return Completion{Error: "execution_failed"}
		}
		return Completion{OK: true, Reply: result.Reply, Resources: normalizeResources(result.Resources)}
	}
	if kind == KindConnect && !result.Connected {
		return Completion{Error: "authorization_failed"}
	}
	resources := normalizeResources(result.Resources)
	models := snapshotModels(result.Models, resources)
	return Completion{OK: true, Connected: snapshotConnected(models, resources, result.Connected), Models: models, Resources: resources}
}

func publicError(code, kind string) string {
	switch code {
	case "canceled", "unauthorized", "runner_offline", "unsupported_model", "authorization_failed", "revocation_unconfirmed", "execution_failed",
		"catalog_unavailable", "runtime_unavailable", "authorization_required", "inference_failed", "reply_too_large", "invalid_job":
		return code
	}
	if kind == KindConnect {
		return "authorization_failed"
	}
	if kind == KindDisconnect {
		return "revocation_unconfirmed"
	}
	return "execution_failed"
}

func normalizeModels(input []Model) []Model {
	if len(input) > 128 {
		input = input[:128]
	}
	result := make([]Model, 0, len(input))
	seen := make(map[string]bool)
	for _, m := range input {
		model, valid := canonicalModel(m)
		if valid && !seen[model.ID] {
			result = append(result, model)
			seen[model.ID] = true
		}
	}
	return result
}

func canonicalModel(m Model) (Model, bool) {
	if !validModelID(m.ID) || len(m.DisplayName) > 192 {
		return Model{}, false
	}
	model := Model{ID: m.ID, DisplayName: m.DisplayName, ResourceID: m.ResourceID}
	if runtime, ok := resource.NativeRuntime(m.ID); ok {
		return canonicalNativeModel(m, runtime)
	}
	if strings.HasPrefix(m.ID, "native:") || m.ResourceID != "" && m.ResourceID != "chatgpt-subscription" {
		return Model{}, false
	}
	if slices.Contains(m.Runtimes, RuntimePi) {
		model.Runtimes = append(model.Runtimes, RuntimePi)
	}
	if slices.Contains(m.Runtimes, RuntimeCodex) {
		model.Runtimes = append(model.Runtimes, RuntimeCodex)
	}
	return model, len(model.Runtimes) > 0
}

func canonicalNativeModel(model Model, runtime string) (Model, bool) {
	resourceID, _, _ := resource.ParseNativeModelID(model.ID)
	if model.ResourceID != resourceID || !slices.Contains(model.Runtimes, runtime) {
		return Model{}, false
	}
	model.Runtimes = []string{runtime}
	return model, true
}
