package enterpriseconnector

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type lockedCredentialRefresh struct {
	status     ConnectionStatus
	revision   uint64
	scopes     []string
	generation uint64
	phase      credentialRefreshPhase
	leaseID    string
	deadline   *time.Time
	retryAt    *time.Time
}

// lockRefresh 先锁内容连接，再锁凭据；撤权和旧 UpdateCredential 使用相同顺序。
func (r *PostgresRepository) lockRefresh(ctx context.Context, tx pgx.Tx, id string) (lockedCredentialRefresh, error) {
	var state lockedCredentialRefresh
	err := tx.QueryRow(ctx, `SELECT status,revision,granted_scopes FROM enterprise_connector.content_connections WHERE id=$1 FOR UPDATE`, id).Scan(&state.status, &state.revision, &state.scopes)
	if err != nil {
		return state, refreshLookupError(err)
	}
	err = tx.QueryRow(ctx, `SELECT generation,refresh_state,refresh_lease_id,refresh_deadline,refresh_retry_at FROM enterprise_connector.connection_credentials WHERE connection_id=$1 FOR UPDATE`, id).Scan(&state.generation, &state.phase, &state.leaseID, &state.deadline, &state.retryAt)
	return state, refreshLookupError(err)
}

func refreshLookupError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func (r *PostgresRepository) TryClaimCredentialRefresh(ctx context.Context, claim credentialRefreshClaim) (bool, error) {
	if !validRefreshClaim(claim) {
		return false, ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	state, err := r.lockRefresh(ctx, tx, claim.ConnectionID)
	if err != nil {
		return false, refreshClaimLookupError(err)
	}
	// 租约时间由数据库生成；跨副本本地时钟偏移不能使刚领取的租约立即过期。
	dbNow, err := refreshDatabaseTime(ctx, tx)
	if err != nil {
		return false, err
	}
	return claimLockedRefresh(ctx, tx, state, claim, dbNow)
}

// claimLockedRefresh 在持有连接与凭据行锁时，按同一数据库时间处理过期或领取。
func claimLockedRefresh(ctx context.Context, tx pgx.Tx, state lockedCredentialRefresh, claim credentialRefreshClaim, dbNow time.Time) (bool, error) {
	if state.status != ConnectionActive || state.revision != claim.ConnectionRevision {
		return false, nil
	}
	if expiredRefresh(state, dbNow) {
		if err := expirePostgresRefresh(ctx, tx, claim.ConnectionID, dbNow); err != nil {
			return false, err
		}
		return false, tx.Commit(ctx)
	}
	if !claimableRefresh(state, claim, dbNow) {
		return false, nil
	}
	deadline := dbNow.Add(claim.Deadline.Sub(claim.Now))
	_, err := tx.Exec(ctx, `UPDATE enterprise_connector.connection_credentials SET refresh_state='refreshing',refresh_lease_id=$2,refresh_deadline=$3,refresh_retry_at=NULL,updated_at=$4 WHERE connection_id=$1`, claim.ConnectionID, claim.LeaseID, deadline, dbNow)
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func refreshClaimLookupError(err error) error {
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func expiredRefresh(state lockedCredentialRefresh, now time.Time) bool {
	return state.phase == refreshPending && state.deadline != nil && !now.Before(*state.deadline)
}

func claimableRefresh(state lockedCredentialRefresh, claim credentialRefreshClaim, dbNow time.Time) bool {
	credential := connectionCredential{Generation: state.generation, RefreshState: state.phase, RefreshRetryAt: state.retryAt}
	claim.Now = dbNow
	return canClaimRefresh(credential, claim)
}

func refreshDatabaseTime(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var now time.Time
	err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now)
	return now, err
}

func expirePostgresRefresh(ctx context.Context, tx pgx.Tx, id string, now time.Time) error {
	if _, err := tx.Exec(ctx, `UPDATE enterprise_connector.content_connections SET expires_at=NULL,updated_at=$2 WHERE id=$1`, id, now); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE enterprise_connector.connection_credentials SET ciphertext='',key_version='',expires_at=NULL,refresh_token_expires_at=NULL,generation=generation+1,refresh_state='reauthorize',refresh_lease_id='',refresh_deadline=NULL,refresh_retry_at=NULL,updated_at=$2 WHERE connection_id=$1`, id, now)
	return err
}

func (r *PostgresRepository) FinishCredentialRefresh(ctx context.Context, claim credentialRefreshClaim, result credentialRefreshResult, now time.Time) error {
	if !validRefreshClaim(claim) || now.IsZero() {
		return ErrInvalid
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	state, err := r.lockRefresh(ctx, tx, claim.ConnectionID)
	if err != nil {
		return refreshFinishLookupError(err)
	}
	dbNow, err := refreshDatabaseTime(ctx, tx)
	if err != nil {
		return err
	}
	if err := finishLockedRefresh(ctx, tx, state, claim, result, now, dbNow); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func finishLockedRefresh(ctx context.Context, tx pgx.Tx, state lockedCredentialRefresh, claim credentialRefreshClaim, result credentialRefreshResult, appNow, dbNow time.Time) error {
	if err := verifyLockedRefreshFinish(ctx, tx, state, claim, dbNow); err != nil {
		return err
	}
	result, err := normalizePostgresRefreshResult(result, appNow, dbNow)
	if err != nil {
		return err
	}
	if !validRefreshResult(result, dbNow) {
		return ErrInvalid
	}
	scopeChanged := result.Scopes != nil && !sameScopeSet(state.scopes, result.Scopes)
	if err := finishPostgresRefresh(ctx, tx, claim.ConnectionID, result, dbNow, scopeChanged); err != nil {
		return err
	}
	return nil
}

// retryAt 是调用方本机计算的相对退避；持久时间点必须改用数据库时钟。
func normalizePostgresRefreshResult(result credentialRefreshResult, appNow, dbNow time.Time) (credentialRefreshResult, error) {
	if result.Phase != refreshRetry || result.RetryAt == nil {
		return result, nil
	}
	delay := result.RetryAt.Sub(appNow)
	if delay <= 0 {
		return credentialRefreshResult{}, ErrInvalid
	}
	retryAt := dbNow.Add(delay)
	result.RetryAt = &retryAt
	return result, nil
}

func refreshFinishLookupError(err error) error {
	if errors.Is(err, ErrNotFound) {
		return ErrRevisionConflict
	}
	return err
}

func verifyLockedRefreshFinish(ctx context.Context, tx pgx.Tx, state lockedCredentialRefresh, claim credentialRefreshClaim, now time.Time) error {
	if state.status != ConnectionActive || state.revision != claim.ConnectionRevision {
		return ErrRevisionConflict
	}
	if expiredRefresh(state, now) {
		if err := expirePostgresRefresh(ctx, tx, claim.ConnectionID, now); err != nil {
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
		return ErrRevisionConflict
	}
	if state.generation != claim.Generation || state.phase != refreshPending || state.leaseID != claim.LeaseID {
		return ErrRevisionConflict
	}
	return nil
}

func finishPostgresRefresh(ctx context.Context, tx pgx.Tx, id string, result credentialRefreshResult, now time.Time, scopeChanged bool) error {
	switch result.Phase {
	case refreshIdle:
		return finishPostgresRefreshSuccess(ctx, tx, id, result, now, scopeChanged)
	case refreshRetry:
		return finishPostgresRefreshRetry(ctx, tx, id, result, now)
	case refreshReauthorize:
		return expirePostgresRefresh(ctx, tx, id, now)
	default:
		return ErrInvalid
	}
}

func finishPostgresRefreshSuccess(ctx context.Context, tx pgx.Tx, id string, result credentialRefreshResult, now time.Time, scopeChanged bool) error {
	if _, err := tx.Exec(ctx, `UPDATE enterprise_connector.content_connections SET expires_at=$2,updated_at=$3,granted_scopes=CASE WHEN $4::text[] IS NULL THEN granted_scopes ELSE $4::text[] END,revision=revision+CASE WHEN $5 THEN 1 ELSE 0 END WHERE id=$1`, id, result.Credential.ExpiresAt, now, result.Scopes, scopeChanged); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE enterprise_connector.connection_credentials SET ciphertext=$2,key_version=$3,expires_at=$4,refresh_token_expires_at=$5,generation=generation+1,refresh_state='',refresh_lease_id='',refresh_deadline=NULL,refresh_retry_at=NULL,updated_at=$6 WHERE connection_id=$1`, id, result.Credential.Token.Ciphertext, result.Credential.Token.KeyVersion, result.Credential.ExpiresAt, result.Credential.RefreshTokenExpiresAt, now)
	return err
}

func finishPostgresRefreshRetry(ctx context.Context, tx pgx.Tx, id string, result credentialRefreshResult, now time.Time) error {
	if _, err := tx.Exec(ctx, `UPDATE enterprise_connector.content_connections SET updated_at=$2 WHERE id=$1`, id, now); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE enterprise_connector.connection_credentials SET generation=generation+1,refresh_state='retry',refresh_lease_id='',refresh_deadline=NULL,refresh_retry_at=$2,updated_at=$3 WHERE connection_id=$1`, id, result.RetryAt, now)
	return err
}
