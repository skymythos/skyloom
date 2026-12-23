package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentcli"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// withLifecycle 在读取所有权记录前取得同用户锁，覆盖状态声明和全部外部副作用。
// CAS 仍用于拒绝过期记录；它不能代替对 Start/Stop/Delete 的互斥。
func (service *Service) withLifecycle(ctx context.Context, principal identity.Principal, action func(context.Context) (Environment, error)) (Environment, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return Environment{}, ErrForbidden
	}
	var value Environment
	err := service.lockLifecycle(ctx, principal.SubjectID, func(ctx context.Context) error {
		var err error
		value, err = action(ctx)
		return err
	})
	return value, err
}

func (service *Service) Start(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.startOwned(ctx, principal, id)
	})
}

func (service *Service) Stop(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.stopOwned(ctx, principal, id)
	})
}

func (service *Service) Hibernate(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.hibernateOwned(ctx, principal, id)
	})
}

func (service *Service) Delete(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.deleteOwned(ctx, principal, id)
	})
}

func (service *Service) SetIdlePolicy(ctx context.Context, principal identity.Principal, id string, minutes *int) (Environment, error) {
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.setIdlePolicyOwned(ctx, principal, id, minutes)
	})
}

const runtimeUpgradeExecutionTimeout = 2*time.Minute + 15*time.Second

func (service *Service) UpgradeRuntime(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.upgradeRuntimeOwned(ctx, principal, id)
	})
}

func (service *Service) UpgradeRuntimeTo(ctx context.Context, principal identity.Principal, id, image, revision string) (Environment, error) {
	if err := ctx.Err(); err != nil {
		return Environment{}, err
	}
	// Detach from HTTP request cancellation once accepted so closing the dialog
	// does not abandon a persisted stop/upgrade/restart sequence mid-flight.
	execCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runtimeUpgradeExecutionTimeout)
	defer cancel()
	value, err := service.withLifecycle(execCtx, principal, func(ctx context.Context) (Environment, error) {
		return service.upgradeRuntimeToOwned(ctx, principal, id, image, revision)
	})
	if shouldConvergeAfterUpgradeError(err) {
		service.triggerUserFastConvergence(principal.SubjectID)
	}
	return value, err
}

func shouldConvergeAfterUpgradeError(err error) bool {
	return err != nil &&
		!errors.Is(err, ErrInvalid) &&
		!errors.Is(err, ErrForbidden) &&
		!errors.Is(err, ErrNotFound) &&
		!errors.Is(err, ErrRuntimeUpgradePlanChanged)
}

// reconcileLifecycle 持锁后重读记录，避免轮询快照覆盖请求中的操作或替换后的环境。
// 单个用户忙或 CAS 冲突不阻断其他用户的协调。
func (service *Service) reconcileLifecycle(ctx context.Context, action func(context.Context, PersonalEnvironment) error) error {
	records, err := service.repository.ListPersonalEnvironments(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, snapshot := range records {
		err := service.lockLifecycle(ctx, snapshot.UserID, func(ctx context.Context) error {
			record, err := service.repository.GetPersonalEnvironment(ctx, snapshot.UserID)
			if err != nil || record.ID != snapshot.ID {
				return err
			}
			return action(ctx, record)
		})
		if err != nil && !errors.Is(err, ErrBusy) && !errors.Is(err, ErrPersonalEnvironmentNotFound) && !errors.Is(err, ErrPersonalEnvironmentRevisionConflict) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// stopRuntime 优先等待旧 Runner 实际退出，不能把 Suspended PATCH 成功当成停止完成。
func (service *Service) stopRuntime(ctx context.Context, handle sandbox.Handle, lifecycle sandbox.LifecycleProvider) error {
	if retirer, ok := service.provider.(sandbox.CreationRuntimeRetirer); ok {
		retirement, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		return retirer.RetireRuntime(retirement, handle)
	}
	return lifecycle.Stop(ctx, handle)
}

func (service *Service) finishReservation(ctx context.Context, record PersonalEnvironment) (Environment, error) {
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return Environment{}, err
	}
	if service.reserveResources != nil && handle.ProviderInstanceID != "" {
		if reserveErr := service.reserveResources(ctx, handle.ProviderInstanceID, record.ID, int64(record.CPUMillis), int64(record.MemoryMiB)); reserveErr != nil {
			return Environment{}, fmt.Errorf("record development resource reservation: %w", reserveErr)
		}
	}
	record.ObservedState = StatusCreating
	record.UpdatedAt = service.now().UTC()
	record, err = service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	if err != nil {
		return Environment{}, err
	}
	service.triggerUserFastConvergence(record.UserID)
	return service.describe(ctx, record)
}

func (service *Service) Get(ctx context.Context, principal identity.Principal) (Environment, error) {
	record, err := service.owned(ctx, principal, "")
	if err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, record)
}

func (service *Service) List(ctx context.Context, principal identity.Principal) ([]Environment, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return nil, ErrForbidden
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, principal.SubjectID)
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return []Environment{}, nil
	}
	if err != nil {
		return nil, err
	}
	value, err := service.describe(ctx, record)
	if err != nil {
		return nil, err
	}
	return []Environment{value}, nil
}

func (service *Service) stopOwned(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil || record.DeletedAt != nil {
		if err == nil {
			err = ErrNotFound
		}
		return Environment{}, err
	}
	record, err = service.stopRecord(ctx, record)
	if err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, record)
}

func (service *Service) startOwned(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil || record.DeletedAt != nil {
		if err == nil {
			err = ErrNotFound
		}
		return Environment{}, err
	}
	record, err = service.startRecord(ctx, record)
	if err != nil {
		return Environment{}, err
	}
	service.triggerUserFastConvergence(record.UserID)
	return service.describe(ctx, record)
}

func (service *Service) deleteOwned(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil {
		return Environment{}, err
	}
	if record.DeletedAt != nil {
		return environmentFromRecord(record), nil
	}
	if maintenanceActive(record) {
		return Environment{}, ErrBusy
	}
	if record.DesiredState != DesiredStopped || !isStoppedState(record.ObservedState) {
		if record, err = service.stopRecord(ctx, record); err != nil {
			return Environment{}, err
		}
	}
	now := service.now().UTC()
	purgeAfter := now.Add(defaultDeletionRecovery)
	record.DeletedAt, record.PurgeAfter, record.ObservedState, record.UpdatedAt = &now, &purgeAfter, StatusDeleted, now
	record, err = service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	if err != nil {
		return Environment{}, err
	}
	service.clearCachedStorage(record.ID)
	return environmentFromRecord(record), nil
}

func (service *Service) setIdlePolicyOwned(ctx context.Context, principal identity.Principal, id string, minutes *int) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil || record.DeletedAt != nil {
		if err == nil {
			err = ErrNotFound
		}
		return Environment{}, err
	}
	if maintenanceActive(record) {
		return Environment{}, ErrBusy
	}
	timeout, err := service.validateIdleTimeout(minutes)
	if err != nil {
		return Environment{}, err
	}
	record.IdleTimeoutSeconds, record.UpdatedAt = timeout, service.now().UTC()
	record, err = service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	if err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, record)
}

func (service *Service) stopRecord(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	if maintenanceActive(record) {
		return PersonalEnvironment{}, ErrBusy
	}
	if record.DesiredState == DesiredStopped && isStoppedState(record.ObservedState) {
		return record, nil
	}
	lifecycle, handle, err := service.prepareLifecycleHandle(record)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	return service.executeStopRecord(ctx, record, handle, lifecycle)
}

func (service *Service) prepareLifecycleHandle(record PersonalEnvironment) (sandbox.LifecycleProvider, sandbox.Handle, error) {
	lifecycle, ok := service.provider.(sandbox.LifecycleProvider)
	if !ok {
		return nil, sandbox.Handle{}, ErrLifecycle
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return nil, sandbox.Handle{}, err
	}
	return lifecycle, handle, nil
}

func (service *Service) executeStopRecord(ctx context.Context, record PersonalEnvironment, handle sandbox.Handle, lifecycle sandbox.LifecycleProvider) (PersonalEnvironment, error) {
	now := service.now().UTC()
	record.DesiredState, record.ObservedState, record.UpdatedAt = DesiredStopped, StatusStopping, now
	record, err := service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	if err = service.stopRuntime(ctx, handle, lifecycle); err != nil {
		return record, fmt.Errorf("stop development Sandbox: %w", err)
	}
	service.notifySandboxPaused(ctx, handle)
	record.ObservedState, record.UpdatedAt = StatusStopped, now
	if service.releaseResources != nil && handle.ProviderInstanceID != "" {
		if releaseErr := service.releaseResources(ctx, handle.ProviderInstanceID, record.ID); releaseErr != nil {
			return PersonalEnvironment{}, releaseErr
		}
	}
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) startRecord(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	if maintenanceActive(record) {
		return PersonalEnvironment{}, ErrBusy
	}
	if record.RuntimeRevision == "legacy" || record.LegacyMigrationStatus == StatusLegacyUnrecoverable {
		return service.failLegacyRecovery(ctx, record)
	}
	if err := service.verifyStartRecovery(ctx, record); err != nil {
		return record, err
	}
	lifecycle, handle, err := service.prepareStartHandle(ctx, record)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	wasHibernated := record.ObservedState == StatusHibernated || record.ObservedState == StatusHibernating
	record, err = service.persistStartingRecord(ctx, record)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	return service.wakeAndNotifyRecord(ctx, record, handle, lifecycle, wasHibernated)
}

func (service *Service) verifyRecoverableWorkspace(ctx context.Context, record PersonalEnvironment) error {
	status, err := service.workspaces.GetPersistentWorkspace(ctx, record.WorkspaceReference)
	if err != nil {
		return fmt.Errorf("verify personal development workspace: %w", err)
	}
	if status.Reference != record.WorkspaceReference || status.Identity != record.WorkspaceIdentity {
		return fmt.Errorf("%w: %q", errWorkspaceReplaced, record.WorkspaceReference)
	}
	if !status.Ready {
		return fmt.Errorf("personal development workspace %q is not ready for recovery", record.WorkspaceReference)
	}
	return nil
}

func (service *Service) markRecoveryFailed(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	record.ObservedState, record.UpdatedAt = StatusRecoveryFailed, service.now().UTC()
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) normalizeIdleTimeout(minutes *int, never bool) (*int64, error) {
	if never {
		if minutes != nil {
			return nil, fmt.Errorf("%w: idle policy", ErrInvalid)
		}
		return nil, nil
	}
	if minutes == nil {
		minutes = new(service.defaultIdleMinutes)
	}
	return service.validateIdleTimeout(minutes)
}

func (service *Service) validateIdleTimeout(minutes *int) (*int64, error) {
	if minutes == nil {
		return nil, nil
	}
	if *minutes < service.minimumIdleMinutes || *minutes > service.maximumIdleMinutes {
		return nil, fmt.Errorf("%w: idle timeout", ErrInvalid)
	}
	seconds := int64(*minutes) * 60
	return &seconds, nil
}

func (service *Service) revokeLeases(ctx context.Context, leases []sandbox.SecretLeaseRef) {
	if service.secretLeases == nil {
		return
	}
	for _, lease := range leases {
		_ = service.secretLeases.Revoke(context.WithoutCancel(ctx), lease.LeaseID)
	}
}

// Create 在创建资源前串行化同一用户的初始化；重复请求返回 ErrLimit，保留已有配置。
func (service *Service) Create(ctx context.Context, principal identity.Principal, request CreateRequest) (Environment, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return Environment{}, ErrForbidden
	}
	if coordinator, ok := service.repository.(personalCreationCoordinator); ok {
		var result Environment
		err := coordinator.withPersonalCreation(ctx, principal.SubjectID, func(ctx context.Context) error {
			var err error
			result, err = service.create(ctx, principal, request)
			return err
		})
		return result, err
	}
	service.creationMu.Lock()
	defer service.creationMu.Unlock()
	return service.withLifecycle(ctx, principal, func(ctx context.Context) (Environment, error) {
		return service.create(ctx, principal, request)
	})
}

// resolveArtifactConfigurationForUse intentionally serializes only Selection.
// The resolved template output is validated by Encode and remains in memory
// until it is handed to the provider through a one-time secret lease.
func (service *Service) resolveArtifactConfigurationForUse(ctx context.Context, principal identity.Principal, workspaceID, useID string, selection *artifactruntime.Selection) (json.RawMessage, artifactruntime.Payload, error) {
	if selection == nil {
		return json.RawMessage("null"), artifactruntime.Payload{}, nil
	}
	if selection.EnvironmentID != "" && selection.EnvironmentID != artifactruntime.DefaultEnvironmentID {
		return nil, artifactruntime.Payload{}, fmt.Errorf("%w: personal development environments use the default artifact environment", ErrInvalid)
	}
	copySelection := *selection
	copySelection.EnvironmentID = artifactruntime.DefaultEnvironmentID
	copySelection.Artifacts = append([]artifactruntime.Binding(nil), selection.Artifacts...)
	selection = &copySelection
	if service.resolveArtifactConfiguration == nil {
		return nil, artifactruntime.Payload{}, fmt.Errorf("%w: artifact configuration is unavailable", ErrInvalid)
	}
	selectionJSON, err := json.Marshal(selection)
	if err != nil || len(selectionJSON) > artifactruntime.MaxPayloadBytes {
		return nil, artifactruntime.Payload{}, fmt.Errorf("%w: artifact configuration selection", ErrInvalid)
	}
	payload, err := service.resolveArtifactConfiguration(ctx, principal, workspaceID, useID, selection)
	if err != nil {
		return nil, artifactruntime.Payload{}, fmt.Errorf("resolve artifact configuration: %w", err)
	}
	if err := agentcli.ValidateArtifactConfiguration(payload); err != nil {
		return nil, artifactruntime.Payload{}, fmt.Errorf("%w: artifact configuration runtime payload", ErrInvalid)
	}
	return append(json.RawMessage(nil), selectionJSON...), payload, nil
}
