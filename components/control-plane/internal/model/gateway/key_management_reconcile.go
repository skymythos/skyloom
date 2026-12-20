package llmgateway

import (
	"context"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway/keymanagement"
)

type keyDelivery struct {
	gatewayID, subjectID, keyID, ciphertext, keyVersion, problem, remoteMemberID string
	generation                                                                   int64
	attempted, suspended, retiring, replacing, suspending                        bool
	credentialRevision                                                           uint64
}

type keyManagementIdentities interface {
	ResolveActivePrincipal(context.Context, string) (identity.Principal, error)
}

// RunKeyManagement serves provisioned and retired accounts from durable receipts.
func (r *Registry) RunKeyManagement(ctx context.Context, installation string, users identity.Repository, principals keyManagementIdentities, onError func(error)) {
	store, ok := r.repository.(*PostgresRepository)
	if !ok || store.pool == nil || installation == "" {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if err := r.reconcileKeyManagement(ctx, store, installation, users, principals); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Registry) reconcileKeyManagement(ctx context.Context, store *PostgresRepository, installation string, users identity.Repository, principals keyManagementIdentities) error {
	ids, err := store.keyConfigIDs(ctx)
	if err != nil || len(ids) == 0 {
		return err
	}
	all, err := users.ListUsers(ctx)
	if err != nil {
		return err
	}
	active := make(map[string]bool)
	for _, user := range all {
		if user.Status == identity.UserActive && !user.IsService() {
			active[user.ID] = true
		}
	}
	var failures []error
	for _, id := range ids {
		err = store.withKeyManagementLock(ctx, id, func() error {
			return r.reconcileGatewayKeys(ctx, store, id, installation, active, principals)
		})
		if err != nil && !errors.Is(err, errKeyManagementBusy) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

type keyReconciliation struct {
	registry      *Registry
	store         *PostgresRepository
	config        keyConfig
	installation  string
	gatewayUsable bool
	principals    keyManagementIdentities
}

func (r *Registry) reconcileGatewayKeys(ctx context.Context, store *PostgresRepository, id, installation string, active map[string]bool, principals keyManagementIdentities) error {
	c, err := store.keyConfig(ctx, id)
	if err != nil {
		return err
	}
	receipts, err := store.keyDeliveries(ctx, id)
	if err != nil {
		return err
	}
	gatewayErr := r.CheckManagedGateway(ctx, c.GatewayID, c.inferenceURL)
	if gatewayErr != nil && !errors.Is(gatewayErr, ErrNotFound) && !errors.Is(gatewayErr, ErrRevisionConflict) {
		return gatewayErr
	}
	job := keyReconciliation{r, store, c, installation, gatewayErr == nil, principals}
	return job.run(ctx, active, receipts)
}

func (job keyReconciliation) run(ctx context.Context, active map[string]bool, receipts []keyDelivery) error {
	previous := len(receipts)
	if job.config.Enabled && job.gatewayUsable {
		receipts = append(receipts, pendingKeyDeliveries(job.config.GatewayID, active, receipts)...)
	}
	var failures []error
	existingWork := 0
	for index, receipt := range receipts {
		if index < previous && existingWork == 8 {
			continue
		}
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}
		if !job.needsWork(ctx, receipt, active[receipt.subjectID]) {
			continue
		}
		if index < previous {
			existingWork++
		}
		if err := job.process(ctx, receipt, active[receipt.subjectID]); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// pendingKeyDeliveries reserves a portion of each round for first-time users.
func pendingKeyDeliveries(gatewayID string, active map[string]bool, receipts []keyDelivery) []keyDelivery {
	seen := make(map[string]bool, len(receipts))
	for _, receipt := range receipts {
		seen[receipt.subjectID] = true
	}
	var pending []keyDelivery
	for id := range active {
		if seen[id] {
			continue
		}
		pending = append(pending, keyDelivery{gatewayID: gatewayID, subjectID: id, generation: 1})
		if len(pending) == 4 {
			break
		}
	}
	return pending
}

func (d keyDelivery) hasRemoteAttempt() bool {
	return d.attempted || d.keyID != ""
}

func (job keyReconciliation) needsWork(ctx context.Context, d keyDelivery, active bool) bool {
	if d.suspending {
		return true
	}
	if !active || !job.gatewayUsable {
		return !d.suspended && d.hasRemoteAttempt()
	}
	if d.suspended {
		return job.config.Enabled
	}
	if d.pendingDelivery() {
		return job.config.Enabled || d.hasRemoteAttempt()
	}
	return job.credentialNeedsWork(ctx, d)
}

func (d keyDelivery) pendingDelivery() bool {
	return d.credentialRevision == 0 || d.replacing || d.problem != ""
}

func (job keyReconciliation) credentialNeedsWork(ctx context.Context, d keyDelivery) bool {
	head, err := job.registry.repository.GetCredential(ctx, d.subjectID, d.gatewayID)
	return err != nil || !head.Configured || head.Revision != d.credentialRevision
}

func (job keyReconciliation) shouldSuspend(d keyDelivery, active bool) bool {
	return d.suspending || !active || !job.gatewayUsable || !job.config.Enabled && (d.credentialRevision == 0 || d.replacing)
}

func keyDeliveryProblem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrRevisionConflict):
		return "credential_conflict"
	case errors.Is(err, keymanagement.ErrOutcomeUnknown):
		return "grant_outcome_unknown"
	case errors.Is(err, keymanagement.ErrAmbiguous):
		return "duplicate_remote_keys"
	case errors.Is(err, errMissingApiGoMember):
		return "apigo_member_unmatched"
	case errors.Is(err, keymanagement.ErrUnauthenticated):
		return "management_authentication_failed"
	case errors.Is(err, ErrSecretUnavailable):
		return "local_credential_unavailable"
	default:
		return "management_unavailable"
	}
}
