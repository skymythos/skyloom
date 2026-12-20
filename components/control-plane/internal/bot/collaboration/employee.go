package collaboration

import (
	"context"
	"errors"
	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// EmployeeResolver 读取本人当前员工配置；返回 ErrNotFound 表示该 ID 不是本人员工。
type EmployeeResolver func(context.Context, identity.Principal, string, string) (AgentLock, error)

// SetEmployeeResolver 在服务启动时接入员工当前配置。
func (s *Service) SetEmployeeResolver(resolve EmployeeResolver) error {
	if s == nil || resolve == nil {
		return ErrInvalid
	}
	s.employees = resolve
	if auth, ok := s.roleOutput.(*RoleMemoryAuthority); ok {
		_ = auth.SetEmployeeResolver(resolve)
	}
	return nil
}

func (s *Service) employeeLock(ctx context.Context, p identity.Principal, workspace, id string) (AgentLock, bool, error) {
	if s.employees == nil {
		return AgentLock{}, false, nil
	}
	lock, err := s.employees(ctx, p, workspace, id)
	if errors.Is(err, ErrNotFound) {
		return AgentLock{}, false, nil
	}
	if err != nil {
		return AgentLock{}, true, err
	}
	if lock.AssetID != id || lock.WorkspaceID != workspace {
		return AgentLock{}, true, ErrInvalid
	}
	if err := s.validateEmployeeSnapshot(ctx, p, workspace, lock); err != nil {
		return AgentLock{}, true, err
	}
	return lock, true, nil
}

func (s *Service) resolveDirectIdentity(ctx context.Context, p identity.Principal, request *DirectDispatchRequest) error {
	if request.EmployeeID == "" {
		if request.AgentAssetID == "" || request.ReleaseVersion == "" {
			return ErrInvalid
		}
		return nil
	}
	if request.AgentAssetID != "" || request.ReleaseVersion != "" {
		return ErrInvalid
	}
	lock, found, err := s.employeeLock(ctx, p, request.WorkspaceID, request.EmployeeID)
	if err != nil {
		return err
	}
	if !found || lock.ReleaseVersion == "" {
		return ErrAgentUnavailable
	}
	request.AgentAssetID, request.ReleaseVersion = lock.AssetID, lock.ReleaseVersion
	return nil
}

// employeeSnapshot 从执行记录恢复启动配置；修改员工不会替换在途执行的快照。
func (s *Service) employeeSnapshot(ctx context.Context, p identity.Principal, workspace, id, snapshot string) (AgentLock, bool, error) {
	if s.employees == nil {
		return AgentLock{}, false, nil
	}
	current, err := s.employees(ctx, p, workspace, id)
	if errors.Is(err, ErrNotFound) {
		return AgentLock{}, false, nil
	}
	if err != nil {
		return AgentLock{}, true, err
	}
	if current.ReleaseID == snapshot {
		return s.employeeLock(ctx, p, workspace, id)
	}
	reader, ok := s.repository.(interface {
		FindEmployeeSnapshot(context.Context, string, string, string, string) (AgentLock, error)
	})
	if !ok {
		return AgentLock{}, true, ErrAgentUnavailable
	}
	lock, err := reader.FindEmployeeSnapshot(ctx, p.SubjectID, workspace, id, snapshot)
	if err != nil {
		return AgentLock{}, true, err
	}
	if lock.AssetID != id || lock.WorkspaceID != workspace || lock.ReleaseID != snapshot {
		return AgentLock{}, true, ErrAgentUnavailable
	}
	return lock, true, s.validateEmployeeSnapshot(ctx, p, workspace, lock)
}

func (s *Service) validateEmployeeSnapshot(ctx context.Context, p identity.Principal, workspace string, lock AgentLock) error {
	if lock.IdentitySource != "employee" || lock.ManagedRole == nil {
		return ErrAgentUnavailable
	}
	if s.managedCapabilities != nil {
		return s.managedCapabilities.ValidateManagedRoleCapabilities(ctx, p, workspace, lock.ManagedRole.CapabilityRefs)
	}
	if len(lock.ManagedRole.CapabilityRefs) > 0 {
		return ErrAgentUnavailable
	}
	return nil
}

func (s *Service) recommendAgentLock(ctx context.Context, p identity.Principal, request RecommendRequest) (AgentLock, error) {
	if lock, found, err := s.employeeLock(ctx, p, request.WorkspaceID, request.AssetID); found || err != nil {
		return lock, err
	}
	asset, err := s.marketplace.Get(ctx, p, request.AssetID)
	if err != nil {
		switch {
		case errors.Is(err, assetlibrary.ErrForbidden):
			return AgentLock{}, ErrForbidden
		case errors.Is(err, assetlibrary.ErrNotFound):
			return AgentLock{}, ErrAgentUnavailable
		default:
			return AgentLock{}, err
		}
	}
	if asset.Status != assetlibrary.StatusActive {
		return AgentLock{}, ErrAgentUnavailable
	}
	return s.lockAgentRelease(ctx, p, request.WorkspaceID, asset, request.ReleaseVersion)
}
