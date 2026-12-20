package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/projectdispatch"
)

// bindThreadOperation 事务内绑定业务代次，防止返工与旧执行完成交错覆盖。
// 相同工作项和 operationRevision 重放返回原状态；不同内容返回冲突。
func (s *Store) bindThreadOperation(ctx context.Context, q api.Request) (api.Thread, error) {
	var in api.ThreadOperationBinding
	if json.Unmarshal(q.Value, &in) != nil {
		return api.Thread{}, ErrInvalid
	}
	if !validThreadOperationInput(in) {
		return api.Thread{}, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Thread{}, err
	}
	defer func() { _ = tx.Rollback() }()
	th, err := s.requestedThread(ctx, tx, q)
	if err != nil {
		return th, err
	}
	replay, err := validateThreadOperation(th, in)
	if err != nil || replay {
		return th, err
	}
	if err = threadIdle(ctx, tx, th.ID); err != nil {
		return th, err
	}
	if changedThreadRequirements(th, in) {
		th.RequirementsRevision++
	}
	th.WorkItemID, th.OperationRevision, th.Objective = in.WorkItemID, in.OperationRevision, in.Objective
	th.AcceptanceCriteria = in.AcceptanceCriteria
	th.ExecutionGeneration++
	th.ReviewStatus, th.ReviewNote = api.ThreadReviewPending, ""
	th.Revision++
	th.UpdatedAt = time.Now().UTC()
	if err = saveThread(ctx, tx, th); err != nil {
		return th, err
	}
	return s.commitThreadOperation(ctx, tx, th)
}

func (s *Store) archiveThread(ctx context.Context, q api.Request) (api.Thread, error) {
	archived, revision, err := threadArchiveInput(q)
	if err != nil {
		return api.Thread{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return api.Thread{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, replay, e := projectCommand(ctx, tx, q.WorkspaceID, q.IdempotencyKey, q.Operation, threadFingerprint(q)); e != nil {
		return api.Thread{}, e
	} else if replay {
		return s.requestedThread(ctx, tx, q)
	}
	th, err := s.requestedThread(ctx, tx, q)
	if err != nil {
		return th, err
	}
	if !archiveThreadReady(th, revision) {
		return th, ErrConflict
	}
	th.Archived = archived
	th.Revision++
	th.UpdatedAt = time.Now().UTC()
	if err = saveThread(ctx, tx, th); err != nil {
		return th, err
	}
	if err = saveProjectCommand(ctx, tx, q, threadFingerprint(q), th); err != nil {
		return th, err
	}
	return s.commitThreadOperation(ctx, tx, th)
}
func threadArchiveInput(q api.Request) (bool, uint64, error) {
	var input struct {
		Archived         *bool  `json:"archived"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}
	if json.Unmarshal(q.Value, &input) != nil || input.Archived == nil {
		return false, 0, ErrInvalid
	}
	if input.ExpectedRevision == 0 {
		input.ExpectedRevision = q.ExpectedRevision
	}
	if input.ExpectedRevision == 0 || q.ExpectedRevision != 0 && q.ExpectedRevision != input.ExpectedRevision {
		return false, 0, ErrInvalid
	}
	return *input.Archived, input.ExpectedRevision, nil
}

func validateThreadOperation(th api.Thread, in api.ThreadOperationBinding) (bool, error) {
	if th.WorkItemID == in.WorkItemID && th.OperationRevision == in.OperationRevision {
		if th.Objective != in.Objective || digest(th.AcceptanceCriteria) != digest(in.AcceptanceCriteria) {
			return false, ErrConflict
		}
		return true, nil
	}
	if th.Revision != in.ExpectedRevision || th.Archived || in.OperationRevision <= th.OperationRevision {
		return false, ErrConflict
	}
	if th.WorkItemID != "" && th.WorkItemID != in.WorkItemID {
		return false, ErrConflict
	}
	return false, nil
}

func validThreadOperationInput(in api.ThreadOperationBinding) bool {
	return projectdispatch.ValidWorkItemID(in.WorkItemID) && in.OperationRevision > 0 && strings.TrimSpace(in.Objective) != ""
}

func changedThreadRequirements(th api.Thread, in api.ThreadOperationBinding) bool {
	return th.RequirementsRevision == 0 || th.Objective != in.Objective || digest(th.AcceptanceCriteria) != digest(in.AcceptanceCriteria)
}

func (s *Store) commitThreadOperation(ctx context.Context, tx *sql.Tx, th api.Thread) (api.Thread, error) {
	if err := tx.Commit(); err != nil {
		return th, err
	}
	return s.Thread(ctx, th.WorkspaceID, th.ID)
}

func archiveThreadReady(th api.Thread, revision uint64) bool {
	return revision == th.Revision && th.State != api.ThreadPreparing && th.State != api.ThreadCleaning
}
