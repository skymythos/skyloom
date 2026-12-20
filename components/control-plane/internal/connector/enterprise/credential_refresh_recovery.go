package enterpriseconnector

import (
	"context"
	"errors"
	"time"
)

// releaseUnsentRefreshClaim 只收敛尚未开始 HTTP 的 claim 提交确认丢失。
// 数据库确认本次 lease/generation 仍由调用方持有 → 保留密文并退避；
// 无法确认、已撤权或被其他代次替代 → 不修改，更不能重放 RT。
func (s *service) releaseUnsentRefreshClaim(ctx context.Context, claim credentialRefreshClaim, original error) error {
	recoveryCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	connection, credential, err := s.repository.GetConnection(recoveryCtx, claim.ConnectionID)
	if err != nil || !ownsUnsentRefreshClaim(connection, credential, claim) {
		return original
	}
	return s.finishRefreshFailure(ctx, claim, ErrProviderUnavailable)
}

func ownsUnsentRefreshClaim(connection ContentConnection, credential connectionCredential, claim credentialRefreshClaim) bool {
	return connection.Status == ConnectionActive && connection.Revision == claim.ConnectionRevision &&
		credential.Generation == claim.Generation && credential.RefreshState == refreshPending && credential.RefreshLeaseID == claim.LeaseID
}

// larkConnectionView 投影既有 expired 状态，不改变持久授权 revision 或 revoke 事实。
// UAT 过期但 RT 可用仍 active；永久失效/确实无 RT 才引导重新授权。
func (s *service) larkConnectionView(ctx context.Context, connection ContentConnection) (ContentConnection, error) {
	if !isLarkProvider(connection.Provider) || connection.Status != ConnectionActive {
		return connection, nil
	}
	_, credential, err := s.repository.GetConnection(ctx, connection.ID)
	if err != nil {
		return ContentConnection{}, err
	}
	if s.larkGrantRequiresAuthorization(ctx, connection, credential) {
		connection.Status = ConnectionExpired
	}
	return connection, nil
}

func (s *service) larkGrantRequiresAuthorization(ctx context.Context, connection ContentConnection, credential connectionCredential) bool {
	now := credentialObservedTime(credential, s.now())
	if credential.RefreshState == refreshReauthorize {
		return true
	}
	if credential.RefreshState == refreshPending {
		return credential.RefreshDeadline == nil || !now.Before(*credential.RefreshDeadline)
	}
	if credential.ExpiresAt != nil && now.Before(*credential.ExpiresAt) {
		return false
	}
	grant, err := s.decodeConnectionGrant(ctx, connection, credential)
	return errors.Is(err, ErrAuthorization) || err == nil && !usableRefreshToken(grant, now)
}

// PG 读取时附带同次查询的权威时间；内存库沿既有可注入时钟测试。
func credentialObservedTime(credential connectionCredential, fallback time.Time) time.Time {
	if !credential.ObservedAt.IsZero() {
		return credential.ObservedAt
	}
	return fallback
}
