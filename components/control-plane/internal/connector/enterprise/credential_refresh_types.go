package enterpriseconnector

import (
	"slices"
	"strings"
	"time"
)

type (
	CredentialRefreshPhase  = credentialRefreshPhase
	CredentialRefreshClaim  = credentialRefreshClaim
	CredentialRefreshResult = credentialRefreshResult
)

const (
	RefreshIdle        = refreshIdle
	RefreshPending     = refreshPending
	RefreshRetry       = refreshRetry
	RefreshReauthorize = refreshReauthorize
)

type credentialRefreshPhase string

const (
	refreshIdle        credentialRefreshPhase = ""
	refreshPending     credentialRefreshPhase = "refreshing"
	refreshRetry       credentialRefreshPhase = "retry"
	refreshReauthorize credentialRefreshPhase = "reauthorize"
)

// credentialRefreshClaim 在原凭据上签发一次持久刷新权，不另外存储 token。
// 例如 generation=2 只能由本次 lease 完成；撤权、已过期 lease 或 generation=3
// 都拒绝旧结果。过期的 pending 不重放旧 RT，而转为需重新授权。
type credentialRefreshClaim struct {
	ConnectionID, LeaseID string
	ConnectionRevision    uint64
	Generation            uint64
	Now, Deadline         time.Time
}

// credentialRefreshResult 只在持有当前 claim 时原子写回。idle 表示成功轮换，
// Scopes=nil 保留实际既有授权；非 nil（含空数组）表示供应商明确返回的范围。
// retry 保留密文并设置退避；reauthorize 清除密文，禁止不确定的旧 RT 重放。
type credentialRefreshResult struct {
	Phase      credentialRefreshPhase
	Credential connectionCredential
	Scopes     []string
	RetryAt    *time.Time
}

func ValidRefreshClaim(claim CredentialRefreshClaim) bool {
	return validRefreshClaim(claim)
}

func ValidRefreshResult(result CredentialRefreshResult, now time.Time) bool {
	return validRefreshResult(result, now)
}

func SameScopeSet(left, right []string) bool {
	return sameScopeSet(left, right)
}

func validRefreshClaim(claim credentialRefreshClaim) bool {
	return strings.TrimSpace(claim.ConnectionID) != "" && strings.TrimSpace(claim.LeaseID) != "" && claim.ConnectionRevision > 0 && claim.Generation > 0 && !claim.Now.IsZero() && claim.Deadline.After(claim.Now)
}

func canClaimRefresh(credential connectionCredential, claim credentialRefreshClaim) bool {
	if credential.Generation != claim.Generation || credential.RefreshState == refreshPending || credential.RefreshState == refreshReauthorize {
		return false
	}
	return credential.RefreshState == refreshIdle || credential.RefreshState == refreshRetry && credential.RefreshRetryAt != nil && !claim.Now.Before(*credential.RefreshRetryAt)
}

func validRefreshResult(result credentialRefreshResult, now time.Time) bool {
	switch result.Phase {
	case refreshIdle:
		return result.Credential.Token.Ciphertext != "" && result.Credential.Token.KeyVersion != "" && result.Credential.ExpiresAt != nil && result.Credential.ExpiresAt.After(now)
	case refreshRetry:
		return result.RetryAt != nil && result.RetryAt.After(now)
	case refreshReauthorize:
		return true
	default:
		return false
	}
}

func sameScopeSet(left, right []string) bool {
	left = uniqueStrings(left)
	right = uniqueStrings(right)
	slices.Sort(left)
	slices.Sort(right)
	return slices.Equal(left, right)
}
