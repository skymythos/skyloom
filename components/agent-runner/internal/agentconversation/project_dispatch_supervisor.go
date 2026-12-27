package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation/threadwait"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

func (s *Server) superviseDispatches(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	served := map[string]time.Time{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			record, err := s.store.claimLocalDispatch(ctx, served)
			if err == nil {
				s.advanceLocalDispatch(ctx, record)
			}
		}
	}
}
func (s *Store) claimLocalDispatch(ctx context.Context, served map[string]time.Time) (api.ProjectDispatchRecord, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	defer func() { _ = tx.Rollback() }()
	now := time.Now().UTC()
	values, err := loadRunnableDispatches(ctx, tx, now)
	if err != nil {
		return api.ProjectDispatchRecord{}, err
	}
	if len(values) == 0 {
		return api.ProjectDispatchRecord{}, ErrNotFound
	}
	sort.Slice(values, func(i, j int) bool { return projectdispatch.ClaimLess(values[i], values[j], served, now) })
	v := values[0]
	v.Fence++
	v.LeaseUntil = now.Add(150 * time.Second)
	if err = saveProjectDispatch(ctx, tx, v); err != nil {
		return v, err
	}
	if err = tx.Commit(); err != nil {
		return v, err
	}
	served[projectdispatch.Hash([]string{v.Operation.OrganizationID, v.Operation.UserID, v.Operation.WorkspaceID, v.Operation.ProjectID})] = now
	return v, nil
}
func loadRunnableDispatches(ctx context.Context, tx *sql.Tx, now time.Time) (values []api.ProjectDispatchRecord, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT document FROM project_dispatch_records d WHERE NOT EXISTS(SELECT 1 FROM project_purges p WHERE p.project=d.project)`)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var raw []byte
		var v api.ProjectDispatchRecord
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if json.Unmarshal(raw, &v) != nil {
			return nil, ErrInvalid
		}
		if localDispatchRunnable(v, now) {
			values = append(values, v)
		}
	}
	return values, rows.Err()
}
func localDispatchRunnable(v api.ProjectDispatchRecord, now time.Time) bool {
	return v.PreparationKind == "" && !v.LeaseUntil.After(now) && !v.AvailableAt.After(now) && projectdispatch.Runnable(v.Operation.Phase)
}

func (s *Store) saveLocalDispatch(ctx context.Context, v api.ProjectDispatchRecord) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := dispatchByID(ctx, tx, v.Authority, v.Operation.ID)
	if err != nil {
		return err
	}
	if current.Fence != v.Fence || current.Operation.Revision != v.Operation.Revision || !current.LeaseUntil.After(time.Now().UTC()) {
		return ErrConflict
	}
	if projectdispatch.Hash(current.Operation) != projectdispatch.Hash(v.Operation) {
		v.Operation.Revision++
	}
	v.LeaseUntil = time.Time{}
	if err = saveProjectDispatch(ctx, tx, v); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Server) advanceLocalDispatch(ctx context.Context, v api.ProjectDispatchRecord) {
	if err := s.stepLocalDispatch(ctx, &v); err != nil {
		v.Operation.FailureCode = "dispatch_retry"
		v.Operation.FailureMessage = "派发暂不可用，将重新核对"
		v.AvailableAt = time.Now().UTC().Add(time.Second)
	} else if v.Operation.FailureCode == "dispatch_retry" || v.Operation.Phase == "settled" && v.Operation.FailureCode == "execution_stop_unknown" {
		v.Operation.FailureCode, v.Operation.FailureMessage = "", ""
	}
	_ = s.store.saveLocalDispatch(context.WithoutCancel(ctx), v)
}
func (s *Server) stepLocalDispatch(ctx context.Context, v *api.ProjectDispatchRecord) error {
	if v.Operation.CancelRequested {
		return s.stopLocalDispatch(ctx, v)
	}
	if v.Operation.Phase == "accepted" {
		return s.settleLocalDispatch(ctx, v)
	}
	ready, err := s.checkDispatchReady(ctx, *v)
	if err != nil {
		return err
	}
	if !ready {
		v.AvailableAt = time.Now().UTC().Add(time.Second)
		return nil
	}
	capacity, ok := s.executor.(projectCapacityProvider)
	if !ok {
		return ErrUnavailable
	}
	c := capacity.ProjectCapacity(ctx, v.Authority.WorkspaceID, []string{v.Operation.ThreadID}, nil)
	if !c.Known || c.Available <= 0 {
		v.Operation.Phase = "pending_capacity"
		v.AvailableAt = time.Now().UTC().Add(time.Second)
		return nil
	}
	if !v.AuthorizedUntil.After(time.Now().UTC()) {
		v.PreparationKind = "thread"
		v.Operation.Phase = "pending_capacity"
		return nil
	}
	th, err := s.prepareLocalDispatchThread(ctx, *v)
	if err != nil {
		return err
	}
	v.Operation.ExecutionGeneration = th.ExecutionGeneration
	v.Operation.Phase = "submitting"
	v.PreparationKind = "admission"
	v.AuthorizedUntil = time.Time{}
	return nil
}
func (s *Server) checkDispatchReady(ctx context.Context, v api.ProjectDispatchRecord) (bool, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	if err = dispatchAuthority(ctx, tx, v.Authority); err != nil {
		return false, err
	}
	return s.store.dispatchReady(ctx, tx, v)
}
func (s *Server) prepareLocalDispatchThread(ctx context.Context, v api.ProjectDispatchRecord) (api.Thread, error) {
	if err := s.checkLocalDispatchLease(ctx, v); err != nil {
		return api.Thread{}, err
	}
	o := v.Operation
	q := api.Request{WorkspaceID: o.WorkspaceID, ProjectID: o.ProjectID, ConversationID: o.ThreadID}
	th, err := s.loadOrCreateDispatchThread(ctx, v, q)
	if err != nil {
		return th, err
	}
	if th.ProjectID != o.ProjectID || th.ParentConversationID != o.ParentConversationID || th.Archived || th.State != api.ThreadActive {
		return th, ErrConflict
	}
	if err = s.checkLocalDispatchLease(ctx, v); err != nil {
		return th, err
	}
	q.Operation = "project.thread.operation"
	q.IdempotencyKey = ""
	q.Value = encode(api.ThreadOperationBinding{WorkItemID: o.WorkItemID, OperationRevision: o.OperationRevision, Objective: o.Objective, AcceptanceCriteria: o.AcceptanceCriteria, ExpectedRevision: th.Revision})
	value, err := s.store.ThreadOperation(ctx, q)
	if err != nil {
		return th, err
	}
	return value.(api.Thread), nil
}

func (s *Server) loadOrCreateDispatchThread(ctx context.Context, v api.ProjectDispatchRecord, q api.Request) (api.Thread, error) {
	o := v.Operation
	th, err := s.store.Thread(ctx, o.WorkspaceID, o.ThreadID)
	if (errors.Is(err, ErrNotFound) || err == nil && th.State == api.ThreadFailed) && o.ExistingThreadID == "" {
		upstreams, upErr := s.resolveUpstreamDeliveries(ctx, v)
		if upErr != nil {
			return th, upErr
		}
		q.Operation = "project.thread.create"
		q.IdempotencyKey = "dispatch-create-" + projectdispatch.WorkKey(o)
		q.Value = encode(api.ThreadCreate{SourceMessageID: v.SourceMessageID, ParentConversationID: o.ParentConversationID, Title: o.Title, Objective: o.Objective, Repositories: o.Repositories, UpstreamDeliveries: upstreams, RuntimeID: o.RuntimeID, ModelRef: o.ModelRef})
		var value any
		value, err = s.store.ThreadOperation(ctx, q)
		if err == nil {
			th = value.(api.Thread)
		}
	}
	return th, err
}

func (s *Server) resolveUpstreamDeliveries(ctx context.Context, v api.ProjectDispatchRecord) (_ []api.ThreadUpstreamDelivery, err error) {
	if len(v.Operation.Dependencies) == 0 {
		return nil, nil
	}
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			err = errors.Join(err, rbErr)
		}
	}()
	records, err := dispatchRecords(ctx, tx, v.Authority)
	if err != nil {
		return nil, err
	}
	current := projectdispatch.Current(records)
	out := make([]api.ThreadUpstreamDelivery, 0, len(v.Operation.Dependencies))
	for _, dep := range v.Operation.Dependencies {
		upRecord, ok := current[dep.WorkItemID]
		if !ok {
			return nil, ErrConflict
		}
		upThread, err := s.store.thread(ctx, tx, v.Authority.WorkspaceID, upRecord.Operation.ThreadID)
		if err != nil {
			return nil, err
		}
		if err = s.store.projectThreadOverview(ctx, tx, &upThread); err != nil {
			return nil, err
		}
		out = append(out, buildUpstreamDelivery(dep, upThread))
	}
	return out, nil
}

func buildUpstreamDelivery(dep api.WorkItemDependency, upThread api.Thread) api.ThreadUpstreamDelivery {
	item := api.ThreadUpstreamDelivery{
		WorkItemID:   dep.WorkItemID,
		ThreadID:     upThread.ID,
		Title:        upThread.Title,
		InheritBase:  dep.InheritBaseline,
		Repositories: upThread.Repositories,
	}
	if upThread.Overview != nil && upThread.Overview.LatestDelivery != nil {
		d := upThread.Overview.LatestDelivery
		item.DeliveryID = d.ID
		item.DeliveryDigest = d.Digest
		item.Summary = d.Summary
		if len(d.Repositories) > 0 {
			item.Repositories = d.Repositories
		}
	}
	return item
}

func (s *Server) settleLocalDispatch(ctx context.Context, v *api.ProjectDispatchRecord) error {
	turn, openWait, err := s.dispatchEffectiveTurn(ctx, *v)
	if err != nil {
		return err
	}
	switch turn.Status {
	case "succeeded", "failed":
		if openWait {
			break
		}
		if turn.ExecutionStopped {
			v.Operation.Phase = "settled"
		} else {
			v.Operation.FailureCode = "execution_stop_unknown"
			v.Operation.FailureMessage = "等待确认执行已停止"
		}
	case "canceled":
		if turn.ExecutionStopped && !openWait {
			v.Operation.Phase = "cancelled"
		}
	}
	v.AvailableAt = time.Now().UTC().Add(time.Second)
	return nil
}
func (s *Server) stopLocalDispatch(ctx context.Context, v *api.ProjectDispatchRecord) error {
	if v.Operation.TurnID == "" {
		v.Operation.Phase = "cancelled"
		return nil
	}
	if err := s.cancelDispatchWaits(ctx, *v); err != nil {
		return err
	}
	turn, _, err := s.dispatchEffectiveTurn(ctx, *v)
	if err != nil {
		return err
	}
	switch turn.Status {
	case "succeeded", "failed":
		if turn.ExecutionStopped {
			v.Operation.Phase = "settled"
		} else {
			v.Operation.FailureCode = "execution_stop_unknown"
			v.Operation.FailureMessage = "等待确认执行已停止"
		}
		return nil
	case "yielded":
		if turn.ExecutionStopped {
			v.Operation.Phase = "cancelled"
		}
		v.AvailableAt = time.Now().UTC().Add(time.Second)
		return nil
	case "canceled":
		if turn.ExecutionStopped {
			v.Operation.Phase = "cancelled"
		}
		return nil
	}
	_, _, err = s.store.Cancel(ctx, v.Authority.WorkspaceID, v.Operation.ThreadID, turn.ID, turn.Revision)
	if err != nil {
		return err
	}
	s.mu.Lock()
	stop := s.running[turn.ID]
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
	v.AvailableAt = time.Now().UTC().Add(time.Second)
	return nil
}

func (s *Server) cancelDispatchWaits(ctx context.Context, v api.ProjectDispatchRecord) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = threadwait.CancelOpenForConversationTx(ctx, tx, v.Operation.ThreadID); err != nil {
		return err
	}
	var ordinal int64
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(ordinal),0) FROM turns WHERE conversation=?`, v.Operation.ThreadID).Scan(&ordinal); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO collaboration_stops(conversation,ordinal) VALUES(?,?) ON CONFLICT(conversation) DO UPDATE SET ordinal=MAX(ordinal,excluded.ordinal)`, v.Operation.ThreadID, ordinal); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) dispatchTurn(ctx context.Context, v api.ProjectDispatchRecord) (api.Turn, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Turn{}, err
	}
	defer func() { _ = tx.Rollback() }()
	turn, err := s.store.turn(ctx, tx, v.Authority.WorkspaceID, v.Operation.ThreadID, v.Operation.TurnID)
	if err != nil {
		return turn, err
	}
	return turn, tx.Commit()
}

func (s *Server) dispatchEffectiveTurn(ctx context.Context, v api.ProjectDispatchRecord) (api.Turn, bool, error) {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return api.Turn{}, false, err
	}
	defer func() { _ = tx.Rollback() }()
	initial, err := s.store.turn(ctx, tx, v.Authority.WorkspaceID, v.Operation.ThreadID, v.Operation.TurnID)
	if err != nil {
		return api.Turn{}, false, err
	}
	openWait, err := threadwait.HasOpenForGenerationTx(ctx, tx, v.Operation.ThreadID, initial.ExecutionGeneration)
	if err != nil {
		return api.Turn{}, false, err
	}
	latest, found, err := threadwait.LatestTurnTx(ctx, tx, v.Operation.ThreadID, initial.ExecutionGeneration)
	if err != nil {
		return api.Turn{}, false, err
	}
	if found && (initial.Status == "yielded" || openWait || latest.ThreadSourceTurnID == initial.ThreadSourceTurnID) {
		return latest, openWait, tx.Commit()
	}
	return initial, openWait, tx.Commit()
}

func (s *Server) checkLocalDispatchLease(ctx context.Context, expected api.ProjectDispatchRecord) error {
	tx, err := s.store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := dispatchByID(ctx, tx, expected.Authority, expected.Operation.ID)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if current.Fence != expected.Fence || current.Operation.Revision != expected.Operation.Revision || current.Operation.CancelRequested || !current.LeaseUntil.After(now) || !current.AuthorizedUntil.After(now) {
		return ErrConflict
	}
	return tx.Commit()
}
