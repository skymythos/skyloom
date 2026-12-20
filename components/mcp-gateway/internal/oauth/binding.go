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

// BindingID 按主体、环境、资产、用途及 OAuth 配置隔离授权，兼容版本直接使用同一授权键。
// 调用方须已验证 BindingRequest；只改变 Version/工具策略会复用，密钥轮换不会串写旧配置。
func (m *Manager) BindingID(ctx context.Context, legacyID string, binding api.BindingRequest) (string, error) {
	fingerprint, err := sourceFingerprint(binding.Source)
	if err != nil {
		return "", err
	}
	identity, err := json.Marshal([]string{binding.OwnerUserID, binding.WorkspaceID, binding.EnvironmentID, binding.AssetID, binding.Purpose, fingerprint})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(identity)
	id := "shared:" + hex.EncodeToString(digest[:])
	if err := m.adoptLegacyGrant(ctx, id, legacyID, fingerprint); err != nil {
		return "", err
	}
	return id, nil
}

// 仅在共享键缺失时接纳当前绑定的匹配旧授权；任何共享状态（含撤权墓碑）都禁止旧令牌回退。
func (m *Manager) adoptLegacyGrant(ctx context.Context, id, legacyID, fingerprint string) error {
	_, _, err := m.readGrant(ctx, id)
	if !errors.Is(err, storage.ErrNotFound) {
		return err
	}
	previous, _, err := m.readGrant(ctx, legacyID)
	if errors.Is(err, storage.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if previous.Status != "revoked" && (previous.Status != "authorized" || previous.Client.SourceFingerprint != fingerprint) {
		return nil
	}
	if m.now().Before(previous.RefreshingUntil) {
		return storage.ErrConflict
	}
	// 撤权或另一个版本先创建共享记录时，CAS 失败后以该记录为准。
	err = m.write(ctx, tokenKey(id), previous, 0)
	if errors.Is(err, storage.ErrConflict) {
		return nil
	}
	return err
}
