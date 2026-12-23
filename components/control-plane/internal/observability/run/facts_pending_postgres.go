package observabilityrun

import (
	"context"
	"encoding/json"
	"time"

	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
)

func factIdentity(f observation.Fact) string {
	return f.ID + "\x00" + f.At.UTC().Format(time.RFC3339Nano)
}

func (r *PostgresRepository) AppendFacts(ctx context.Context, id string, facts []observation.Fact) error {
	return r.changePendingFacts(ctx, id, func(existing []observation.Fact) []observation.Fact {
		seen := map[string]bool{}
		for _, fact := range existing {
			seen[factIdentity(fact)] = true
		}
		for _, fact := range facts {
			if !seen[factIdentity(fact)] {
				existing = append(existing, fact)
				seen[factIdentity(fact)] = true
			}
		}
		return existing
	})
}

func (r *PostgresRepository) AcknowledgeFacts(ctx context.Context, id string, facts []observation.Fact) error {
	return r.changePendingFacts(ctx, id, func(existing []observation.Fact) []observation.Fact {
		acked := map[string]bool{}
		for _, fact := range facts {
			acked[factIdentity(fact)] = true
		}
		var pending []observation.Fact
		for _, fact := range existing {
			if !acked[factIdentity(fact)] {
				pending = append(pending, fact)
			}
		}
		return pending
	})
}

func (r *PostgresRepository) changePendingFacts(ctx context.Context, id string, change func([]observation.Fact) []observation.Fact) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockRun(ctx, tx, id); err != nil {
		return err
	}
	run, err := scanRun(tx.QueryRow(ctx, `SELECT payload FROM observability_runs WHERE run_id=$1 FOR UPDATE`, id))
	if err != nil {
		return err
	}
	run.PendingFacts = change(run.PendingFacts)
	if err := writeRun(ctx, tx, run); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *PostgresRepository) PendingFacts(ctx context.Context) ([]Run, error) {
	rows, err := r.pool.Query(ctx, `SELECT payload FROM observability_runs WHERE jsonb_array_length(COALESCE(payload->'pendingFacts','[]'::jsonb))>0 ORDER BY started_at LIMIT 20`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Run
	for rows.Next() {
		var raw []byte
		var run Run
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &run); err != nil {
			return nil, err
		}
		result = append(result, run)
	}
	return result, rows.Err()
}
