package chatbridge

import (
	"context"
	"errors"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

type DevelopmentWakeCoordinator struct {
	Service *developmentenvironment.Service
}

func (c DevelopmentWakeCoordinator) PersonalSandboxState(ctx context.Context, principal identity.Principal) (workspaceagent.PersonalSandboxSnapshot, error) {
	env, exists, err := c.Service.PersonalSandboxState(ctx, principal)
	if errors.Is(err, developmentenvironment.ErrRecoveryRequired) {
		return workspaceagent.PersonalSandboxSnapshot{Exists: true, RecoveryRequired: true}, workspaceagent.ErrSandboxRecoveryRequired
	}
	if err != nil {
		return workspaceagent.PersonalSandboxSnapshot{}, err
	}
	if !exists {
		return workspaceagent.PersonalSandboxSnapshot{Exists: false, ColdOrWaking: true}, nil
	}
	return SnapshotFromDevelopmentEnv(env), nil
}

func (c DevelopmentWakeCoordinator) EnsurePersonalSandbox(ctx context.Context, principal identity.Principal, workspaceID string) (workspaceagent.PersonalSandboxSnapshot, error) {
	env, err := c.Service.EnsureAvailable(ctx, principal, workspaceID)
	if errors.Is(err, developmentenvironment.ErrRecoveryRequired) {
		return workspaceagent.PersonalSandboxSnapshot{Exists: true, RecoveryRequired: true}, workspaceagent.ErrSandboxRecoveryRequired
	}
	if err != nil {
		return workspaceagent.PersonalSandboxSnapshot{}, err
	}
	return SnapshotFromDevelopmentEnv(env), nil
}

func (c DevelopmentWakeCoordinator) PersonalSandboxInboxFallback(ctx context.Context, principal identity.Principal) (bool, string, bool) {
	env, exists, err := c.Service.PersonalSandboxState(ctx, principal)
	if err != nil || (exists && envRequiresRecovery(env)) {
		return exists, "", false
	}
	if !exists {
		return false, "", true
	}
	reason := inboxUnavailableReasonFromEnv(env)
	return true, reason, reason != ""
}

func inboxUnavailableReasonFromEnv(env developmentenvironment.Environment) string {
	_, checking, checkingInitial := workspaceAPIHealthState(env)
	stopped, waking, coldOrWaking := classifySandboxLifecycle(env, checkingInitial)
	if stopped && coldOrWaking {
		return workspaceagent.InboxReasonSandboxStopped
	}
	if waking || checking || (stopped && !coldOrWaking) {
		return workspaceagent.InboxReasonSandboxStarting
	}
	return ""
}

func SnapshotFromDevelopmentEnv(env developmentenvironment.Environment) workspaceagent.PersonalSandboxSnapshot {
	if envRequiresRecovery(env) {
		return workspaceagent.PersonalSandboxSnapshot{Exists: true, RecoveryRequired: true, Generation: env.Generation}
	}
	healthy, _, checkingInitial := workspaceAPIHealthState(env)
	stopped, waking, coldOrWaking := classifySandboxLifecycle(env, checkingInitial)
	return workspaceagent.PersonalSandboxSnapshot{
		Exists:       true,
		Ready:        env.Ready,
		Healthy:      healthy,
		ColdOrWaking: coldOrWaking,
		Waking:       waking,
		Stopped:      stopped,
		Generation:   env.Generation,
	}
}

func envRequiresRecovery(env developmentenvironment.Environment) bool {
	if env.DeletedAt != nil || env.LegacyMigrationStatus == developmentenvironment.StatusLegacyUnrecoverable {
		return true
	}
	switch env.Status {
	case developmentenvironment.StatusDeleted, developmentenvironment.StatusRecoveryFailed, developmentenvironment.StatusLegacyUnrecoverable:
		return true
	default:
		return false
	}
}

func workspaceAPIHealthState(env developmentenvironment.Environment) (healthy, checking, checkingInitial bool) {
	healthy = env.Ready
	for _, svc := range env.ManagedServices {
		if svc.ID != "workspace-api" {
			continue
		}
		healthy = env.Ready && svc.Health.State == developmentenvironment.ManagedServiceHealthHealthy
		checking = env.Ready && (svc.Health.State == "" || svc.Health.State == developmentenvironment.ManagedServiceHealthChecking)
		checkingInitial = checking && svc.Health.CheckedAt == nil
		return healthy, checking, checkingInitial
	}
	return healthy, false, false
}

func classifySandboxLifecycle(env developmentenvironment.Environment, checkingInitial bool) (stopped, waking, coldOrWaking bool) {
	if env.Status == developmentenvironment.StatusUpgrading || env.Status == developmentenvironment.StatusResizing {
		return true, false, false
	}
	if env.DesiredState == developmentenvironment.DesiredStopped ||
		env.Status == developmentenvironment.StatusStopped ||
		env.Status == developmentenvironment.StatusStopping {
		return true, false, true
	}
	if env.DesiredState == developmentenvironment.DesiredRunning && isEnvWaking(env, checkingInitial) {
		return false, true, true
	}
	return false, false, false
}

func isEnvWaking(env developmentenvironment.Environment, checkingInitial bool) bool {
	if env.Ready && checkingInitial {
		return true
	}
	switch env.Status {
	case developmentenvironment.StatusCreating, developmentenvironment.StatusStarting, "pending":
		return true
	default:
		return false
	}
}
