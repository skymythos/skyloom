package agentsservice

import (
	"context"
	"encoding/json"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// MigrateFacts 复用保存的 Worker journal 补回历史有效耗时，旧汇总明确标记为 legacy。
func (s PostgresStore) MigrateFacts(ctx context.Context, store observability.FactStore) error {
	if flows, ok := store.(flowFactStore); ok {
		if err := flows.EnsureFlowFacts(ctx); err != nil {
			return err
		}
	}
	checkpoint, err := prepareFactMigrationCheckpoints(ctx, store)
	if err != nil {
		return err
	}
	after := factMigrationCursor{}
	for {
		batch, err := s.observationMigrationBatch(ctx, after)
		if err != nil {
			return err
		}
		if len(batch) == 0 {
			return nil
		}
		if err = migrateFactBatch(ctx, store, checkpoint, batch); err != nil {
			return err
		}
		last := batch[len(batch)-1].run
		after = factMigrationCursor{id: last.ID, workspace: last.WorkspaceID}
	}
}

func (s PostgresStore) observationMigrationBatch(ctx context.Context, after factMigrationCursor) ([]factMigrationRun, error) {
	rows, err := s.Pool.Query(ctx, `SELECT r.workspace_id,r.id,r.body,j.record#>'{run,projection,run}',COALESCE(md5(j.record::text),'') FROM cowork_dag_runs r LEFT JOIN cowork_run_journals j ON j.workspace_id=r.workspace_id AND j.run_id=r.id WHERE (r.id,r.workspace_id)>($1,$2) ORDER BY r.id,r.workspace_id LIMIT 100`, after.id, after.workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []factMigrationRun
	for rows.Next() {
		var raw, worker []byte
		var workspace, id, journalDigest string
		if err := rows.Scan(&workspace, &id, &raw, &worker, &journalDigest); err != nil {
			return nil, err
		}
		run, err := decodeMigrationRun(raw, worker)
		if err != nil {
			return nil, err
		}
		if run.ID != id || run.WorkspaceID != workspace {
			return nil, ErrInvalid
		}
		fingerprint, err := factMigrationFingerprint(raw, worker, journalDigest)
		if err != nil {
			return nil, err
		}
		result = append(result, factMigrationRun{run: run, fingerprint: fingerprint})
	}
	return result, rows.Err()
}

func decodeMigrationRun(raw, worker []byte) (automation.Run, error) {
	var run automation.Run
	if err := json.Unmarshal(raw, &run); err != nil {
		return automation.Run{}, err
	}
	if len(worker) > 0 {
		var source automation.Run
		if err := json.Unmarshal(worker, &source); err != nil {
			return automation.Run{}, err
		}
		if runGeneration(source) == runGeneration(run) && source.ActiveMillis > run.ActiveMillis {
			run.ActiveMillis = source.ActiveMillis
			if !source.UpdatedAt.IsZero() {
				run.UpdatedAt = source.UpdatedAt
			}
		}
	}
	return run, nil
}
