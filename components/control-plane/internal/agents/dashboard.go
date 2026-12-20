package agentsservice

import (
	"context"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/jackc/pgx/v5"
)

func (s *Service) Dashboard(ctx context.Context, p iam.Principal, workspace, period string) (automation.Dashboard, error) {
	if !allowed(p, workspace, false) {
		return automation.Dashboard{}, ErrForbidden
	}
	var duration time.Duration
	switch period {
	case "24h":
		duration = 24 * time.Hour
	case "7d":
		duration = 7 * 24 * time.Hour
	case "30d":
		duration = 30 * 24 * time.Hour
	default:
		return automation.Dashboard{}, ErrInvalid
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	return s.Store.Dashboard(ctx, workspace, now.Add(-duration), now)
}

func (s PostgresStore) Dashboard(ctx context.Context, workspace string, since, now time.Time) (automation.Dashboard, error) {
	result := automation.Dashboard{Since: since, GeneratedAt: now, RecentRuns: []automation.Run{}, RecentFailures: []automation.Run{}}
	tx, err := s.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `SELECT
 (SELECT count(*) FROM cowork_dag_definitions WHERE workspace_id=$1 AND deleted_at IS NULL),
 (SELECT count(DISTINCT definition_id) FROM cowork_dag_revisions WHERE workspace_id=$1),
 (SELECT count(*) FROM cowork_dag_runs WHERE workspace_id=$1 AND status IN ('queued','running','canceling','waiting'))`, workspace).Scan(&result.Definitions, &result.PublishedDefinitions, &result.ActiveRuns)
	if err != nil {
		return result, err
	}
	const selected = ` FROM cowork_dag_runs WHERE workspace_id=$1 AND (body->>'createdAt')::timestamptz >= $2 AND (body->>'createdAt')::timestamptz < $3`
	err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE status='succeeded'),count(*) FILTER(WHERE status='failed'),count(*) FILTER(WHERE status='canceled'),count(*) FILTER(WHERE status='queued'),count(*) FILTER(WHERE status='running'),count(*) FILTER(WHERE status='canceling'),
 avg(extract(epoch FROM ((body->>'updatedAt')::timestamptz-(body->>'createdAt')::timestamptz))*1000) FILTER(WHERE status IN ('succeeded','failed') AND (body->>'updatedAt')::timestamptz >= (body->>'createdAt')::timestamptz)`+selected, workspace, since, now).Scan(&result.Total, &result.Succeeded, &result.Failed, &result.Canceled, &result.Queued, &result.Running, &result.Canceling, &result.AverageDurationMS)
	if err != nil {
		return result, err
	}
	step := 24 * time.Hour
	if now.Sub(since) <= 24*time.Hour {
		step = time.Hour
	}
	for t := since; t.Before(now); t = t.Add(step) {
		result.Trend = append(result.Trend, automation.DashboardBucket{Start: t})
	}
	rows, err := tx.Query(ctx, `SELECT floor(extract(epoch FROM ((body->>'createdAt')::timestamptz-$2::timestamptz))/$4)::integer,count(*),count(*) FILTER(WHERE status='succeeded'),count(*) FILTER(WHERE status='failed')`+selected+` GROUP BY 1`, workspace, since, now, step.Seconds())
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var i, total, success, failed int
		if err = rows.Scan(&i, &total, &success, &failed); err != nil {
			rows.Close()
			return result, err
		}
		if i >= 0 && i < len(result.Trend) {
			result.Trend[i].Total = total
			result.Trend[i].Succeeded = success
			result.Trend[i].Failed = failed
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return result, err
	}
	for _, failedOnly := range []bool{false, true} {
		clause := ""
		if failedOnly {
			clause = " AND status='failed'"
		}
		rows, err = tx.Query(ctx, `SELECT body - 'inputs' - 'userMessage' - 'nodes' - 'observations' - 'usage' - 'activeMillis'`+selected+clause+` ORDER BY (body->>'createdAt')::timestamptz DESC,id DESC LIMIT 6`, workspace, since, now)
		if err != nil {
			return result, err
		}
		values, readErr := listJSON[automation.Run](rows)
		rows.Close()
		if readErr != nil {
			return result, readErr
		}
		// Return stable empty collections, while keeping input and node payloads private.
		for i := range values {
			values[i].Inputs = map[string]any{}
			values[i].Nodes = []automation.NodeResult{}
		}
		if failedOnly {
			result.RecentFailures = values
		} else {
			result.RecentRuns = values
		}
	}
	return result, tx.Commit(ctx)
}
