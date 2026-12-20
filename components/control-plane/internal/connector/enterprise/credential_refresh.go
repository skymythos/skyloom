package enterpriseconnector

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	credentialRefreshAhead   = 30 * time.Second
	credentialRefreshLease   = 30 * time.Second
	credentialRefreshTimeout = 10 * time.Second
	credentialRefreshBudget  = 20 * time.Second
	credentialRefreshBackoff = 5 * time.Second
)

func (s *service) unwrapGrantedCredential(ctx context.Context, connection ContentConnection, credential connectionCredential, provider Provider) (grantedCredential, error) {
	if isLarkProvider(connection.Provider) {
		return s.larkGrantedCredential(ctx, connection)
	}
	return s.unwrapLegacyGrantedCredential(ctx, connection, credential, provider)
}

// larkGrantedCredential 沿原加密凭据按需续期，跨进程由 repository 的持久 claim 互斥。
// generation=2 的过期 UAT → 一次 RT 请求、原子保存 generation=3，等待者读取 3；
// 撤权/过期 claim/不确定刷新结果 → 不使用旧 RT 重试，不把未落库的新 token 交给调用方。
func (s *service) larkGrantedCredential(ctx context.Context, original ContentConnection) (grantedCredential, error) {
	for {
		if err := ctx.Err(); err != nil {
			return grantedCredential{}, err
		}
		connection, credential, err := s.repository.GetConnection(ctx, original.ID)
		if err != nil {
			return grantedCredential{}, err
		}
		if !sameContentAuthority(connection, original) {
			return grantedCredential{}, ErrConnectionRevoked
		}
		if credential.RefreshState == refreshReauthorize {
			return grantedCredential{}, ErrAuthorization
		}
		if usableLarkCredential(credential, credentialObservedTime(credential, s.now())) {
			return s.decodeConnectionGrant(ctx, connection, credential)
		}
		if refreshCoolingDown(credential, credentialObservedTime(credential, s.now())) {
			return grantedCredential{}, ErrProviderUnavailable
		}
		if err = s.advanceCredentialRefresh(ctx, connection, credential); err != nil {
			return grantedCredential{}, err
		}
	}
}

func usableLarkCredential(credential connectionCredential, now time.Time) bool {
	return credential.RefreshState != refreshPending && credential.ExpiresAt != nil && credential.ExpiresAt.After(now.Add(credentialRefreshAhead))
}

func refreshCoolingDown(credential connectionCredential, now time.Time) bool {
	return credential.RefreshState == refreshRetry && credential.RefreshRetryAt != nil && now.Before(*credential.RefreshRetryAt)
}

// credentialReadiness 不触发网络或解密；过期但可按需续期的凭据仍可发现。
// 持久 reauthorize 或已超时 pending 必须重新授权，不能作为 ready 向模型承诺。
func credentialReadiness(credential connectionCredential, now time.Time) bool {
	if credential.Token.Ciphertext == "" || credential.RefreshState == refreshReauthorize || refreshCoolingDown(credential, now) {
		return false
	}
	if credential.RefreshState == refreshPending {
		return credential.RefreshDeadline != nil && now.Before(*credential.RefreshDeadline)
	}
	if credential.ExpiresAt != nil && now.Before(*credential.ExpiresAt) {
		return true
	}
	return credential.RefreshTokenExpiresAt == nil || now.Before(*credential.RefreshTokenExpiresAt)
}

func (s *service) advanceCredentialRefresh(ctx context.Context, connection ContentConnection, credential connectionCredential) error {
	leaseID, err := randomText(24)
	if err != nil {
		return err
	}
	now := s.now()
	claim := credentialRefreshClaim{ConnectionID: connection.ID, ConnectionRevision: connection.Revision, Generation: credential.Generation, LeaseID: leaseID, Now: now, Deadline: now.Add(credentialRefreshLease)}
	acquired, err := s.repository.TryClaimCredentialRefresh(ctx, claim)
	if err != nil {
		return s.releaseUnsentRefreshClaim(ctx, claim, err)
	}
	if acquired {
		return s.runCredentialRefresh(ctx, connection, credential, claim)
	}
	timer := time.NewTimer(20 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (s *service) decodeConnectionGrant(ctx context.Context, connection ContentConnection, credential connectionCredential) (grantedCredential, error) {
	payload, err := s.unwrap(ctx, credential.Token, []byte("enterpriseconnector:connection:"+connection.ID))
	if err != nil {
		return grantedCredential{}, err
	}
	access, refresh, _ := strings.Cut(string(payload), "\n")
	if access == "" {
		return grantedCredential{}, ErrAuthorization
	}
	return grantedCredential{AccessToken: access, RefreshToken: refresh, ExpiresAt: copyTime(credential.ExpiresAt), RefreshTokenExpiresAt: copyTime(credential.RefreshTokenExpiresAt), Scopes: cloneStrings(connection.GrantedScopes), TenantID: connection.ExternalTenantID, Subject: connection.ExternalSubject, CredentialGeneration: credential.Generation}, nil
}

func (s *service) runCredentialRefresh(ctx context.Context, connection ContentConnection, credential connectionCredential, claim credentialRefreshClaim) error {
	ctx, cancelBudget := context.WithTimeout(ctx, credentialRefreshBudget)
	defer cancelBudget()
	grant, err := s.decodeConnectionGrant(ctx, connection, credential)
	if err != nil {
		if errors.Is(err, ErrAuthorization) {
			return s.finishRefreshFailure(ctx, claim, err)
		}
		// 尚未发送 RT；密钥服务不可用时保留原密文，恢复后再续期。
		return s.finishRefreshFailure(ctx, claim, ErrProviderUnavailable)
	}
	if !usableRefreshToken(grant, s.now()) {
		return s.finishRefreshFailure(ctx, claim, ErrAuthorization)
	}
	runtime, ok := s.provider(ctx, connection.OrganizationID, connection.Provider, PurposeContentGrant)
	if !ok {
		return s.finishRefreshFailure(ctx, claim, ErrProviderUnavailable)
	}
	if err = s.verifyRefreshConfig(ctx, connection, runtime); err != nil {
		return s.finishRefreshFailure(ctx, claim, ErrProviderUnavailable)
	}
	refreshCtx, cancel := context.WithTimeout(ctx, credentialRefreshTimeout)
	defer cancel()
	refreshed, err := runtime.provider.RefreshContentGrant(refreshCtx, grant.RefreshToken)
	if err != nil {
		return s.finishRefreshFailure(ctx, claim, err)
	}
	if !validRefreshedGrant(connection, grant, refreshed, s.now()) {
		return s.finishRefreshFailure(ctx, claim, ErrAuthorization)
	}
	if err = s.verifyRefreshAfterResponse(ctx, connection, runtime); err != nil {
		return s.finishRefreshFailure(ctx, claim, ErrAuthorization)
	}
	return s.persistRefreshedGrant(ctx, connection, claim, refreshed)
}

func usableRefreshToken(grant grantedCredential, now time.Time) bool {
	return grant.RefreshToken != "" && (grant.RefreshTokenExpiresAt == nil || now.Before(*grant.RefreshTokenExpiresAt))
}

func validRefreshedGrant(connection ContentConnection, previous, fresh grantedCredential, now time.Time) bool {
	return validRotatedTokens(previous, fresh) && fresh.ExpiresAt != nil && fresh.ExpiresAt.After(now.Add(credentialRefreshAhead)) &&
		(fresh.TenantID == "" || fresh.TenantID == connection.ExternalTenantID) && (fresh.Subject == "" || fresh.Subject == connection.ExternalSubject)
}

func validRotatedTokens(previous, fresh grantedCredential) bool {
	return validCredentialToken(fresh.AccessToken) && validCredentialToken(fresh.RefreshToken) && fresh.RefreshToken != previous.RefreshToken
}

func validCredentialToken(token string) bool {
	return token != "" && token == strings.TrimSpace(token) && !strings.ContainsAny(token, "\r\n")
}

func (s *service) persistRefreshedGrant(ctx context.Context, connection ContentConnection, claim credentialRefreshClaim, grant grantedCredential) error {
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	wrapped, err := s.wrap(finalCtx, []byte(grant.AccessToken+"\n"+grant.RefreshToken), []byte("enterpriseconnector:connection:"+connection.ID))
	if err != nil {
		return s.finishRefreshFailure(ctx, claim, ErrAuthorization)
	}
	credential := connectionCredential{ConnectionID: connection.ID, Token: wrapped, ExpiresAt: copyTime(grant.ExpiresAt), RefreshTokenExpiresAt: copyTime(grant.RefreshTokenExpiresAt)}
	result := credentialRefreshResult{Phase: refreshIdle, Credential: credential, Scopes: refreshedScopes(connection.GrantedScopes, grant.Scopes)}
	if err = s.repository.FinishCredentialRefresh(finalCtx, claim, result, s.now()); err != nil {
		return err
	}
	return ctx.Err()
}

func refreshedScopes(previous, response []string) []string {
	if response == nil {
		return nil // 沿用原实际授权；不使用 App 可申请范围来推断新增授权。
	}
	set := make(map[string]bool, len(response))
	for _, scope := range response {
		set[scope] = true
	}
	result := []string{}
	for _, scope := range previous {
		if set[scope] {
			result = append(result, scope)
		}
	}
	return result
}

func (s *service) finishRefreshFailure(ctx context.Context, claim credentialRefreshClaim, failure error) error {
	phase := refreshFailurePhase(failure)
	result := credentialRefreshResult{Phase: phase}
	if phase == refreshRetry {
		next := s.now().Add(credentialRefreshBackoff)
		result.RetryAt = &next
	}
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := s.repository.FinishCredentialRefresh(finalCtx, claim, result, s.now()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if phase == refreshRetry {
		return ErrProviderUnavailable
	}
	return ErrAuthorization
}

func refreshFailurePhase(err error) credentialRefreshPhase {
	if failure, ok := errors.AsType[*larkRefreshFailure](err); ok {
		if failure.retry {
			return refreshRetry
		}
		return refreshReauthorize
	}
	if errors.Is(err, ErrProviderUnavailable) {
		return refreshRetry
	}
	return refreshReauthorize
}

func (s *service) verifyRefreshAfterResponse(ctx context.Context, connection ContentConnection, runtime providerRuntime) error {
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return s.verifyRefreshConfig(finalCtx, connection, runtime)
}
