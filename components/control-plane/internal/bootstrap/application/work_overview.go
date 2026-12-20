package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type workOverviewStore interface {
	ReadOverview(context.Context, string, taskqueue.OverviewQuery) (taskqueue.Overview, error)
}
type workOverviewService struct {
	authority roleAutoAuthority
	store     workOverviewStore
}

// ReadWorkOverview 与统一队列复用活跃身份和工作区资格，保留正式 Task 的工作区访问范围。
func (s workOverviewService) ReadWorkOverview(ctx context.Context, p identity.Principal, q taskqueue.OverviewQuery) (taskqueue.Overview, error) {
	if !q.Valid() {
		return taskqueue.Overview{}, taskqueue.ErrInvalid
	}
	live, err := taskReadOwner(ctx, s.authority, p, q.WorkspaceID)
	if err != nil {
		return taskqueue.Overview{}, err
	}
	return s.store.ReadOverview(ctx, live.SubjectID, q)
}
