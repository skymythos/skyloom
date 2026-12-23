package enterpriseconnectortest

import (
	"context"
	"time"

	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
)

func expirePendingRefresh(value memoryConnection, now time.Time) memoryConnection {
	value.credential.Token = enterpriseconnector.TokenEnvelope{}
	value.credential.ExpiresAt = nil
	value.credential.RefreshTokenExpiresAt = nil
	value.credential.Generation++
	value.credential.RefreshState = enterpriseconnector.RefreshReauthorize
	value.credential.RefreshLeaseID = ""
	value.credential.RefreshDeadline = nil
	value.credential.RefreshRetryAt = nil
	value.connection.ExpiresAt = nil
	value.connection.UpdatedAt = now
	return value
}

func (r *MemoryRepository) TryClaimCredentialRefresh(ctx context.Context, claim enterpriseconnector.CredentialRefreshClaim) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !enterpriseconnector.ValidRefreshClaim(claim) {
		return false, enterpriseconnector.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.connections[claim.ConnectionID]
	if !ok || value.connection.Status != enterpriseconnector.ConnectionActive || value.connection.Revision != claim.ConnectionRevision {
		return false, nil
	}
	if expiredMemoryRefresh(value.credential, claim.Now) {
		r.connections[claim.ConnectionID] = expirePendingRefresh(value, claim.Now)
		return false, nil
	}
	if !canClaimRefresh(value.credential, claim) {
		return false, nil
	}
	value.credential.RefreshState = enterpriseconnector.RefreshPending
	value.credential.RefreshLeaseID = claim.LeaseID
	value.credential.RefreshDeadline = copyTime(&claim.Deadline)
	value.credential.RefreshRetryAt = nil
	r.connections[claim.ConnectionID] = value
	return true, nil
}

func canClaimRefresh(credential enterpriseconnector.ConnectionCredential, claim enterpriseconnector.CredentialRefreshClaim) bool {
	if credential.Generation != claim.Generation || credential.RefreshState == enterpriseconnector.RefreshPending || credential.RefreshState == enterpriseconnector.RefreshReauthorize {
		return false
	}
	return credential.RefreshState == enterpriseconnector.RefreshIdle || credential.RefreshState == enterpriseconnector.RefreshRetry && credential.RefreshRetryAt != nil && !claim.Now.Before(*credential.RefreshRetryAt)
}

func expiredMemoryRefresh(credential enterpriseconnector.ConnectionCredential, now time.Time) bool {
	return credential.RefreshState == enterpriseconnector.RefreshPending && credential.RefreshDeadline != nil && !now.Before(*credential.RefreshDeadline)
}

func (r *MemoryRepository) FinishCredentialRefresh(ctx context.Context, claim enterpriseconnector.CredentialRefreshClaim, result enterpriseconnector.CredentialRefreshResult, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !enterpriseconnector.ValidRefreshClaim(claim) || now.IsZero() {
		return enterpriseconnector.ErrInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	value, ok := r.connections[claim.ConnectionID]
	next, persist, err := finishMemoryClaim(value, ok, claim, result, now)
	if persist {
		r.connections[claim.ConnectionID] = next
	}
	return err
}

func finishMemoryClaim(value memoryConnection, exists bool, claim enterpriseconnector.CredentialRefreshClaim, result enterpriseconnector.CredentialRefreshResult, now time.Time) (memoryConnection, bool, error) {
	if !exists || value.connection.Status != enterpriseconnector.ConnectionActive || value.connection.Revision != claim.ConnectionRevision {
		return value, false, enterpriseconnector.ErrRevisionConflict
	}
	if expiredMemoryRefresh(value.credential, now) {
		return expirePendingRefresh(value, now), true, enterpriseconnector.ErrRevisionConflict
	}
	if value.credential.Generation != claim.Generation || value.credential.RefreshState != enterpriseconnector.RefreshPending || value.credential.RefreshLeaseID != claim.LeaseID {
		return value, false, enterpriseconnector.ErrRevisionConflict
	}
	if !enterpriseconnector.ValidRefreshResult(result, now) {
		return value, false, enterpriseconnector.ErrInvalid
	}
	return applyRefreshResult(value, result, now), true, nil
}

func applyRefreshResult(value memoryConnection, result enterpriseconnector.CredentialRefreshResult, now time.Time) memoryConnection {
	if result.Phase == enterpriseconnector.RefreshReauthorize {
		return expirePendingRefresh(value, now)
	}
	value.credential.Generation++
	value.credential.RefreshLeaseID = ""
	value.credential.RefreshDeadline = nil
	value.credential.RefreshRetryAt = nil
	value.credential.RefreshState = result.Phase
	value.connection.UpdatedAt = now
	switch result.Phase {
	case enterpriseconnector.RefreshIdle:
		value.credential.Token = result.Credential.Token
		value.credential.ExpiresAt = copyTime(result.Credential.ExpiresAt)
		value.credential.RefreshTokenExpiresAt = copyTime(result.Credential.RefreshTokenExpiresAt)
		value.connection.ExpiresAt = copyTime(result.Credential.ExpiresAt)
		if result.Scopes != nil {
			if !enterpriseconnector.SameScopeSet(value.connection.GrantedScopes, result.Scopes) {
				value.connection.Revision++
			}
			value.connection.GrantedScopes = cloneStrings(result.Scopes)
		}
	case enterpriseconnector.RefreshRetry:
		value.credential.RefreshRetryAt = copyTime(result.RetryAt)
	}
	return value
}
