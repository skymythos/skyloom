package agentconversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"slices"
	"time"
)

type threadDeliveryCapturer interface {
	CaptureDelivery(context.Context, api.Thread) ([]api.ThreadRepository, error)
}

// captureThreadDelivery 先在事务外冻结文件证据，再以代次和交付摘要校验提交。
// 输入最新deliveryId → 新不可变交付版本；期间发生返工或新交付则冲突。
func (s *Store) captureThreadDelivery(ctx context.Context, q api.Request) (api.DeliveryRevision, error) {
	th, err := s.requestedThread(ctx, s.db, q)
	if err != nil {
		return api.DeliveryRevision{}, err
	}
	d, err := s.getThreadDelivery(ctx, q)
	if err != nil {
		return d, err
	}
	if snapshot, e := threadDelivery(ctx, s.db, th, d.ID+"-snapshot"); e == nil {
		return snapshot, nil
	} else if !errors.Is(e, ErrNotFound) {
		return d, e
	}
	if !slices.Contains(d.MissingEvidence, "repository_snapshot") {
		return d, nil
	}
	capturer, ok := s.threadWorkspace.(threadDeliveryCapturer)
	if !ok {
		return d, ErrUnavailable
	}
	repositories, err := capturer.CaptureDelivery(ctx, th)
	if err != nil {
		return d, err
	}
	return s.commitThreadDeliveryCapture(ctx, q, th, d, repositories)
}
func (s *Store) commitThreadDeliveryCapture(ctx context.Context, q api.Request, th api.Thread, d api.DeliveryRevision, repositories []api.ThreadRepository) (api.DeliveryRevision, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer func() { _ = tx.Rollback() }()
	current, err := s.requestedThread(ctx, tx, q)
	if err != nil {
		return d, err
	}
	latest, err := threadDelivery(ctx, tx, current, "")
	if err != nil {
		return d, err
	}
	if latest.ID != d.ID || current.ExecutionGeneration != d.ExecutionGeneration || current.RequirementsRevision != d.RequirementsRevision {
		return d, ErrConflict
	}
	if err = threadIdle(ctx, tx, th.ID); err != nil {
		return d, err
	}
	saved, err := saveCapturedDelivery(ctx, tx, th, d, repositories)
	if err != nil {
		return d, err
	}
	return saved, tx.Commit()
}

func saveCapturedDelivery(ctx context.Context, tx *sql.Tx, th api.Thread, d api.DeliveryRevision, repositories []api.ThreadRepository) (api.DeliveryRevision, error) {
	var err error
	d.ID += "-snapshot"
	d.Repositories = repositories
	changed := repositoriesChanged(repositories)
	d.HasRepositoryChanges = &changed
	if !changed {
		d.Verification = slices.DeleteFunc(slices.Clone(d.Verification), func(v api.DeliveryVerification) bool {
			return v.Name == "tests" && v.Status == "not_run"
		})
	}
	d.MissingEvidence = slices.DeleteFunc(d.MissingEvidence, func(value string) bool { return value == "repository_snapshot" })
	d.CreatedAt = time.Now().UTC()
	d.Digest = ""
	d.Digest = digest(d)
	_, err = tx.ExecContext(ctx, `INSERT INTO project_thread_deliveries(id,thread,document) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING`, d.ID, th.ID, encode(d))
	if err != nil {
		return d, err
	}
	saved, err := threadDelivery(ctx, tx, th, d.ID)
	if err != nil {
		return d, err
	}
	if digest(saved.Repositories) != digest(d.Repositories) || saved.OutputDigest != d.OutputDigest {
		return d, ErrConflict
	}
	return saved, nil
}

func repositoriesChanged(repositories []api.ThreadRepository) bool {
	for _, repo := range repositories {
		if repo.Changed {
			return true
		}
	}
	return false
}

// autoCaptureThreadDelivery 在执行 Turn 正常收尾后异步补齐仓库交付快照，
// 避免项目协调轮和人工验收视图因缺少 repository_snapshot 而卡在未捕获状态。
func (s *Server) autoCaptureThreadDelivery(ctx context.Context, request native.RunRequest) {
	if request.WorkspaceID == "" || request.ConversationID == "" {
		return
	}
	captureCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	for attempt := range 2 {
		if attempt > 0 {
			timer := time.NewTimer(50 * time.Millisecond)
			select {
			case <-captureCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		th, err := s.store.Thread(captureCtx, request.WorkspaceID, request.ConversationID)
		if err != nil || th.Kind == "discussion" || th.State != api.ThreadActive {
			return
		}
		if th.Overview == nil || th.Overview.LatestDelivery == nil || !slices.Contains(th.Overview.LatestDelivery.MissingEvidence, "repository_snapshot") {
			return
		}
		_, err = s.store.ThreadOperation(captureCtx, api.Request{
			Operation:      "project.thread.delivery.capture",
			WorkspaceID:    th.WorkspaceID,
			ProjectID:      th.ProjectID,
			ConversationID: th.ID,
			Value:          encode(map[string]string{"deliveryId": th.Overview.LatestDelivery.ID}),
		})
		if err == nil || !errors.Is(err, ErrConflict) {
			return
		}
	}
}

// capturePendingCoordinationDeliveries 在协调轮启动前兜底补采关联子 Thread 缺失的仓库快照，
// 防止 Runner 重启恢复期间漏采导致只读交付被误判为需要手工验收。
func (s *Server) capturePendingCoordinationDeliveries(ctx context.Context, detail api.Detail, turnID string) {
	if turnID == "" {
		return
	}
	var rawBatch []byte
	err := s.store.db.QueryRowContext(ctx, `SELECT document FROM collaboration_batches WHERE conversation=? AND turn=? LIMIT 1`, detail.Conversation.ID, turnID).Scan(&rawBatch)
	if err != nil {
		return
	}
	var batch api.CollaborationBatch
	if json.Unmarshal(rawBatch, &batch) != nil {
		return
	}
	seen := map[string]bool{}
	for _, receipt := range batch.Receipts {
		if receipt.Kind != "project_thread" || receipt.Status != "ready" || seen[receipt.SessionID] {
			continue
		}
		seen[receipt.SessionID] = true
		s.autoCaptureThreadDelivery(ctx, native.RunRequest{
			WorkspaceID:    detail.Conversation.WorkspaceID,
			ConversationID: receipt.SessionID,
		})
	}
}
