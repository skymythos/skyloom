package developmentenvironment

import (
	"context"
	"time"

	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

func canReconcileIdle(record PersonalEnvironment) bool {
	return record.DeletedAt == nil && !maintenanceActive(record) && record.DesiredState == DesiredRunning && record.IdleTimeoutSeconds != nil
}

func validIdleActivity(activity RuntimeActivity, now time.Time) bool {
	return !activity.LastActivityAt.IsZero() && !activity.LastActivityAt.After(now.Add(30*time.Second))
}

func canReconcileObserved(record PersonalEnvironment) bool {
	if record.DeletedAt != nil || record.ObservedState == StatusLegacyUnrecoverable || record.ObservedState == StatusRecoveryFailed {
		return false
	}
	if _, ok := autoRuntimeUpgradeJournal(record); ok {
		return true
	}
	if maintenanceActive(record) {
		return false
	}
	return isStoppingState(record.ObservedState) || record.DesiredState == DesiredRunning && record.ObservedState != string(sandbox.PhaseRunning)
}

func (service *Service) settleObservedIntent(ctx context.Context, record PersonalEnvironment) (PersonalEnvironment, error) {
	switch record.ObservedState {
	case statusReservationPending:
		if _, err := service.finishReservation(ctx, record); err != nil {
			return record, err
		}
		return service.repository.GetPersonalEnvironment(ctx, record.UserID)
	case StatusStarting:
		return service.startRecord(ctx, record)
	default:
		return record, nil
	}
}

func stoppedRuntime(record PersonalEnvironment) bool {
	return record.DesiredState == DesiredStopped && isStoppedState(record.ObservedState)
}

func idleTimeoutExpired(activity RuntimeActivity, record PersonalEnvironment, now time.Time) bool {
	return !activity.Active && now.Sub(record.LastActivityAt) >= time.Duration(*record.IdleTimeoutSeconds)*time.Second
}

// observeIdleActivity 把旧 Runner 或不可用观测表示为 unknown；不能据此自动停止。
func (service *Service) observeIdleActivity(ctx context.Context, value Environment) (RuntimeActivity, bool) {
	activity, err := service.runtimeActivity.Observe(ctx, value)
	return activity, err == nil && validIdleActivity(activity, service.now().UTC())
}

func resourceAllocationActive(record PersonalEnvironment) bool {
	if record.DeletedAt != nil && record.ObservedState != statusRestoring {
		return false
	}
	if runtimeUpgradeStopping(record) {
		return true
	}
	return (record.DesiredState == DesiredRunning || isStoppingState(record.ObservedState)) && record.ObservedState != StatusLegacyUnrecoverable && record.ObservedState != StatusRecoveryFailed
}

func validRuntimeUpgradeRequest(image, revision string) bool {
	return sandbox.DigestPinnedImage(image) && revision != ""
}
