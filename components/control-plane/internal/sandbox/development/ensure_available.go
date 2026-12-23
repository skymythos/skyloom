package developmentenvironment

import (
	"context"
	"errors"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ErrRecoveryRequired 表示个人开发环境处于软删除或恢复失败封闭态，禁止静默新建空环境替代。
var ErrRecoveryRequired = errors.New("personal development environment requires recovery")

const defaultSeamlessEnvironmentName = "Personal Agent Sandbox"

// EnsureAvailable 确保调用者拥有的个人开发环境已存在并处于唤醒启动意图。
// 缺失时按平台默认模板与规格创建；已停止或 Pod 终态时幂等唤醒；处于删除或恢复失败态时返回 ErrRecoveryRequired。
func (service *Service) EnsureAvailable(ctx context.Context, principal identity.Principal, workspaceID string) (Environment, error) {
	if service == nil || service.repository == nil {
		return Environment{}, ErrLifecycle
	}
	if strings.TrimSpace(principal.SubjectID) == "" {
		return Environment{}, ErrForbidden
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, principal.SubjectID)
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		created, createErr := service.Create(ctx, principal, CreateRequest{
			Name:                     defaultSeamlessEnvironmentName,
			ConfigurationWorkspaceID: strings.TrimSpace(workspaceID),
		})
		if createErr == nil {
			return created, nil
		}
		if !errors.Is(createErr, ErrLimit) && !errors.Is(createErr, ErrPersonalEnvironmentExists) {
			return Environment{}, createErr
		}
		record, err = service.repository.GetPersonalEnvironment(ctx, principal.SubjectID)
	}
	if err != nil {
		return Environment{}, err
	}
	return service.ensureExistingAvailable(ctx, principal, record)
}

func (service *Service) ensureExistingAvailable(ctx context.Context, principal identity.Principal, record PersonalEnvironment) (Environment, error) {
	if requiresEnvironmentRecovery(record) {
		return Environment{}, ErrRecoveryRequired
	}
	if maintenanceActive(record) {
		return Environment{}, ErrBusy
	}
	value, err := service.describe(ctx, record)
	if err != nil {
		return Environment{}, err
	}
	if needsEnvironmentStart(record, value) {
		return service.Start(ctx, principal, record.ID)
	}
	service.triggerUserFastConvergence(record.UserID)
	return value, nil
}

// PersonalSandboxState 只读返回调用者的个人开发环境快照及是否存在，绝不触发创建或启动副作用。
func (service *Service) PersonalSandboxState(ctx context.Context, principal identity.Principal) (Environment, bool, error) {
	if service == nil || service.repository == nil {
		return Environment{}, false, ErrLifecycle
	}
	if strings.TrimSpace(principal.SubjectID) == "" {
		return Environment{}, false, ErrForbidden
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, principal.SubjectID)
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return Environment{}, false, nil
	}
	if err != nil {
		return Environment{}, false, err
	}
	if requiresEnvironmentRecovery(record) {
		return environmentFromRecord(record), true, ErrRecoveryRequired
	}
	value, err := service.describe(ctx, record)
	if err != nil {
		return Environment{}, true, err
	}
	return value, true, nil
}

func requiresEnvironmentRecovery(record PersonalEnvironment) bool {
	return record.DeletedAt != nil ||
		record.ObservedState == StatusDeleted ||
		record.ObservedState == StatusRecoveryFailed ||
		record.ObservedState == StatusLegacyUnrecoverable ||
		record.LegacyMigrationStatus == StatusLegacyUnrecoverable
}

func needsEnvironmentStart(record PersonalEnvironment, value Environment) bool {
	if record.DesiredState == DesiredStopped || isStoppedState(record.ObservedState) || isStoppedState(value.Status) {
		return true
	}
	return value.Status == "failed" || value.Status == "succeeded"
}
