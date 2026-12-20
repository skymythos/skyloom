package application

import (
	"context"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/taskqueue"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func newTaskQueueService(authority roleAutoAuthority, store taskqueue.ReaderStore) taskqueue.Reader {
	return taskqueue.Reader{
		Store: store,
		Authorize: func(ctx context.Context, p identity.Principal, workspaceID string) (identity.Principal, error) {
			return taskReadOwner(ctx, authority, p, workspaceID)
		},
	}
}

// 队列、跟进和工作概览共享身份复核，来源存储继续执行各自的数据授权。
func taskReadOwner(ctx context.Context, authority roleAutoAuthority, p identity.Principal, workspaceID string) (identity.Principal, error) {
	if p.IsService() {
		return identity.Principal{}, collaborationrun.ErrForbidden
	}
	return authority.owner(ctx, p.SubjectID, workspaceID)
}
