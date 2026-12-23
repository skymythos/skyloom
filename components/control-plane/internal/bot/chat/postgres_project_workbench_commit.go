package workspaceagent

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/jackc/pgx/v5"
)

func (r *PostgresRepository) CommitWorkbench(ctx context.Context, old workbenchRecord, s api.ProjectWorkbenchSnapshot, sources []api.ProjectSourceEvent, dispatchCursor uint64) (api.ProjectWorkbenchSnapshot, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return s, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err = checkProjectWriteTx(ctx, tx, projectScope(old.Target.UserID, old.Target.Scope.WorkspaceID, old.Target.Scope.ProjectID)); err != nil {
		return s, err
	}
	current, err := readWorkbenchRecord(ctx, tx, old.Target, true)
	if err != nil {
		return s, err
	}
	if !current.matchesCommit(old, s.Scope) {
		return current.Snapshot, ErrConflict
	}
	events, signature, err := prepareWorkbenchEvents(ctx, tx, &current, &s, sources)
	if err != nil {
		return s, err
	}
	if err = persistWorkbenchProjection(ctx, tx, current, s, events, signature, dispatchCursor, old.claimExpiry()); err != nil {
		return s, err
	}
	return s, tx.Commit(ctx)
}

func (current workbenchRecord) matchesCommit(old workbenchRecord, scope api.ProjectWorkbenchScope) bool {
	if current.Version != old.Version || current.Target.Scope.Key != old.Target.Scope.Key || scope.Key != current.Target.Scope.Key {
		return false
	}
	if !old.claimed {
		return true
	}
	return current.Target.Scope == old.Target.Scope && scope == current.Target.Scope && current.refreshedAt.Equal(old.refreshedAt)
}

// prepareWorkbenchEvents 仍在已锁定目标的同一事务内处理代次重置与去重。
func prepareWorkbenchEvents(ctx context.Context, tx pgx.Tx, current *workbenchRecord, s *api.ProjectWorkbenchSnapshot, sources []api.ProjectSourceEvent) ([]api.ProjectWorkbenchEvent, string, error) {
	changedScope := current.Snapshot.Scope.Key != s.Scope.Key
	if changedScope {
		if _, err := tx.Exec(ctx, `DELETE FROM workspace_agent_project_workbench_events WHERE scope_id=$1`, current.Target.ID); err != nil {
			return nil, "", err
		}
		current.RetainedAfter = current.Snapshot.Watermark
	}
	signature := workbenchSignature(*s)
	events, err := newWorkbenchEvents(ctx, tx, current.Target.ID, s.Scope.Key, sources, current.Snapshot.Watermark)
	if err != nil {
		return nil, "", err
	}
	if signature != current.Signature || changedScope {
		seq := current.Snapshot.Watermark + uint64(len(events)) + 1
		events = append(events, api.ProjectWorkbenchEvent{SchemaVersion: 1, ScopeKey: s.Scope.Key, ProjectSequence: seq, EventID: dispatchHash([]any{current.Target.ID, current.Version + 1, signature}), Type: "projection.updated", OccurredAt: s.ObservedAt, CausationID: "projection:" + signature})
	}
	s.Watermark = current.Snapshot.Watermark + uint64(len(events))
	if len(events) > 0 {
		events[len(events)-1].Snapshot = s
	}
	return events, signature, nil
}
func persistWorkbenchProjection(ctx context.Context, tx pgx.Tx, current workbenchRecord, s api.ProjectWorkbenchSnapshot, events []api.ProjectWorkbenchEvent, signature string, dispatchCursor uint64, expiry *time.Time) error {
	if err := writeWorkbenchEvents(ctx, tx, current.Target.ID, events); err != nil {
		return err
	}
	retained := current.RetainedAfter
	if s.Watermark > 1024 && s.Watermark-1024 > retained {
		retained = s.Watermark - 1024
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE workspace_agent_project_workbenches SET snapshot=$2,version=version+1,sequence=$3,source_cursor=$4,dispatch_cursor=$5,signature=$6,retained_after=$7,
	refreshed_at=GREATEST(refreshed_at,clock_timestamp()) WHERE id=$1
	AND ($8::timestamptz IS NULL OR (refreshed_at=$8 AND refreshed_at>clock_timestamp()))`, current.Target.ID, data, s.Watermark, s.SourceCursor, dispatchCursor, signature, retained, expiry)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConflict
	}
	_, err = tx.Exec(ctx, `DELETE FROM workspace_agent_project_workbench_events WHERE scope_id=$1 AND sequence<=$2`, current.Target.ID, retained)
	return err
}

func newWorkbenchEvents(ctx context.Context, tx pgx.Tx, id, key string, sources []api.ProjectSourceEvent, after uint64) ([]api.ProjectWorkbenchEvent, error) {
	events := []api.ProjectWorkbenchEvent{}
	seen := map[string]bool{}
	// 兼容升级前 Runner 日志中的遥测；推进 source_cursor，但不消耗业务序列。
	for _, source := range sources {
		if source.Type == "runtime.usage" {
			continue
		}
		if source.SchemaVersion != 1 || source.EventID == "" || source.Type == "" {
			return nil, ErrInvalid
		}
		if seen[source.EventID] {
			continue
		}
		seen[source.EventID] = true
		events = append(events, api.ProjectWorkbenchEvent{SchemaVersion: 1, ScopeKey: key, EventID: source.EventID, Type: source.Type, OccurredAt: source.OccurredAt, CausationID: source.CausationID, ThreadID: source.ThreadID, ThreadRevision: source.ThreadRevision, Generation: source.ExecutionGeneration, WorkItemID: source.WorkItemID, TurnID: source.TurnID})
	}
	if err := excludeRetainedWorkbenchCauses(ctx, tx, id, key+":", events, seen); err != nil {
		return nil, err
	}
	events = slices.DeleteFunc(events, func(event api.ProjectWorkbenchEvent) bool { return !seen[event.EventID] })
	for i := range events {
		events[i].ProjectSequence = after + uint64(i) + 1
	}
	return events, nil
}

const workbenchCauseLookupLimit = 1024

func excludeRetainedWorkbenchCauses(ctx context.Context, tx pgx.Tx, id, prefix string, events []api.ProjectWorkbenchEvent, seen map[string]bool) error {
	// 单条增量沿用等值查询，避免在满窗口上为一个键聚合数组。
	if len(events) == 1 {
		eventID := events[0].EventID
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_agent_project_workbench_events WHERE scope_id=$1 AND cause=$2)`, id, prefix+eventID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			delete(seen, eventID)
		}
		return nil
	}
	causes := make([]string, 0, min(len(events), workbenchCauseLookupLimit))
	for batch := range slices.Chunk(events, workbenchCauseLookupLimit) {
		causes = causes[:0]
		for _, event := range batch {
			causes = append(causes, prefix+event.EventID)
		}
		var retained []string
		if err := tx.QueryRow(ctx, `SELECT array_agg(cause) FROM workspace_agent_project_workbench_events WHERE scope_id=$1 AND cause=ANY($2::text[])`, id, causes).Scan(&retained); err != nil {
			return err
		}
		for _, cause := range retained {
			delete(seen, strings.TrimPrefix(cause, prefix))
		}
	}
	return nil
}

func writeWorkbenchEvents(ctx context.Context, tx pgx.Tx, id string, events []api.ProjectWorkbenchEvent) error {
	if len(events) == 0 {
		return nil
	}
	row := func(i int) ([]any, error) {
		event := events[i]
		data, err := json.Marshal(event)
		return []any{id, event.ProjectSequence, event.ScopeKey + ":" + event.EventID, data}, err
	}
	if len(events) == 1 {
		values, err := row(0)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO workspace_agent_project_workbench_events(scope_id,sequence,cause,document) VALUES($1,$2,$3,$4)`, values...)
		return err
	}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"workspace_agent_project_workbench_events"}, []string{"scope_id", "sequence", "cause", "document"}, pgx.CopyFromSlice(len(events), row))
	return err
}
