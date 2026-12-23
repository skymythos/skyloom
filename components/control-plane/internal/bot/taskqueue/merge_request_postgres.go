package taskqueue

import (
	"context"
	"encoding/json"
	"errors"

	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	"github.com/jackc/pgx/v5"
)

func (s Store) Migrate(ctx context.Context) error {
	if s.Pool == nil {
		return errors.New("merge request PostgreSQL pool is unavailable")
	}
	_, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS work_merge_request_cache(workspace_id text NOT NULL, identity text NOT NULL, payload jsonb NOT NULL, next_attempt_at timestamptz NOT NULL, provider_updated_at timestamptz NOT NULL, PRIMARY KEY(workspace_id,identity))`)
	return err
}

// MergeRequestSources 复用 Task 权威快照的 generation 选择；禁止从过期 inline JSON 猜测发布结果。
func (s Store) MergeRequestSources(ctx context.Context, workspace, project string) ([]MergeRequestSource, error) {
	if s.Pool == nil {
		return nil, errors.New("merge request PostgreSQL pool is unavailable")
	}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, `SELECT task_id,coalesce(payload->'request'->>'createdByUserId','') FROM task_orchestration_records WHERE workspace_id=$1 AND ($2='' OR payload->'request'->>'projectId'=$2) ORDER BY task_id`, workspace, project)
	if err != nil {
		return nil, err
	}
	ids, owners, err := scanMergeRequestOwners(rows)
	if err != nil {
		return nil, err
	}
	snapshots, err := remotetask.QueueSnapshots(ctx, tx, workspace, ids)
	if err != nil {
		return nil, err
	}
	result := []MergeRequestSource{}
	for _, id := range ids {
		snapshot, ok := snapshots[id]
		if !ok {
			return nil, errors.New("merge request task snapshot missing")
		}
		mr := snapshot.MergeRequest
		if mr == nil {
			continue
		}
		result = append(result, MergeRequestSource{TaskID: id, Repository: snapshot.Repository, CreatedByUserID: owners[id], ConnectorID: snapshot.Git.ConnectorID, Provider: mr.Provider, URL: mr.URL, Number: mr.Number})
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return result, nil
}
func scanMergeRequestOwners(rows pgx.Rows) ([]string, map[string]string, error) {
	defer rows.Close()
	ids := []string{}
	owners := map[string]string{}
	for rows.Next() {
		var id, owner string
		if err := rows.Scan(&id, &owner); err != nil {
			return nil, nil, err
		}
		ids = append(ids, id)
		owners[id] = owner
	}
	return ids, owners, rows.Err()
}

func (s Store) ReadMergeRequestCache(ctx context.Context, workspace, key string) (MergeRequestCache, bool, error) {
	var data []byte
	var result MergeRequestCache
	err := s.Pool.QueryRow(ctx, `SELECT payload,next_attempt_at,provider_updated_at FROM work_merge_request_cache WHERE workspace_id=$1 AND identity=$2`, workspace, key).Scan(&data, &result.NextAttemptAt, &result.ProviderUpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return result, false, nil
	}
	if err != nil {
		return result, false, err
	}
	if err = json.Unmarshal(data, &result.Item); err != nil {
		return result, false, err
	}
	return result, true, nil
}
func (s Store) SaveMergeRequestCache(ctx context.Context, workspace, key string, value MergeRequestCache) error {
	data, err := json.Marshal(value.Item)
	if err != nil {
		return err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO work_merge_request_cache(workspace_id,identity,payload,next_attempt_at,provider_updated_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(workspace_id,identity) DO UPDATE SET payload=excluded.payload,next_attempt_at=excluded.next_attempt_at,provider_updated_at=excluded.provider_updated_at WHERE work_merge_request_cache.provider_updated_at <= excluded.provider_updated_at AND coalesce((work_merge_request_cache.payload->>'observedAt')::timestamptz,'-infinity') <= coalesce((excluded.payload->>'observedAt')::timestamptz,'-infinity')`, workspace, key, data, value.NextAttemptAt, value.ProviderUpdatedAt)
	return err
}
