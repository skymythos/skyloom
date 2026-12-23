package stageregistry

import (
	"context"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ErrForbidden 表示已认证调用者无权编辑或删除目标执行库资源。
var ErrForbidden = errors.New("worknode resource access forbidden")

// 无 Principal 的调用保留给可信内部装配与种子；HTTP 必须先认证。
func authorizeWrite(ctx context.Context, workspaceID string) error {
	if principal, ok := identity.PrincipalFromContext(ctx); ok && !principal.CanWriteWorkspace(workspaceID) {
		return ErrForbidden
	}
	return nil
}

// authorizeDelete 必须与修订校验、删除处于同一内存锁或数据库行锁内。
func authorizeDelete(ctx context.Context, workspaceID, createdBy string) error {
	if principal, ok := identity.PrincipalFromContext(ctx); ok && !identity.CanMaintainResourceContext(ctx, principal, workspaceID, createdBy) {
		return ErrForbidden
	}
	return nil
}

func auditActor(ctx context.Context) string {
	principal, _ := identity.PrincipalFromContext(ctx)
	return principal.SubjectID
}

func touchAudit(ctx context.Context, value *Definition, isNew bool, now time.Time) {
	actor, at := auditActor(ctx), now.UTC().Format(time.RFC3339Nano)
	if isNew {
		value.CreatedBy, value.CreatedAt = actor, at
	}
	value.UpdatedBy, value.UpdatedAt = actor, at
}
