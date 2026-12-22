package environmentconfig

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ErrInUse 表示环境仍被流程使用，不能删除。
var ErrInUse = errors.New("environment configuration is in use")

// 使用方的类型。
const (
	UserKindFlow = "flow"
)

// EnvironmentUser 是一个使用环境的流程。StepIDs 是流程中实际使用该环境的节点。
type EnvironmentUser struct {
	Kind    string   `json:"kind"`
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	StepIDs []string `json:"stepIds,omitempty"`
}

// EnvironmentUsage 列出一个工作区中使用某个环境的流程。PostgresRepository 实现它。
// 仓库没有实现它时（例如内存仓库），删除不检查使用方。
type EnvironmentUsage interface {
	EnvironmentUsers(ctx context.Context, workspaceID, environmentID string) ([]EnvironmentUser, error)
	// WorkspaceEnvironmentUsers 一次列出工作区中 environmentIDs 各自的使用方，键是环境 ID。
	WorkspaceEnvironmentUsers(ctx context.Context, workspaceID string, environmentIDs []string) (map[string][]EnvironmentUser, error)
}

// InUseError 列出阻止删除的使用方。它包装 ErrInUse。
type InUseError struct {
	Users []EnvironmentUser `json:"users"`
}

func (e *InUseError) Error() string { return ErrInUse.Error() }
func (e *InUseError) Unwrap() error { return ErrInUse }

// EnvironmentUsedBy 返回使用一个环境的流程。可以读取该环境的身份才能查询。
func (s *Service) EnvironmentUsedBy(ctx context.Context, p iam.Principal, environmentID string) ([]EnvironmentUser, error) {
	current, err := s.GetEnvironment(ctx, p, environmentID)
	if err != nil {
		return nil, err
	}
	return s.environmentUsers(ctx, current)
}

// environmentUsers 只查询工作区级环境。定义不能引用平台级环境，所以平台级环境没有使用方。
func (s *Service) environmentUsers(ctx context.Context, v Environment) ([]EnvironmentUser, error) {
	if s.usage == nil || v.WorkspaceID == "" {
		return []EnvironmentUser{}, nil
	}
	users, err := s.usage.EnvironmentUsers(ctx, v.WorkspaceID, v.ID)
	if users == nil {
		users = []EnvironmentUser{}
	}
	return users, err
}

// DeleteEnvironment 删除一个工作区级环境，或者为平台运维删除旧的平台级环境。
// 环境仍被流程使用时，返回 InUseError，环境保持不变。
func (s *Service) DeleteEnvironment(ctx context.Context, p iam.Principal, r DeleteEnvironmentRequest) error {
	id := strings.TrimSpace(r.EnvironmentID)
	if id == "" {
		return ErrInvalid
	}
	current, err := s.repository.GetEnvironment(ctx, id)
	if err != nil {
		return err
	}
	if delScope := iam.DeleteScopeFor(ctx, current.WorkspaceID); delScope != iam.DeleteScopeNone {
		if delScope == iam.DeleteScopeOwn && current.CreatedBy != p.SubjectID && current.OwnerUserID != p.SubjectID {
			return ErrForbidden
		}
	} else if !canManageEnvironmentRecord(p, current) {
		return ErrForbidden
	}
	if current.OwnerUserID != "" {
		return ErrForbidden
	}
	users, err := s.environmentUsers(ctx, current)
	if err != nil {
		return err
	}
	if len(users) > 0 {
		return &InUseError{Users: users}
	}
	return s.repository.DeleteEnvironment(ctx, id, r.ExpectedRevision)
}

// EnvironmentDetails 是一个环境的环境变量状态和使用方。不能管理该环境的身份读不到环境变量，Values 为空列表。
type EnvironmentDetails struct {
	EnvironmentID string            `json:"environmentId"`
	Variables     []Variable        `json:"variables"`
	Values        []ValueStatus     `json:"values"`
	Users         []EnvironmentUser `json:"users"`
}

// ListEnvironmentDetails 一次返回 ListEnvironments 可见的每个环境的详情，
// 代替逐个环境请求环境变量状态和使用方。仓库查询的次数与环境数量无关。
func (s *Service) ListEnvironmentDetails(ctx context.Context, p iam.Principal, workspaceID string) ([]EnvironmentDetails, error) {
	envs, err := s.ListEnvironments(ctx, p, workspaceID)
	if err != nil {
		return nil, err
	}
	values, err := s.detailValues(ctx, p, envs)
	if err != nil {
		return nil, err
	}
	variables, err := s.detailVariables(ctx, p, envs)
	if err != nil {
		return nil, err
	}
	users, err := s.detailUsers(ctx, envs)
	if err != nil {
		return nil, err
	}
	out := make([]EnvironmentDetails, 0, len(envs))
	for _, env := range envs {
		details := EnvironmentDetails{EnvironmentID: env.ID, Values: values[env.ID], Users: users[env.ID], Variables: variables[env.ID]}
		if details.Variables == nil {
			details.Variables = []Variable{}
		}

		if details.Values == nil {
			details.Values = []ValueStatus{}
		}
		if details.Users == nil {
			details.Users = []EnvironmentUser{}
		}
		out = append(out, details)
	}
	return out, nil
}

// detailValues 用一次查询读取 p 能管理的环境的环境变量状态，键是环境 ID。
func (s *Service) detailValues(ctx context.Context, p iam.Principal, envs []Environment) (map[string][]ValueStatus, error) {
	ids := []string{}
	for _, env := range envs {
		if canManageEnvironmentRecord(p, env) {
			ids = append(ids, env.ID)
		}
	}
	out := map[string][]ValueStatus{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.platformValueRows(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, v := range rows {
		out[v.EnvironmentID] = append(out[v.EnvironmentID], ValueStatus{Key: v.Key, Configured: true, Revision: v.Revision, UpdatedAt: v.UpdatedAt})
	}
	return out, nil
}

// platformValuesBatch 一次读取多个环境的平台环境变量，按环境和键排序。PostgresRepository 实现它。
type platformValuesBatch interface {
	ListPlatformValuesIn(ctx context.Context, environmentIDs []string) ([]SecretValue, error)
}

// platformValueRows 读取多个环境的平台环境变量。仓库不能批量读取时（例如内存仓库），逐个环境读取。
func (s *Service) platformValueRows(ctx context.Context, ids []string) ([]SecretValue, error) {
	if batch, ok := s.repository.(platformValuesBatch); ok {
		return batch.ListPlatformValuesIn(ctx, ids)
	}
	out := []SecretValue{}
	for _, id := range ids {
		values, err := s.repository.ListValues(ctx, id, "", "", "")
		if err != nil {
			return nil, err
		}
		out = append(out, values...)
	}
	return out, nil
}

// detailUsers 每个工作区查询一次使用方。平台级环境没有使用方。
func (s *Service) detailUsers(ctx context.Context, envs []Environment) (map[string][]EnvironmentUser, error) {
	out := map[string][]EnvironmentUser{}
	if s.usage == nil {
		return out, nil
	}
	byWorkspace := map[string][]string{}
	for _, env := range envs {
		if env.WorkspaceID != "" {
			byWorkspace[env.WorkspaceID] = append(byWorkspace[env.WorkspaceID], env.ID)
		}
	}
	for _, workspaceID := range slices.Sorted(maps.Keys(byWorkspace)) {
		users, err := s.usage.WorkspaceEnvironmentUsers(ctx, workspaceID, byWorkspace[workspaceID])
		if err != nil {
			return nil, err
		}
		maps.Copy(out, users)
	}
	return out, nil
}
