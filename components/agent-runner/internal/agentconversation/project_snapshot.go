package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

func (s *Store) projectThreadSnapshotWithQueued(ctx context.Context, request api.Request) (api.ProjectThreadSnapshot, []string, error) {
	result := api.ProjectThreadSnapshot{SchemaVersion: 1, WorkspaceID: request.WorkspaceID,
		ProjectID: request.ProjectID, ParentConversationID: request.ConversationID,
		ObservedAt: time.Now().UTC(), Threads: []api.Thread{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return result, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.projectSourceScope(ctx, tx, request); err != nil {
		return result, nil, err
	}
	result.Watermark, err = sourceWatermark(ctx, tx, request.ProjectID)
	if err != nil {
		return result, nil, err
	}
	if result.Watermark > projectSourceRetention {
		result.RetainedAfter = result.Watermark - projectSourceRetention
	}
	result.Threads, err = s.snapshotThreads(ctx, tx, request)
	if err != nil {
		return result, nil, err
	}
	if err = s.snapshotProjectDispatches(ctx, tx, request, &result); err != nil {
		return result, nil, err
	}
	queued, err := projectQueuedTurnIDs(ctx, tx, request)
	if err != nil {
		return result, nil, err
	}
	result.Capacity.ProjectQueued = len(queued)
	result.Analytics, err = s.projectAnalytics(ctx, tx, request, result.Threads)
	if err != nil {
		return result, nil, err
	}
	return result, queued, tx.Commit()
}

func projectQueuedTurnIDs(ctx context.Context, tx *sql.Tx, request api.Request) (ids []string, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT t.id FROM turns t JOIN project_threads th ON th.id=t.conversation
		WHERE th.workspace=? AND th.project=? AND th.parent=? AND t.status='queued'`,
		request.WorkspaceID, request.ProjectID, request.ConversationID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	ids = []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	if err == nil {
		err = rows.Err()
	}
	return ids, err
}

func (s *Store) projectThreadAnalytics(ctx context.Context, request api.Request) (api.ProjectAnalytics, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.ProjectAnalytics{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.projectSourceScope(ctx, tx, request); err != nil {
		return api.ProjectAnalytics{}, err
	}
	threads, err := s.snapshotThreads(ctx, tx, request)
	if err != nil {
		return api.ProjectAnalytics{}, err
	}
	result, err := s.projectAnalytics(ctx, tx, request, threads)
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

func (s *Store) snapshotThreads(ctx context.Context, tx *sql.Tx, request api.Request) ([]api.Thread, error) {
	threads, err := s.readSnapshotThreads(ctx, tx, request)
	if err != nil {
		return nil, err
	}
	for index := range threads {
		if err = s.projectThreadOverview(ctx, tx, &threads[index]); err != nil {
			return nil, err
		}
		normalizeThreadRequiredArrays(&threads[index])
	}
	return threads, nil
}

func (s *Store) readSnapshotThreads(ctx context.Context, tx *sql.Tx, request api.Request) (threads []api.Thread, err error) {
	rows, err := tx.QueryContext(ctx, threadProjection+`WHERE th.workspace=? AND th.project=? AND (th.parent=? OR json_extract(th.document,'$.kind')='discussion') ORDER BY json_extract(th.document,'$.createdAt'),th.id`, request.WorkspaceID, request.ProjectID, request.ConversationID)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	threads = []api.Thread{}
	for rows.Next() {
		var raw []byte
		var thread api.Thread
		var active int
		var last string
		if err = rows.Scan(&raw, &active, &last); err != nil {
			break
		}
		if json.Unmarshal(raw, &thread) != nil || thread.Context.Project.UserID != s.owner {
			err = ErrInvalid
			break
		}
		thread.ActiveTurnCount, thread.LastTurnStatus = active, last
		threads = append(threads, thread)
	}
	if err == nil {
		err = rows.Err()
	}
	return threads, err
}

func normalizeThreadRequiredArrays(thread *api.Thread) {
	if thread.Kind == "" {
		thread.Kind = "execution"
	}
	if thread.Repositories == nil {
		thread.Repositories = []api.ThreadRepository{}
	}
	if thread.Context.Memories == nil {
		thread.Context.Memories = []api.ProjectMemory{}
	}
	if thread.Overview != nil && thread.Overview.LatestDelivery != nil && thread.Overview.LatestDelivery.Verification == nil {
		thread.Overview.LatestDelivery.Verification = []api.DeliveryVerification{}
	}
}

// snapshotProjectDispatches 与 Thread 和事件水位共用同一个读取事务。
func (s *Store) snapshotProjectDispatches(ctx context.Context, tx *sql.Tx, request api.Request, result *api.ProjectThreadSnapshot) error {
	authority, found, err := s.snapshotProjectDispatchAuthority(ctx, tx, request)
	if err != nil || !found {
		return err
	}
	records, err := dispatchRecords(ctx, tx, authority)
	if err != nil {
		return err
	}
	s.addProjectDispatchSnapshot(result, authority, records)
	return nil
}

func (s *Store) snapshotProjectDispatchAuthority(ctx context.Context, tx *sql.Tx, request api.Request) (api.ProjectDispatchAuthority, bool, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT document FROM project_dispatch_authorities WHERE workspace=? AND project=? AND parent=?`, request.WorkspaceID, request.ProjectID, request.ConversationID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return api.ProjectDispatchAuthority{}, false, nil
	}
	if err != nil {
		return api.ProjectDispatchAuthority{}, false, err
	}
	var authority api.ProjectDispatchAuthority
	if json.Unmarshal(raw, &authority) != nil || authority.UserID != s.owner || authority.WorkspaceID != request.WorkspaceID || authority.ProjectID != request.ProjectID || authority.ParentConversationID != request.ConversationID {
		return api.ProjectDispatchAuthority{}, false, ErrForbidden
	}
	return authority, true, nil
}

func (s *Store) addProjectDispatchSnapshot(result *api.ProjectThreadSnapshot, authority api.ProjectDispatchAuthority, records []api.ProjectDispatchRecord) {
	result.DispatchAuthority = &authority
	threads := make(map[string]api.Thread, len(result.Threads))
	for _, thread := range result.Threads {
		threads[thread.ID] = thread
	}
	result.WorkItems = projectdispatch.WorkItems(records, threads)
	result.Dispatches = make([]api.ProjectDispatchCycleRecord, 0, len(records))
	for _, record := range records {
		o := record.Operation
		result.Dispatches = append(result.Dispatches, api.ProjectDispatchCycleRecord{OperationID: o.ID, WorkItemID: o.WorkItemID, OperationRevision: o.OperationRevision, Revision: o.Revision, Phase: o.Phase, AcceptedAt: record.AcceptedAt, CreatedAt: o.CreatedAt, UpdatedAt: o.UpdatedAt})
	}
}
