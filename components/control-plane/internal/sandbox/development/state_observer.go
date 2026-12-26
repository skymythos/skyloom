package developmentenvironment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxsettings "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/settings"
	developmentagentcli "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development/agentcli"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// SetStateObserver 在启动后台循环前绑定显示状态投影；观察失败必须向协调器返回，不能吞掉丢通知窗口。
// 输入例如 ready→stopped 的环境快照，输出为持久投影写入结果；不会修改环境生命周期。
func (service *Service) SetStateObserver(observer func(context.Context, Environment) error) error {
	if observer == nil {
		return ErrInvalid
	}
	service.stateObserverMu.Lock()
	defer service.stateObserverMu.Unlock()
	if service.stateObserver != nil {
		return ErrInvalid
	}
	service.stateObserver = observer
	return nil
}

func (service *Service) observeState(ctx context.Context, environment Environment) error {
	service.stateObserverMu.RLock()
	observer := service.stateObserver
	service.stateObserverMu.RUnlock()
	if observer == nil {
		return nil
	}
	service.applyManagedServiceHealth(&environment)
	return observer(ctx, environment)
}

func (service *Service) ReconcileIdle(ctx context.Context) error {
	return service.reconcileLifecycle(ctx, service.reconcileIdleRecord)
}

func (service *Service) reconcileIdleRecord(ctx context.Context, record PersonalEnvironment) error {
	if !canReconcileIdle(record) {
		return nil
	}
	value, err := service.describe(ctx, record)
	if err != nil || !value.Ready || value.PodIP == "" {
		return err
	}
	activity, available := service.observeIdleActivity(ctx, value)
	if !available {
		return nil
	}
	now := service.now().UTC()
	record, err = service.refreshIdleLastActivity(ctx, record, activity, now)
	if err != nil || !idleTimeoutExpired(activity, record, now) {
		return err
	}
	if service.supportsMemoryCheckpoint(ctx, record) {
		_, err = service.hibernateRecord(ctx, record)
		return err
	}
	_, err = service.stopRecord(ctx, record)
	return err
}

func (service *Service) refreshIdleLastActivity(ctx context.Context, record PersonalEnvironment, activity RuntimeActivity, now time.Time) (PersonalEnvironment, error) {
	lastActivity := activity.LastActivityAt
	if activity.Active {
		lastActivity = now
	}
	if !lastActivity.After(record.LastActivityAt) {
		return record, nil
	}
	record.LastActivityAt, record.UpdatedAt = lastActivity, now
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

// ReconcileObservedState persists the Provider's successful transition to a ready runtime.
func (service *Service) ReconcileObservedState(ctx context.Context) error {
	return service.reconcileLifecycle(ctx, service.reconcileObservedRecord)
}

func (service *Service) reconcileObservedRecord(ctx context.Context, record PersonalEnvironment) error {
	if !canReconcileObserved(record) {
		return nil
	}
	if handled, err := service.advanceObservedMaintenance(ctx, record); handled || err != nil {
		return err
	}
	record, err := service.settleObservedIntent(ctx, record)
	if err != nil {
		return err
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return err
	}
	status, err := service.provider.Get(ctx, handle)
	if err != nil || !status.Ready || status.Phase != sandbox.PhaseRunning {
		return err
	}
	service.recordObservedNode(record.UserID, status.NodeName)
	if err := service.notifyPendingPostRestore(ctx, record, status); err != nil {
		return err
	}
	record.ObservedState, record.UpdatedAt = string(sandbox.PhaseRunning), service.now().UTC()
	_, err = service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	return err
}

func (service *Service) advanceObservedMaintenance(ctx context.Context, record PersonalEnvironment) (bool, error) {
	if journal, ok := autoRuntimeUpgradeJournal(record); ok {
		_, err := service.executeRuntimeUpgrade(ctx, record, journal)
		return true, err
	}
	if record.ObservedState == StatusHibernating {
		_, err := service.hibernateRecord(ctx, record)
		return true, err
	}
	if record.ObservedState == StatusStopping {
		_, err := service.stopRecord(ctx, record)
		return true, err
	}
	return false, nil
}

func (service *Service) RunLifecycleReconciler(ctx context.Context, interval time.Duration, report func(error)) {
	if service == nil || interval <= 0 {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if err := errors.Join(service.ReconcileObservedState(ctx), service.ReconcileIdle(ctx), service.ReconcileStoppedUpgrades(ctx), service.ReconcilePurges(ctx)); err != nil && report != nil && ctx.Err() == nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (service *Service) TerminalProxy(ctx context.Context, principal identity.Principal, id string) (http.Handler, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil {
		return nil, err
	}
	if record.DeletedAt != nil || maintenanceActive(record) || record.DesiredState != DesiredRunning {
		return nil, ErrLifecycle
	}
	value, err := service.describe(ctx, record)
	if err != nil {
		return nil, err
	}
	if !value.Ready || value.PodIP == "" || record.DeletedAt != nil {
		return nil, errors.New("development environment is not ready")
	}
	upstream := &url.URL{Scheme: "http", Host: net.JoinHostPort(value.PodIP, fmt.Sprintf("%d", managedServicePortFromEnvironment(value, "terminal")))}
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.Out.Host = upstream.Host
			for _, header := range []string{"Authorization", "Cookie", "Origin", "Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-User", "X-Fusion-Runtime-Generation"} {
				pr.Out.Header.Del(header)
			}
			pr.Out.Header.Set("X-Forwarded-User", principal.SubjectID)
			pr.Out.Header.Set("X-Fusion-Runtime-Generation", fmt.Sprint(value.Generation))
			if tok := service.daemonToken("dev-"+record.ID, value.Generation); tok != "" {
				pr.Out.Header.Set("Authorization", "Bearer "+tok)
			}
		},
		FlushInterval: -1,
	}
	return proxy, nil
}

// ConversationWorkspaceEndpoint resolves the authenticated owner's ready runtime.
func (service *Service) ConversationWorkspaceEndpoint(ctx context.Context, principal identity.Principal) (string, uint64, error) {
	return service.conversationWorkspaceEndpoint(ctx, principal, "", 0)
}

// ConversationWorkspaceEndpointForTarget 从同一份权威环境事实解析原目标端点。
func (service *Service) ConversationWorkspaceEndpointForTarget(ctx context.Context, principal identity.Principal, environmentID string, generation uint64) (string, uint64, error) {
	if strings.TrimSpace(environmentID) == "" || generation == 0 {
		return "", 0, ErrInvalid
	}
	return service.conversationWorkspaceEndpoint(ctx, principal, environmentID, generation)
}

func (service *Service) conversationWorkspaceEndpoint(ctx context.Context, principal identity.Principal, environmentID string, generation uint64) (string, uint64, error) {
	record, err := service.owned(ctx, principal, environmentID)
	if err != nil {
		return "", 0, err
	}
	return service.recordConversationEndpoint(ctx, record, generation)
}

func (service *Service) owned(ctx context.Context, principal identity.Principal, id string) (PersonalEnvironment, error) {
	if strings.TrimSpace(principal.SubjectID) == "" {
		return PersonalEnvironment{}, ErrForbidden
	}
	record, err := service.repository.GetPersonalEnvironment(ctx, principal.SubjectID)
	if errors.Is(err, ErrPersonalEnvironmentNotFound) {
		return PersonalEnvironment{}, ErrNotFound
	}
	if err != nil {
		return PersonalEnvironment{}, err
	}
	if id != "" && record.ID != strings.TrimSpace(id) {
		return PersonalEnvironment{}, ErrNotFound
	}
	return record, nil
}

// ActiveResourceAllocations 列出仍占用容量的个人开发环境。停止后的环境不占用 CPU。
func (service *Service) ActiveResourceAllocations(ctx context.Context) ([]sandboxcatalog.ActiveAllocation, error) {
	records, err := service.repository.ListPersonalEnvironments(ctx)
	if err != nil {
		return nil, err
	}
	values := make([]sandboxcatalog.ActiveAllocation, 0)
	for _, snapshot := range records {
		err := service.repository.WithLifecycleLock(ctx, snapshot.UserID, func() error {
			record, err := service.repository.GetPersonalEnvironment(ctx, snapshot.UserID)
			if errors.Is(err, ErrPersonalEnvironmentNotFound) || err == nil && record.ID != snapshot.ID {
				return nil
			}
			if err != nil {
				return err
			}
			if allocation, active := personalResourceAllocation(record); active {
				values = append(values, allocation)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return values, nil
}

func personalResourceAllocation(record PersonalEnvironment) (sandboxcatalog.ActiveAllocation, bool) {
	if !resourceAllocationActive(record) {
		return sandboxcatalog.ActiveAllocation{}, false
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil || strings.TrimSpace(handle.ProviderInstanceID) == "" || record.CPUMillis < 1 || record.MemoryMiB < 1 {
		return sandboxcatalog.ActiveAllocation{Unattributed: true}, true
	}
	return sandboxcatalog.ActiveAllocation{ProviderInstanceID: handle.ProviderInstanceID, Identity: record.ID, CPUMillis: int64(record.CPUMillis), MemoryMiB: int64(record.MemoryMiB)}, true
}

func (service *Service) describe(ctx context.Context, record PersonalEnvironment) (Environment, error) {
	value := environmentFromRecord(record)
	if staticStatus, isStatic := staticEnvironmentStatus(record); isStatic {
		value.Status, value.Ready = staticStatus, false
		return value, nil
	}
	service.populateRuntimeDescription(ctx, record, &value)
	return value, nil
}

func staticEnvironmentStatus(record PersonalEnvironment) (string, bool) {
	if record.ObservedState == statusReservationPending {
		return StatusCreating, true
	}
	if record.DeletedAt != nil {
		return StatusDeleted, true
	}
	if maintenanceActive(record) {
		return maintenanceStatus(record), true
	}
	return "", false
}

func (service *Service) populateRuntimeDescription(ctx context.Context, record PersonalEnvironment, value *Environment) {
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		value.Status = StatusRecoveryFailed
		return
	}
	status, err := service.provider.Get(ctx, handle)
	if err != nil {
		value.Status = publicObservedStatus(record.ObservedState)
		return
	}
	service.enrichLegacyResourceLimits(ctx, record, handle, value)
	value.Generation = status.ObservedGeneration
	if value.Generation == 0 {
		value.Generation = 1
	}
	service.recordObservedNode(record.UserID, status.NodeName)
	value.NodeName = service.effectiveNodeName(record.UserID, status.NodeName)
	if record.ObservedState == StatusRecoveryFailed || record.ObservedState == StatusLegacyUnrecoverable {
		value.Status, value.Ready = record.ObservedState, false
		return
	}
	if record.DesiredState == DesiredStopped {
		value.Status, value.Ready = nonRunningObservedStatus(record), false
		return
	}
	value.Status, value.Ready, value.PodIP = string(status.Phase), status.Ready, status.PodIP
	service.applyManagedAccessAndHealth(value, status)
}

func (service *Service) applyManagedAccessAndHealth(value *Environment, status sandbox.Status) {
	if endpoint, ok := status.Access["terminal"]; ok {
		copy := endpoint
		value.Terminal = &copy
	} else if status.PodIP != "" {
		value.Terminal = &sandbox.AccessEndpoint{Host: status.PodIP, Port: managedServicePortFromEnvironment(*value, "terminal"), Scope: "cluster"}
	}
	service.applyManagedServiceHealth(value)
}

func (service *Service) failLegacyRecovery(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	record.LegacyMigrationStatus, record.ObservedState, record.UpdatedAt = StatusLegacyUnrecoverable, StatusLegacyUnrecoverable, service.now().UTC()
	_, _ = service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	return PersonalEnvironment{}, errors.New("legacy development environment cannot be recovered safely")
}

func (service *Service) verifyStartRecovery(ctx context.Context, record PersonalEnvironment) error {
	err := service.verifyRecoverableWorkspace(ctx, record)
	if err == nil {
		return nil
	}
	if (errors.Is(err, errWorkspaceReplaced) || errors.Is(err, sandbox.ErrNotFound)) && record.ObservedState != StatusStarting {
		_, saveErr := service.markRecoveryFailed(ctx, record)
		return errors.Join(err, saveErr)
	}
	return err
}

func (service *Service) prepareStartHandle(ctx context.Context, record PersonalEnvironment) (sandbox.LifecycleProvider, sandbox.Handle, error) {
	lifecycle, ok := service.provider.(sandbox.LifecycleProvider)
	if !ok {
		return nil, sandbox.Handle{}, ErrLifecycle
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		_, _ = service.markRecoveryFailed(ctx, record)
		return nil, sandbox.Handle{}, err
	}
	return lifecycle, handle, nil
}

func (service *Service) persistStartingRecord(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	if record.DesiredState == DesiredRunning && record.ObservedState == StatusStarting {
		return record, nil
	}
	now := service.now().UTC()
	record.DesiredState, record.ObservedState, record.LastActivityAt, record.UpdatedAt = DesiredRunning, StatusStarting, now, now
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) wakeAndNotifyRecord(ctx context.Context, record PersonalEnvironment, handle sandbox.Handle, lifecycle sandbox.LifecycleProvider, wasHibernated bool) (PersonalEnvironment, error) {
	if service.reserveResources != nil && handle.ProviderInstanceID != "" {
		if reserveErr := service.reserveResources(ctx, handle.ProviderInstanceID, record.ID, int64(record.CPUMillis), int64(record.MemoryMiB)); reserveErr != nil {
			return PersonalEnvironment{}, fmt.Errorf("record development resource reservation: %w", reserveErr)
		}
	}
	wokenFromCheckpoint, err := service.wakeOrStartRuntime(ctx, handle, lifecycle, wasHibernated)
	if err != nil {
		return record, err
	}
	if wokenFromCheckpoint {
		service.markPendingPostRestore(record.ID)
		if status, getErr := service.provider.Get(ctx, handle); getErr == nil && status.Ready && status.PodIP != "" {
			if notifyErr := service.notifyPendingPostRestore(ctx, record, status); notifyErr != nil {
				return record, notifyErr
			}
		}
	}
	return record, nil
}

func (service *Service) enrichLegacyResourceLimits(ctx context.Context, record PersonalEnvironment, handle sandbox.Handle, value *Environment) {
	if record.CPULimitMillis > 0 && record.MemoryLimitMiB > 0 {
		return
	}
	resizer, ok := service.provider.(sandbox.DevelopmentResourceResizer)
	if !ok {
		return
	}
	snapshot, err := resizer.InspectDevelopmentResources(ctx, handle)
	if err != nil || !resourceSnapshotMatches(record, snapshot) {
		return
	}
	cpuLimit, memoryLimit, err := resolvedResourceLimits(snapshot.Resources)
	if err != nil {
		return
	}
	value.CPULimitMillis = applyFallbackLimit(record.CPULimitMillis, record.CPUMillis, cpuLimit)
	value.MemoryLimitMiB = applyFallbackLimit(record.MemoryLimitMiB, record.MemoryMiB, memoryLimit)
}

func environmentFromRecord(record PersonalEnvironment) Environment {
	var statuses []developmentagentcli.Status
	_ = json.Unmarshal(record.AgentCLIStatusesJSON, &statuses)
	provisioning := "legacy"
	if len(record.AgentCLIPlanJSON) > 0 && string(record.AgentCLIPlanJSON) != "null" {
		provisioning = "configured"
	}
	cpuLimitMillis := record.CPULimitMillis
	if cpuLimitMillis < 1 {
		cpuLimitMillis = record.CPUMillis
	}
	memoryLimitMiB := record.MemoryLimitMiB
	if memoryLimitMiB < 1 {
		memoryLimitMiB = record.MemoryMiB
	}
	return Environment{ID: record.ID, OwnerID: record.UserID, Name: record.Name, Size: record.Size, Tier: sandboxsettings.NormalizeTier(record.Tier), ImageTemplateID: record.ImageTemplateID, OperatingSystem: record.OperatingSystem, CPUMillis: record.CPUMillis, MemoryMiB: record.MemoryMiB, CPULimitMillis: cpuLimitMillis, MemoryLimitMiB: memoryLimitMiB, StorageGiB: record.WorkspaceSizeGiB, WorkspaceReference: record.WorkspaceReference, StorageProfile: record.StorageProfile, Status: publicObservedStatus(record.ObservedState), Hibernated: record.ObservedState == StatusHibernated, CreatedAt: record.CreatedAt, UpdatedAt: record.UpdatedAt, DesiredState: record.DesiredState, IdleTimeoutMinutes: minutesFromSeconds(record.IdleTimeoutSeconds), LastActivityAt: record.LastActivityAt, DeletedAt: record.DeletedAt, PurgeAfter: record.PurgeAfter, BackupStatus: record.BackupStatus, LegacyMigrationStatus: record.LegacyMigrationStatus, AgentCLIProvisioning: provisioning, AgentCLIs: statuses, ManagedServices: managedServicesFromJSON(record.ManagedServicesJSON)}
}

func managedServicePortFromEnvironment(environment Environment, id string) int32 {
	for _, service := range environment.ManagedServices {
		if service.ID == id {
			return service.Port
		}
	}
	return managedServicePort(nil, id)
}
