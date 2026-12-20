package taskpolicy

import (
	"context"
	"errors"
	"fmt"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

var (
	ErrForbidden            = errors.New("task creator cannot access workspace")
	ErrOrganizationInactive = errors.New("task workspace organization is inactive")
)

type PrincipalResolver interface {
	ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
}

type OrganizationGuard interface {
	CanUseWorkspaceOrganization(context.Context, string) error
}

// AccessAuthorizer 为接受和后台执行重建当前身份，避免调用入口各自决定租户准入。
type AccessAuthorizer struct {
	Principals    PrincipalResolver
	Organizations OrganizationGuard
}

// Authorize 返回绑定实时 Principal 的上下文，不写入业务状态。
// user-a 仍是 workspace-a 成员且组织有效 → 返回授权上下文；成员撤销 → ErrForbidden。
// 后台作业可没有入口 Principal；若上下文已有另一用户，则拒绝冒用创建者身份。
func (a AccessAuthorizer) Authorize(ctx context.Context, userID, workspaceID string) (context.Context, error) {
	if a.Principals == nil || a.Organizations == nil {
		return nil, ErrUnavailable
	}
	if current, ok := iam.PrincipalFromContext(ctx); ok && current.SubjectID != userID {
		return nil, ErrForbidden
	}
	principal, err := a.Principals.ResolveActivePrincipal(ctx, userID)
	if err != nil {
		if errors.Is(err, iam.ErrAuthenticationFailed) || errors.Is(err, iam.ErrNotFound) {
			return nil, ErrForbidden
		}
		return nil, fmt.Errorf("%w: resolve task creator: %w", ErrUnavailable, err)
	}
	if principal.SubjectID != userID || !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	if err := a.Organizations.CanUseWorkspaceOrganization(ctx, workspaceID); err != nil {
		if errors.Is(err, iam.ErrOrganizationInactive) {
			return nil, ErrOrganizationInactive
		}
		if errors.Is(err, iam.ErrNotFound) {
			return nil, ErrForbidden
		}
		return nil, fmt.Errorf("%w: resolve task organization: %w", ErrUnavailable, err)
	}
	return iam.WithPrincipal(ctx, principal), nil
}
