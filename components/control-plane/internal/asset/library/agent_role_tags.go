package assetlibrary

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

const maxAgentRoleTagLabelRunes = 32

// AgentRoleTag 表示平台公开共享的员工协作角色标签。
type AgentRoleTag struct {
	ID         string    `json:"id"`
	Label      string    `json:"label"`
	Builtin    bool      `json:"builtin"`
	Customized bool      `json:"customized"`
	SortOrder  int       `json:"sortOrder"`
	Revision   uint64    `json:"revision"`
	UpdatedBy  string    `json:"updatedBy"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// CreateAgentRoleTagRequest 描述创建自定义员工角色标签的输入。
type CreateAgentRoleTagRequest struct {
	WorkspaceID string `json:"workspaceId,omitempty"`
	ID          string `json:"id,omitempty"`
	Label       string `json:"label"`
}

// SaveAgentRoleTagRequest 描述重命名现有员工角色标签的 CAS 输入。
type SaveAgentRoleTagRequest struct {
	WorkspaceID      string `json:"workspaceId,omitempty"`
	ID               string `json:"id"`
	Label            string `json:"label"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// DeleteAgentRoleTagRequest 描述删除员工角色标签的输入。
type DeleteAgentRoleTagRequest struct {
	WorkspaceID      string `json:"workspaceId,omitempty"`
	ID               string `json:"id"`
	ExpectedRevision uint64 `json:"expectedRevision,omitempty"`
}

// AgentRoleTagStore 持久化平台公开员工角色标签目录。
type AgentRoleTagStore interface {
	ListAgentRoleTags(context.Context) ([]AgentRoleTag, error)
	CreateAgentRoleTag(context.Context, AgentRoleTag) (AgentRoleTag, error)
	SaveAgentRoleTag(context.Context, string, string, uint64, string, time.Time) (AgentRoleTag, error)
	DeleteAgentRoleTag(context.Context, string, uint64) error
}

// UseAgentRoleTagStore 在接收请求前安装角色标签目录存储；nil 被拒绝。
func (s *Service) UseAgentRoleTagStore(store AgentRoleTagStore) error {
	if s == nil || store == nil {
		return ErrInvalid
	}
	s.agentRoleTagStore = store
	return nil
}

// ListAgentRoleTags 返回平台公开共享的员工角色标签列表，任意已登录主体均可读取。
func (s *Service) ListAgentRoleTags(ctx context.Context, p identity.Principal) ([]AgentRoleTag, error) {
	if p.SubjectID == "" {
		return nil, ErrForbidden
	}
	if s.agentRoleTagStore == nil {
		return nil, ErrInvalid
	}
	return s.agentRoleTagStore.ListAgentRoleTags(ctx)
}

// CreateAgentRoleTag 创建一个新的公开角色标签，仅允许平台管理员或指定工作区管理员操作。
func (s *Service) CreateAgentRoleTag(ctx context.Context, p identity.Principal, req CreateAgentRoleTagRequest) (AgentRoleTag, error) {
	if !canManageAgentRoleTags(p, req.WorkspaceID) {
		return AgentRoleTag{}, ErrForbidden
	}
	if s.agentRoleTagStore == nil {
		return AgentRoleTag{}, ErrInvalid
	}
	label, err := validateAgentRoleTagLabel(req.Label)
	if err != nil {
		return AgentRoleTag{}, err
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = "role-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	} else if !ValidAgentRoleTagID(id) {
		return AgentRoleTag{}, ErrInvalid
	}
	now := s.now().UTC()
	tag := AgentRoleTag{
		ID:        id,
		Label:     label,
		Builtin:   false,
		Revision:  1,
		UpdatedBy: p.SubjectID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	return s.agentRoleTagStore.CreateAgentRoleTag(ctx, tag)
}

// SaveAgentRoleTag 重命名已有角色标签并递增版本号；内置标签改名后保留 builtin=true 并标记 customized=true。
func (s *Service) SaveAgentRoleTag(ctx context.Context, p identity.Principal, req SaveAgentRoleTagRequest) (AgentRoleTag, error) {
	if !canManageAgentRoleTags(p, req.WorkspaceID) {
		return AgentRoleTag{}, ErrForbidden
	}
	if s.agentRoleTagStore == nil {
		return AgentRoleTag{}, ErrInvalid
	}
	id := strings.TrimSpace(req.ID)
	if !ValidAgentRoleTagID(id) || req.ExpectedRevision == 0 {
		return AgentRoleTag{}, ErrInvalid
	}
	label, err := validateAgentRoleTagLabel(req.Label)
	if err != nil {
		return AgentRoleTag{}, err
	}
	return s.agentRoleTagStore.SaveAgentRoleTag(ctx, id, label, req.ExpectedRevision, p.SubjectID, s.now().UTC())
}

// DeleteAgentRoleTag 从公开目录中移除角色标签，不修改已发布员工资产的不可变快照。
func (s *Service) DeleteAgentRoleTag(ctx context.Context, p identity.Principal, req DeleteAgentRoleTagRequest) error {
	if !canManageAgentRoleTags(p, req.WorkspaceID) {
		return ErrForbidden
	}
	if s.agentRoleTagStore == nil {
		return ErrInvalid
	}
	id := strings.TrimSpace(req.ID)
	if !ValidAgentRoleTagID(id) {
		return ErrInvalid
	}
	return s.agentRoleTagStore.DeleteAgentRoleTag(ctx, id, req.ExpectedRevision)
}

func canManageAgentRoleTags(p identity.Principal, workspaceID string) bool {
	if p.SubjectID == "" || p.IsService() {
		return false
	}
	if p.IsPlatformAdmin() {
		return true
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return false
	}
	for _, membership := range p.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == identity.WorkspaceAdmin {
			return true
		}
	}
	return len(p.Memberships) == 0 && p.CanAccessWorkspace(workspaceID) && p.HasRole(identity.RoleWorkspaceAdmin)
}

func validateAgentRoleTagLabel(raw string) (string, error) {
	label := strings.TrimSpace(raw)
	if label == "" || utf8.RuneCountInString(label) > maxAgentRoleTagLabelRunes {
		return "", ErrInvalid
	}
	for _, r := range label {
		if unicode.IsControl(r) {
			return "", ErrInvalid
		}
	}
	return label, nil
}
