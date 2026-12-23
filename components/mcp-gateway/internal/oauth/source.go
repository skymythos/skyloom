package oauth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/mcp-gateway/internal/storage"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/mcpgateway/v1"
)

// TokenForSource 只返回与当前发布源一致的授权；旧源的迟到 Begin 不能恢复已旋转密钥的授权。
// 例如旧 ClientSecret 的回调即使成功，新源仍得到 ErrAuthorizationRequired。
func (m *Manager) TokenForSource(ctx context.Context, id string, source api.Source) (string, error) {
	fingerprint, err := sourceFingerprint(source)
	if err != nil {
		return "", err
	}
	if _, err = m.grantForSource(ctx, id, fingerprint); err != nil {
		return "", err
	}
	token, err := m.Token(ctx, id)
	if err != nil {
		return "", err
	}
	current, err := m.grantForSource(ctx, id, fingerprint)
	if err != nil {
		return "", err
	}
	if current.AccessToken != token {
		return "", ErrAuthorizationRequired
	}
	return token, nil
}

// StatusForSource 将没有指纹或与当前源不一致的旧授权显示为需要重新授权。
// 存储不可用仍返回错误，不伪装成用户尚未授权。
func (m *Manager) StatusForSource(ctx context.Context, id string, source api.Source) (string, error) {
	status, err := m.Status(ctx, id)
	if err != nil || status != "authorized" {
		return status, err
	}
	fingerprint, err := sourceFingerprint(source)
	if err != nil {
		return "", err
	}
	_, err = m.grantForSource(ctx, id, fingerprint)
	if errors.Is(err, ErrAuthorizationRequired) {
		return "authorization_required", nil
	}
	if errors.Is(err, ErrRevoked) {
		return "revoked", nil
	}
	if err != nil {
		return "", err
	}
	return "authorized", nil
}

func (m *Manager) grantForSource(ctx context.Context, id, fingerprint string) (grant, error) {
	current, _, err := m.readGrant(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return current, ErrAuthorizationRequired
	}
	if err != nil {
		return current, err
	}
	if err := usableGrant(current); err != nil {
		return current, err
	}
	if current.Client.SourceFingerprint == "" || current.Client.SourceFingerprint != fingerprint {
		return current, ErrAuthorizationRequired
	}
	return current, nil
}

func sourceFingerprint(source api.Source) (string, error) {
	data, err := json.Marshal([]any{source.Type, source.URL, source.Auth})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}
