package diagnosticexecution

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"
)

// ClaimPending 为恢复后的学习消费者租用终态，过期租约可被另一实例接手。
// 只返回重新授权成功的记录；无终态的 accepted 不能被当成完成事实。
func (s *Service) ClaimPending(ctx context.Context, worker string, lease time.Duration, limit int) ([]Receipt, error) {
	if s == nil || s.Repository == nil || !validClaim(worker, lease, limit) {
		return nil, ErrInvalid
	}
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, err
	}
	now := s.now()
	receipts, err := s.Repository.ClaimPending(ctx, worker+":"+hex.EncodeToString(token[:]), now, now.Add(lease), limit)
	if err != nil {
		return nil, err
	}
	allowed := make([]Receipt, 0, len(receipts))
	for _, receipt := range receipts {
		if s.allowed(ctx, receipt.Scope) == nil {
			allowed = append(allowed, receipt)
		}
	}
	return allowed, nil
}

// CompleteLearning 只允许仍持有有效租约的消费者推进；重复完成返回租约已失效。
func (s *Service) CompleteLearning(ctx context.Context, id, token, state string) error {
	if state != "completed" && state != "pending" && state != "skipped" {
		return ErrInvalid
	}
	receipt, err := s.Repository.Get(ctx, id)
	if err != nil {
		return err
	}
	if err = s.allowed(ctx, receipt.Scope); err != nil {
		return err
	}
	return s.Repository.FinishLearning(ctx, id, token, s.now(), state)
}

// Revoke 立即阻断该范围的读取和学习，将对象加入后续有限批次清理。
func (s *Service) Revoke(ctx context.Context, scope Scope) error {
	if s == nil || s.Repository == nil {
		return ErrInvalid
	}
	return s.Repository.Revoke(ctx, scope)
}

// PurgeExpired 先删除正文再移除元数据，失败留下可重试的原引用。
// 它是控制面内部维护入口，由监督生命周期调用，不借业务请求偷偷启动 goroutine。
func (s *Service) PurgeExpired(ctx context.Context, limit int) error {
	if s == nil || s.Repository == nil || s.Bodies == nil || limit < 1 || limit > 100 {
		return ErrInvalid
	}
	receipts, err := s.Repository.Expired(ctx, s.now(), limit)
	if err != nil {
		return err
	}
	for _, receipt := range receipts {
		if err = s.Bodies.Delete(ctx, receipt.BodyRef); err != nil {
			return err
		}
		if err = s.Repository.Delete(ctx, receipt.ID); err != nil {
			return err
		}
	}
	return nil
}
