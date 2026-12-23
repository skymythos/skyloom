package knowledge

import (
	"context"
	"strings"
)

// ListAccessibleInWorkspace 返回当前工作区归属、明确获授及组织内公开的生效知识库。
// 用户在其他工作区的成员身份不构成当前工作区的分享来源；空或无权访问的工作区返回 ErrForbidden。
func (s *Service) ListAccessibleInWorkspace(ctx context.Context, principal Principal, workspaceID string) ([]KnowledgeBase, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" || !principal.SystemAdmin && !principal.CanAccessWorkspace(workspaceID) {
		return nil, ErrForbidden
	}
	bases, err := s.ListAccessible(ctx, principal)
	if err != nil {
		return nil, err
	}
	values := make([]KnowledgeBase, 0, len(bases))
	for _, base := range bases {
		if base.OwnerWorkspaceID == workspaceID || base.Scope == KnowledgeScopePublic {
			values = append(values, base)
			continue
		}
		shared, err := s.hasWorkspaceGrant(ctx, base.ID, workspaceID)
		if err != nil {
			return nil, err
		}
		if shared {
			values = append(values, base)
		}
	}
	return values, nil
}

func (s *Service) hasWorkspaceGrant(ctx context.Context, knowledgeBaseID, workspaceID string) (bool, error) {
	grants, err := s.repository.ListGrants(ctx, knowledgeBaseID)
	if err != nil {
		return false, err
	}
	for _, grant := range grants {
		if grant.Active() && grant.GranteeType == GranteeWorkspace && grant.WorkspaceID == workspaceID {
			return true, nil
		}
	}
	return false, nil
}
