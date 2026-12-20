package application

import (
	"context"
	"log/slog"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
)

type localCloneReconciler interface {
	ReconcileRepositoryClones(context.Context, iam.Principal) error
}

type cloneRecoveryRetry struct {
	delay time.Duration
	after time.Time
}

// runRepositoryCloneRecovery 复用个人环境目录和服务生命周期；执行状态仍全部留在 Runner。
func runRepositoryCloneRecovery(ctx context.Context, owners collaborationOwners, principals collaborationPrincipals, local localCloneReconciler) {
	retries := map[string]cloneRecoveryRetry{}
	delay := 5 * time.Second
	for {
		err := reconcileRepositoryCloneOwners(ctx, owners, principals, local, retries)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			delay = nextCloneRecoveryDelay(delay)
			slog.Warn("读取克隆恢复环境目录失败，将退避重试")
		} else {
			delay = 5 * time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func reconcileRepositoryCloneOwners(ctx context.Context, owners collaborationOwners, principals collaborationPrincipals, local localCloneReconciler, retries map[string]cloneRecoveryRetry) error {
	listCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	records, err := owners.ListPersonalEnvironments(listCtx)
	cancel()
	if err != nil {
		return err
	}
	for _, record := range records {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if record.DeletedAt != nil || record.DesiredState != developmentenvironment.DesiredRunning {
			delete(retries, record.UserID)
			continue
		}
		prior := retries[record.UserID]
		if time.Now().Before(prior.after) {
			continue
		}
		err = reconcileRepositoryCloneOwner(ctx, principals, local, record.UserID)
		if err == nil {
			delete(retries, record.UserID)
			continue
		}
		delay := nextCloneRecoveryDelay(prior.delay)
		retries[record.UserID] = cloneRecoveryRetry{delay: delay, after: time.Now().Add(delay)}
	}
	return nil
}

func reconcileRepositoryCloneOwner(ctx context.Context, principals collaborationPrincipals, local localCloneReconciler, user string) error {
	callCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	principal, err := principals.ResolveActivePrincipal(callCtx, user)
	if err != nil {
		return err
	}
	if principal.SubjectID != user || principal.Status != iam.UserActive || principal.IsService() {
		return iam.ErrAuthenticationFailed
	}
	return local.ReconcileRepositoryClones(callCtx, principal)
}

func nextCloneRecoveryDelay(previous time.Duration) time.Duration {
	if previous < 5*time.Second {
		return 5 * time.Second
	}
	return min(previous*2, time.Minute)
}
