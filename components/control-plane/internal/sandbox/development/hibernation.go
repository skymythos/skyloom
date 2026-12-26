package developmentenvironment

import (
	"context"
	"errors"
	"fmt"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func isStoppedState(state string) bool {
	return state == StatusStopped || state == StatusHibernated
}

func isStoppingState(state string) bool {
	return state == StatusStopping || state == StatusHibernating
}

func publicObservedStatus(observedState string) string {
	switch observedState {
	case statusReservationPending:
		return StatusCreating
	case StatusHibernating:
		return StatusStopping
	case StatusHibernated:
		return StatusStopped
	default:
		return observedState
	}
}

func (service *Service) recordObservedNode(userID, nodeName string) {
	trimmed := strings.TrimSpace(nodeName)
	if service == nil || userID == "" || trimmed == "" {
		return
	}
	service.observedNodesMu.Lock()
	if service.observedNodes == nil {
		service.observedNodes = map[string]string{}
	}
	service.observedNodes[userID] = trimmed
	service.observedNodesMu.Unlock()
}

func (service *Service) observedNode(userID string) string {
	if service == nil || userID == "" {
		return ""
	}
	service.observedNodesMu.RLock()
	defer service.observedNodesMu.RUnlock()
	return service.observedNodes[userID]
}

func (service *Service) effectiveNodeName(userID, liveNode string) string {
	if trimmed := strings.TrimSpace(liveNode); trimmed != "" {
		return trimmed
	}
	return service.observedNode(userID)
}

func (service *Service) supportsMemoryCheckpoint(ctx context.Context, record PersonalEnvironment) bool {
	hibernatable, ok := service.provider.(sandbox.HibernatableProvider)
	if !ok {
		return false
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return false
	}
	return hibernatable.HibernationCapability(ctx, handle).SupportsMemoryCheckpoint
}

func (service *Service) hibernateOwned(ctx context.Context, principal identity.Principal, id string) (Environment, error) {
	record, err := service.owned(ctx, principal, id)
	if err != nil || record.DeletedAt != nil {
		if err == nil {
			err = ErrNotFound
		}
		return Environment{}, err
	}
	record, err = service.hibernateRecord(ctx, record)
	if err != nil {
		return Environment{}, err
	}
	return service.describe(ctx, record)
}

func (service *Service) hibernateRecord(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	if maintenanceActive(record) {
		return PersonalEnvironment{}, ErrBusy
	}
	if record.DesiredState == DesiredStopped && isStoppedState(record.ObservedState) {
		return record, nil
	}
	hibernatable, handle, supported, err := service.checkpointProviderForRecord(ctx, record)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	if !supported {
		return service.stopRecord(ctx, record)
	}
	now := service.now().UTC()
	record.DesiredState, record.ObservedState, record.UpdatedAt = DesiredStopped, StatusHibernating, now
	record, err = service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
	if err != nil {
		return PersonalEnvironment{}, err
	}
	if err = hibernatable.Hibernate(ctx, handle); err != nil {
		return record, fmt.Errorf("hibernate development Sandbox: %w", err)
	}
	service.notifySandboxPaused(ctx, handle)
	record.ObservedState, record.UpdatedAt = StatusHibernated, now
	if err := service.releaseDevelopmentResources(ctx, handle, record.ID); err != nil {
		return PersonalEnvironment{}, err
	}
	return service.repository.SavePersonalEnvironment(ctx, record, record.Revision)
}

func (service *Service) notifySandboxPaused(ctx context.Context, handle sandbox.Handle) {
	if service == nil || service.onSandboxPaused == nil {
		return
	}
	sandboxID := strings.TrimSpace(handle.Properties["e2b_sandbox_id"])
	if sandboxID == "" {
		sandboxID = strings.TrimSpace(handle.ID)
	}
	if sandboxID != "" {
		service.onSandboxPaused(ctx, sandboxID)
	}
}

func (service *Service) checkpointProviderForRecord(ctx context.Context, record PersonalEnvironment) (sandbox.HibernatableProvider, sandbox.Handle, bool, error) {
	hibernatable, ok := service.provider.(sandbox.HibernatableProvider)
	if !ok {
		return nil, sandbox.Handle{}, false, nil
	}
	handle, err := decodeHandle(record.Handle)
	if err != nil {
		return nil, sandbox.Handle{}, false, err
	}
	return hibernatable, handle, hibernatable.HibernationCapability(ctx, handle).SupportsMemoryCheckpoint, nil
}

func (service *Service) releaseDevelopmentResources(ctx context.Context, handle sandbox.Handle, envID string) error {
	if service.releaseResources == nil || handle.ProviderInstanceID == "" {
		return nil
	}
	return service.releaseResources(ctx, handle.ProviderInstanceID, envID)
}

func (service *Service) wakeOrStartRuntime(ctx context.Context, handle sandbox.Handle, lifecycle sandbox.LifecycleProvider, wasHibernated bool) (bool, error) {
	if wasHibernated {
		if hibernatable, ok := service.provider.(sandbox.HibernatableProvider); ok && hibernatable.HibernationCapability(ctx, handle).SupportsMemoryCheckpoint {
			err := hibernatable.Wake(ctx, handle)
			if err == nil {
				return true, nil
			}
			if !errors.Is(err, sandbox.ErrCheckpointIncompatible) {
				return false, fmt.Errorf("wake development Sandbox: %w", err)
			}
			// Checkpoint incompatible with target runtime/node: fall back safely to cold Start retaining PVC.
		}
	}
	if err := lifecycle.Start(ctx, handle); err != nil {
		return false, fmt.Errorf("start development Sandbox: %w", err)
	}
	return false, nil
}

func (service *Service) markPendingPostRestore(environmentID string) uint64 {
	service.restoreMu.Lock()
	defer service.restoreMu.Unlock()
	if service.restoreEpochs == nil {
		service.restoreEpochs = map[string]uint64{}
	}
	if service.pendingPostRestore == nil {
		service.pendingPostRestore = map[string]uint64{}
	}
	epoch := service.restoreEpochs[environmentID] + 1
	service.restoreEpochs[environmentID] = epoch
	service.pendingPostRestore[environmentID] = epoch
	return epoch
}

func (service *Service) pendingRestoreEpoch(environmentID string) (uint64, bool) {
	service.restoreMu.Lock()
	defer service.restoreMu.Unlock()
	epoch, ok := service.pendingPostRestore[environmentID]
	return epoch, ok && epoch > 0
}

func (service *Service) clearPendingPostRestore(environmentID string, epoch uint64) {
	service.restoreMu.Lock()
	defer service.restoreMu.Unlock()
	if service.pendingPostRestore[environmentID] == epoch {
		delete(service.pendingPostRestore, environmentID)
	}
}

func (service *Service) notifyPendingPostRestore(ctx context.Context, record PersonalEnvironment, status sandbox.Status) error {
	epoch, pending := service.pendingRestoreEpoch(record.ID)
	if !pending || !status.Ready || status.PodIP == "" || service.postRestoreNotifier == nil {
		return nil
	}
	var credentials map[string]string
	if service.projectMemoryToken != nil {
		token, err := service.projectMemoryToken(record.UserID)
		if err != nil {
			return fmt.Errorf("refresh post-restore credentials: %w", err)
		}
		credentials = map[string]string{"FUSION_PROJECT_MEMORY_TOKEN": token}
	}
	generation := status.ObservedGeneration
	if generation == 0 {
		generation = 1
	}
	target := PostRestoreTarget{
		OwnerID:     record.UserID,
		Generation:  generation,
		PodIP:       status.PodIP,
		Port:        managedServicePortFromEnvironment(environmentFromRecord(record), "workspace-api"),
		BearerToken: service.daemonToken("dev-"+record.ID, generation),
	}
	if err := service.postRestoreNotifier.NotifyPostRestore(ctx, target, PostRestoreRequest{RestoreEpoch: epoch, Credentials: credentials}); err != nil {
		return fmt.Errorf("notify post-restore: %w", err)
	}
	service.clearPendingPostRestore(record.ID, epoch)
	return nil
}
