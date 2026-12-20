package llmgateway

import (
	"context"
	"errors"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/credentialdelivery"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway/keymanagement"
)

type keyDeliveryAttempt struct {
	job       keyReconciliation
	delivery  keyDelivery
	active    bool
	backend   keymanagement.Backend
	principal identity.Principal
}

func (job keyReconciliation) process(ctx context.Context, d keyDelivery, active bool) error {
	remote, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	attempt := keyDeliveryAttempt{job: job, delivery: d, active: active}
	// 远端超时后仍用父 context 持久化回执。
	return credentialdelivery.Run(remote, ctx, credentialdelivery.Workflow{
		Acquire: attempt.acquire,
		Deliver: attempt.deliver,
		Record:  attempt.record,
	})
}

func (attempt *keyDeliveryAttempt) acquire(ctx context.Context) (credentialdelivery.Grant, bool, error) {
	job, d := attempt.job, &attempt.delivery
	backend, err := job.registry.keyBackend(ctx, job.config, job.installation, d.subjectID)
	if err != nil {
		return credentialdelivery.Grant{}, false, err
	}
	if apiGo, ok := backend.(*keymanagement.ApiGoClient); ok && d.remoteMemberID != "" {
		backend = apiGo.ForMember(d.remoteMemberID)
	}
	attempt.backend = backend
	if job.shouldSuspend(*d, attempt.active) {
		return credentialdelivery.Grant{}, false, job.suspend(ctx, backend, d)
	}
	principal, err := job.principals.ResolveActivePrincipal(ctx, d.subjectID)
	if errors.Is(err, identity.ErrNotFound) || errors.Is(err, identity.ErrForbidden) {
		return credentialdelivery.Grant{}, false, job.suspend(ctx, backend, d)
	}
	if err != nil {
		return credentialdelivery.Grant{}, false, err
	}
	attempt.principal = principal
	return job.acquireGrant(identity.WithPrincipal(ctx, principal), backend, d, principal.Email)
}

func (attempt *keyDeliveryAttempt) deliver(ctx context.Context, grant credentialdelivery.Grant) (uint64, error) {
	job, d := attempt.job, &attempt.delivery
	owned := identity.WithPrincipal(ctx, attempt.principal)
	status, err := job.registry.EnsureManagedCurrent(owned, SetCredentialRequest{
		GatewayID: d.gatewayID, APIKey: grant.Secret, ExpectedRevision: d.credentialRevision,
	}, job.config.inferenceURL)
	if errors.Is(err, ErrRevisionConflict) {
		return 0, errors.Join(err, job.suspend(owned, attempt.backend, d))
	}
	return status.Revision, err
}

func (attempt *keyDeliveryAttempt) record(ctx context.Context, result credentialdelivery.Result) error {
	d := &attempt.delivery
	if receipt := result.Receipt; receipt != nil {
		d.keyID, d.generation = receipt.KeyID, receipt.Generation
		d.credentialRevision, d.ciphertext, d.keyVersion = receipt.CredentialRevision, "", ""
		d.replacing = false
	}
	d.problem = keyDeliveryProblem(result.Err)
	return attempt.job.store.saveKeyDelivery(ctx, *d)
}
