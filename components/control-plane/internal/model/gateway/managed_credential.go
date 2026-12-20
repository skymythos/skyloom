package llmgateway

import (
	"context"
	"crypto/subtle"
	"errors"
	"strings"
)

// EnsureManagedCurrent 用最后交付版本写入个人 Key；回执丢失可认领同一密钥，
// 手工替换或删除则返回版本冲突。密文只绑定配置指定的端点快照，不能随并发编辑重定向。
func (r *Registry) EnsureManagedCurrent(ctx context.Context, request SetCredentialRequest, baseURL string) (CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if err = r.authorizePersonalCredentials(ctx, userID); err != nil {
		return CredentialStatus{}, err
	}
	value, err := r.managedGatewaySnapshot(ctx, request.GatewayID, baseURL)
	if err != nil {
		return CredentialStatus{}, err
	}
	current, err := r.repository.GetCredential(ctx, userID, request.GatewayID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return CredentialStatus{}, err
	}
	matched, err := r.existingManagedCurrent(ctx, value, current, request)
	if err != nil || matched {
		return status(current), err
	}
	if !validManagedSecret(request.APIKey) {
		return CredentialStatus{}, ErrInvalid
	}
	revision := request.ExpectedRevision + 1
	ciphertext, wrapped, err := r.encryptBoundGateway(ctx, value, request.APIKey, credentialAAD(userID, value.ID, revision))
	if err != nil {
		return CredentialStatus{}, err
	}
	saved, err := r.repository.SaveCredential(ctx, encryptedCredential{UserID: userID, GatewayID: value.ID, Ciphertext: ciphertext, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), Configured: true, Revision: revision, UpdatedAt: r.now().UTC()}, request.ExpectedRevision)
	return status(saved), err
}

func (r *Registry) existingManagedCurrent(ctx context.Context, value Gateway, current encryptedCredential, request SetCredentialRequest) (bool, error) {
	if current.Configured {
		secret, err := r.decryptBoundGateway(ctx, value, current.Ciphertext, current.WrappedDEK, current.KeyVersion, credentialAAD(current.UserID, value.ID, current.Revision))
		if err != nil {
			return false, err
		}
		if subtle.ConstantTimeCompare([]byte(secret), []byte(request.APIKey)) == 1 {
			return true, nil
		}
	}
	return false, checkManagedRevision(current.Revision, current.Configured, request.ExpectedRevision)
}

// EnsureManagedPlatform 交付独立项目 Key，不能覆盖管理员已更改的凭据版本。
// 已加密写入、回执未落地时，同一远端 Key 可恢复认领，重复同步不轮换。
func (r *Registry) EnsureManagedPlatform(ctx context.Context, request SetPlatformCredentialRequest, baseURL string) (PlatformCredentialStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return PlatformCredentialStatus{}, err
	}
	value, err := r.managedGatewaySnapshot(ctx, request.GatewayID, baseURL)
	if err != nil {
		return PlatformCredentialStatus{}, err
	}
	current, err := r.repository.GetPlatformCredential(ctx, request.GatewayID, 0)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return PlatformCredentialStatus{}, err
	}
	matched, err := r.existingManagedPlatform(ctx, value, current, request)
	if err != nil || matched {
		return platformStatus(current), err
	}
	input := EmbeddingCredentialInput{APIKey: request.APIKey, ExpectedRevision: request.ExpectedRevision}
	encrypted, err := r.encryptEmbeddingCredential(ctx, value, input)
	if err != nil {
		return PlatformCredentialStatus{}, err
	}
	saved, err := r.repository.SavePlatformCredential(ctx, encrypted, request.ExpectedRevision)
	return platformStatus(saved), err
}

func (r *Registry) existingManagedPlatform(ctx context.Context, value Gateway, current encryptedPlatformCredential, request SetPlatformCredentialRequest) (bool, error) {
	if current.Configured {
		secret, err := r.decryptBoundGateway(ctx, value, current.Ciphertext, current.WrappedDEK, current.KeyVersion, platformAuthAAD(current))
		if err != nil {
			return false, err
		}
		if subtle.ConstantTimeCompare([]byte(secret), []byte(request.APIKey)) == 1 {
			return true, nil
		}
	}
	return false, checkManagedRevision(current.Revision, current.Configured, request.ExpectedRevision)
}

func validManagedSecret(secret string) bool {
	return secret != "" && len(secret) <= 16<<10 && strings.TrimSpace(secret) == secret && !strings.ContainsAny(secret, "\r\n")
}

func checkManagedRevision(actual uint64, configured bool, expected uint64) error {
	if actual != expected || actual > 0 && !configured {
		return ErrRevisionConflict
	}
	return nil
}
