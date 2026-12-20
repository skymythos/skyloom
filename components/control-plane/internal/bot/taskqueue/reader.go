package taskqueue

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ReaderStore 只接受已复核的用户 ID，来源各自执行对象级过滤。
type ReaderStore interface {
	ListFollowups(context.Context, string, FollowupQuery) ([]FollowupStatus, error)
	List(context.Context, string, Query) (Page, error)
}

// Reader 在每次读取前重新确认调用者仍为活跃用户和工作区成员。
type Reader struct {
	Authorize func(context.Context, identity.Principal, string) (identity.Principal, error)
	Store     ReaderStore
}

// ListTaskQueue 读取正式任务列表或收件箱的待答问题摘要。
func (s Reader) ListTaskQueue(ctx context.Context, p identity.Principal, q Query) (Page, error) {
	if !q.Valid() {
		return Page{}, ErrInvalid
	}
	live, err := s.Authorize(ctx, p, q.WorkspaceID)
	if err != nil {
		return Page{}, err
	}
	return s.Store.List(ctx, live.SubjectID, q)
}

// ListTaskFollowups 仅按已授权用户读取指定的任务和问题引用。
func (s Reader) ListTaskFollowups(ctx context.Context, p identity.Principal, q FollowupQuery) ([]FollowupStatus, error) {
	if !q.Valid() {
		return nil, ErrInvalid
	}
	live, err := s.Authorize(ctx, p, q.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return s.Store.ListFollowups(ctx, live.SubjectID, q)
}
