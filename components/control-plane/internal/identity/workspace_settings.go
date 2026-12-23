package identity

import (
	"context"
	"strings"
	"unicode/utf8"
)

// UpdateWorkspaceInput 只允许修改业务信息，不接受组织、运行区域和生命周期字段。
type UpdateWorkspaceInput struct {
	WorkspaceID      string `json:"workspaceId"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// GetWorkspaceSettings 返回目标工作区管理员可见的基本信息。
// 例如 A 的管理员读取 A 成功，读取仅有普通成员权限的 B 返回 ErrForbidden。
func (s *Service) GetWorkspaceSettings(ctx context.Context, principal Principal, workspaceID string) (Workspace, error) {
	workspaceID = strings.TrimSpace(workspaceID)
	if !principal.CanManageWorkspace(workspaceID) &&
		!HasAuthorizerGrant(ctx, GrantWorkspaceSettingsRead, workspaceID) &&
		!HasAuthorizerGrant(ctx, GrantWorkspaceSettingsManage, workspaceID) {
		return Workspace{}, ErrForbidden
	}
	return s.repository.FindWorkspace(ctx, workspaceID)
}

// UpdateWorkspaceSettings 按版本修改启用工作区的名称和描述，保留资源与组织归属。
// 旧版本提交返回 ErrConflict；归档工作区返回 ErrForbidden，均不产生写入。
func (s *Service) UpdateWorkspaceSettings(ctx context.Context, principal Principal, input UpdateWorkspaceInput) (Workspace, error) {
	workspaceID := strings.TrimSpace(input.WorkspaceID)
	if !principal.CanManageWorkspace(workspaceID) && !HasAuthorizerGrant(ctx, GrantWorkspaceSettingsManage, workspaceID) {
		return Workspace{}, ErrForbidden
	}
	value, err := s.repository.FindWorkspace(ctx, workspaceID)
	if err != nil {
		return Workspace{}, err
	}
	if value.Status != "active" {
		return Workspace{}, ErrForbidden
	}
	input.Name, input.Description = strings.TrimSpace(input.Name), strings.TrimSpace(input.Description)
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 120 || utf8.RuneCountInString(input.Description) > 4000 || input.ExpectedRevision == 0 || strings.ContainsRune(input.Name+input.Description, '\x00') {
		return Workspace{}, ErrInvalid
	}
	value.Name, value.Description, value.UpdatedAt = input.Name, input.Description, s.now().UTC()
	return s.repository.SaveWorkspace(ctx, value, input.ExpectedRevision)
}
