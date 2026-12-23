package developmentenvironment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"github.com/jackc/pgx/v5"
)

// WithLifecycleLock 用独立会话级 advisory lock 串行化只读账本快照。
// 生命周期副作用使用 WithLifecycleOperation，以取得会话检查和 Provider 栅栏。
func (r *PostgresRepository) WithLifecycleLock(ctx context.Context, userID string, action func() error) error {
	if action == nil {
		return ErrPersonalEnvironmentInvalid
	}
	return r.withLifecycleLock(ctx, userID, func(context.Context) error { return action() }, false)
}

func (r *PostgresRepository) withLifecycleLock(ctx context.Context, userID string, action func(context.Context) error, wait bool) (err error) {
	if r.pool == nil || userID == "" || action == nil {
		return ErrPersonalEnvironmentInvalid
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// 每个 Repository 最多持有八个锁会话，且不占查询池；满时立即拒绝。
	select {
	case r.lockSlots <- struct{}{}:
		defer func() { <-r.lockSlots }()
	default:
		return ErrBusy
	}
	conn, err := pgx.ConnectConfig(ctx, r.pool.Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		err = errors.Join(err, conn.Close(cleanup))
	}()
	if err = acquireLifecycleLock(ctx, conn, userID, wait); err != nil {
		return err
	}
	operation, err := lifecycleSessionContext(ctx, conn, userID)
	if err != nil {
		return err
	}
	err = action(operation)
	return errors.Join(err, sandbox.CheckLifecycleOperation(operation))
}

// Restore 先登记恢复意图再启动运行时，失败保留软删除记录。
// 资源登记失败 → 不启动；启动结果不确定 → 停止补偿；写入中断 → 后台按意图继续恢复。
func (service *Service) Restore(ctx context.Context, principal identity.Principal, id string) (value Environment, err error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return Environment{}, ErrForbidden
	}
	err = service.lockLifecycle(ctx, principal.SubjectID, func(ctx context.Context) error {
		var readErr error
		value, readErr = service.restoreOwned(ctx, principal, id)
		return readErr
	})
	return value, err
}

func (service *Service) restoreOwned(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil {
		return Environment{}, err
	}
	if maintenanceActive(record) || record.ObservedState == statusPurging {
		return Environment{}, ErrBusy
	}
	if record.DeletedAt == nil {
		return service.describe(ctx, record)
	}
	if record.ObservedState != statusRestoring && (record.PurgeAfter == nil || !service.now().UTC().Before(*record.PurgeAfter)) {
		return Environment{}, ErrNotFound
	}
	record, err = service.restoreRecord(ctx, record)
	if err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, record)
}

func (service *Service) restoreRecord(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	if err := service.verifyRestorationWorkspace(ctx, record); err != nil {
		return record, err
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return record, err
	}
	lifecycle, ok := service.provider.(sandbox.LifecycleProvider)
	if !ok {
		return record, ErrLifecycle
	}
	record.DesiredState, record.ObservedState, record.UpdatedAt = DesiredRunning, statusRestoring, service.now().UTC()
	record, err = service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	if err != nil {
		return record, err
	}
	if service.reserveResources != nil && handle.ProviderInstanceID != "" {
		if err = service.reserveResources(ctx, handle.ProviderInstanceID, record.ID, int64(record.CPUMillis), int64(record.MemoryMiB)); err != nil {
			return record, service.compensateRestore(ctx, record, handle, lifecycle, err)
		}
	}
	if err = lifecycle.Start(ctx, handle); err != nil {
		return record, service.compensateRestore(ctx, record, handle, lifecycle, err)
	}
	now := service.now().UTC()
	record.DeletedAt, record.PurgeAfter, record.ObservedState, record.LastActivityAt, record.UpdatedAt = nil, nil, StatusStarting, now, now
	// 保存失败可能已提交，不能停止一个已经成功恢复的运行时；未提交的意图由后台接续。
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) compensateRestore(ctx context.Context, record PersonalEnvironment, handle sandbox.Handle, lifecycle sandbox.LifecycleProvider, cause error) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := service.stopRuntime(cleanup, handle, lifecycle); err != nil {
		return errors.Join(cause, fmt.Errorf("stop failed restoration: %w", err))
	}
	if service.releaseResources != nil && handle.ProviderInstanceID != "" {
		if err := service.releaseResources(cleanup, handle.ProviderInstanceID, record.ID); err != nil {
			return errors.Join(cause, err)
		}
	}
	record.DesiredState, record.ObservedState, record.UpdatedAt = DesiredStopped, StatusDeleted, service.now().UTC()
	_, err := service.repository.SavePersonalEnvironment(cleanup, record, record.Revision)
	return errors.Join(cause, err)
}

// Purge 在删除 PVC 前登记不可恢复的清理意图；恢复请求从此返回 ErrBusy。
func (service *Service) Purge(ctx context.Context, principal identity.Principal, request PurgeRequest) error {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return ErrForbidden
	}
	return service.lockLifecycle(ctx, principal.SubjectID, func(ctx context.Context) error {
		record, err := service.owned(ctx, principal, request.ID)
		if err != nil {
			return err
		}
		if record.DeletedAt == nil || strings.TrimSpace(request.Confirmation) != record.Name {
			return ErrInvalid
		}
		return service.purgeRecord(ctx, record)
	})
}

func (service *Service) purgeRecord(ctx context.Context, record PersonalEnvironment) error {
	record, err := service.claimPurge(ctx, record)
	if err != nil {
		return err
	}
	if err = service.verifyPurgeWorkspace(ctx, record); err != nil {
		return err
	}
	if err = service.deletePurgedRuntime(ctx, record); err != nil {
		return err
	}
	if err = service.workspaces.DeletePersistentWorkspace(ctx, record.WorkspaceReference, record.WorkspaceIdentity); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		return err
	}
	service.clearCachedStorage(record.ID)
	return service.repository.PurgePersonalEnvironment(ctx, record.UserID, record.ID, record.Revision)
}

func (service *Service) claimPurge(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	if maintenanceActive(record) || record.ObservedState == statusRestoring {
		return record, ErrBusy
	}
	if record.ObservedState == statusPurging {
		return record, nil
	}
	record.ObservedState, record.UpdatedAt = statusPurging, service.now().UTC()
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) verifyPurgeWorkspace(ctx context.Context, record PersonalEnvironment) error {
	workspace, err := service.workspaces.GetPersistentWorkspace(ctx, record.WorkspaceReference)
	if err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		return err
	}
	if err == nil && (workspace.Reference != record.WorkspaceReference || workspace.Identity != record.WorkspaceIdentity) {
		return errors.New("refusing to purge a personal development workspace with a different Kubernetes UID")
	}
	return nil
}

func (service *Service) deletePurgedRuntime(ctx context.Context, record PersonalEnvironment) error {
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return err
	}
	if err = service.provider.Delete(ctx, handle); err != nil && !errors.Is(err, sandbox.ErrNotFound) {
		return err
	}
	if service.releaseResources != nil && handle.ProviderInstanceID != "" {
		if err = service.releaseResources(ctx, handle.ProviderInstanceID, record.ID); err != nil {
			return err
		}
	}
	return nil
}

// ReconcilePurges 接续中断的恢复/清理意图，也处理已过恢复期的软删除环境。
func (service *Service) ReconcilePurges(ctx context.Context) error {
	records, err := service.repository.ListPersonalEnvironments(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, record := range records {
		if record.DeletedAt == nil {
			continue
		}
		err = service.lockLifecycle(ctx, record.UserID, func(ctx context.Context) error {
			return service.reconcileDeleted(ctx, record.UserID)
		})
		if !purgeReconcileIgnorable(err) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (service *Service) reconcileDeleted(ctx context.Context, userID string) error {
	record, err := service.repository.GetPersonalEnvironment(ctx, userID)
	if err != nil || record.DeletedAt == nil {
		return err
	}
	if record.ObservedState == statusRestoring {
		_, err = service.restoreRecord(ctx, record)
		return err
	}
	if record.ObservedState == statusPurging || record.PurgeAfter != nil && !service.now().UTC().Before(*record.PurgeAfter) {
		return service.purgeRecord(ctx, record)
	}
	return nil
}

func purgeReconcileIgnorable(err error) bool {
	return err == nil || errors.Is(err, ErrBusy) || errors.Is(err, ErrPersonalEnvironmentNotFound) || errors.Is(err, ErrPersonalEnvironmentRevisionConflict)
}

func acquireLifecycleLock(ctx context.Context, conn *pgx.Conn, userID string, wait bool) error {
	key := "personal-environment:" + userID
	if wait {
		_, err := conn.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended($1, 0))", key)
		return err
	}
	var locked bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtextextended($1, 0))", key).Scan(&locked); err != nil {
		return err
	}
	if !locked {
		return ErrBusy
	}
	return nil
}

// cancelUnrecoverableRestore 在确认 PVC 被替换后停止旧运行时，退出恢复意图。
// 后续 Purge 仍校验原 UID，不会删除同名的新 PVC。
func (service *Service) cancelUnrecoverableRestore(ctx context.Context, record PersonalEnvironment, cause error) error {
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return errors.Join(cause, err)
	}
	lifecycle, ok := service.provider.(sandbox.LifecycleProvider)
	if !ok {
		return errors.Join(cause, ErrLifecycle)
	}
	return service.compensateRestore(ctx, record, handle, lifecycle, cause)
}

func (service *Service) verifyRestorationWorkspace(ctx context.Context, record PersonalEnvironment) error {
	err := service.verifyRecoverableWorkspace(ctx, record)
	if record.ObservedState == statusRestoring && errors.Is(err, errWorkspaceReplaced) {
		return service.cancelUnrecoverableRestore(ctx, record, err)
	}
	// 临时读取失败不改变可能已启动的恢复意图，也不释放其容量。
	return err
}
