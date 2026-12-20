package conversationpg

import (
	"context"
	"path"
	"strings"
	"sync"

	"github.com/SkyMythos-ai/fusion-harness/libraries/security/secretstorage"
)

// PersonalCredKind 标识必须物理排除出工作区可回滚 S3 快照的敏感个人凭据类型。
type PersonalCredKind string

const (
	// PersonalCredSubscription 对应 /home/fusion/.fusion/skybot-subscriptions/*（OAuth Token 不留历史版本）。
	// #nosec G101 -- 类型标识枚举值，不含真实密钥。
	PersonalCredSubscription PersonalCredKind = "skybot-subscription"
	// PersonalCredSSHKey 对应 /home/fusion/.ssh/* 私钥文件。
	// #nosec G101 -- 类型标识枚举值，不含真实密钥。
	PersonalCredSSHKey PersonalCredKind = "ssh-key"
)

// IsExcludedFromWorkspaceSnapshot 判断工作区路径是否属于禁止进入可回滚 S3 快照的敏感凭据目录。
func IsExcludedFromWorkspaceSnapshot(rawPath string) bool {
	cleaned := path.Clean("/" + strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/"))
	prefixes := []string{
		"/.fusion/skybot-subscriptions",
		"/home/fusion/.fusion/skybot-subscriptions",
		"/.ssh",
		"/home/fusion/.ssh",
	}
	for _, prefix := range prefixes {
		if cleaned == prefix || strings.HasPrefix(cleaned, prefix+"/") {
			return true
		}
	}
	return false
}

// PersonalCredsService 将个人订阅 OAuth 与 SSH 私钥独立托管在 SecretStore 中，
// 轮换写入时立即删除旧 SecretRef，绝不保留历史快照版本以防回滚覆盖新 Token。
type PersonalCredsService struct {
	store secretstorage.SecretStore
	mu    sync.RWMutex
	refs  map[string]secretstorage.SecretRef
}

// NewPersonalCredsService 构造个人敏感凭据分流服务。
func NewPersonalCredsService(store secretstorage.SecretStore) (*PersonalCredsService, error) {
	if store == nil {
		return nil, ErrInvalid
	}
	return &PersonalCredsService{
		store: store,
		refs:  make(map[string]secretstorage.SecretRef),
	}, nil
}

// Save 写入最新个人敏感凭据并销毁旧版本 SecretRef（零历史版本残留）。
func (p *PersonalCredsService) Save(ctx context.Context, orgID, userID string, kind PersonalCredKind, name string, secret []byte) (secretstorage.SecretRef, error) {
	key, scope, err := personalCredKeyAndScope(orgID, userID, kind, name)
	if err != nil || len(secret) == 0 {
		return "", ErrInvalid
	}
	newRef, err := p.store.Put(ctx, scope, secret)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	oldRef := p.refs[key]
	p.refs[key] = newRef
	p.mu.Unlock()

	if oldRef != "" && oldRef != newRef {
		_ = p.store.Delete(ctx, scope, oldRef)
	}
	return newRef, nil
}

// Load 按用户与凭据名称解密返回当前唯一活跃凭据。
func (p *PersonalCredsService) Load(ctx context.Context, orgID, userID string, kind PersonalCredKind, name string) ([]byte, error) {
	key, scope, err := personalCredKeyAndScope(orgID, userID, kind, name)
	if err != nil {
		return nil, ErrInvalid
	}
	p.mu.RLock()
	ref, ok := p.refs[key]
	p.mu.RUnlock()
	if !ok {
		return nil, ErrNotFound
	}
	return p.store.Get(ctx, scope, ref)
}

func personalCredKeyAndScope(orgID, userID string, kind PersonalCredKind, name string) (string, secretstorage.Scope, error) {
	uID := strings.TrimSpace(userID)
	n := strings.TrimSpace(name)
	if uID == "" || n == "" || strings.ContainsAny(n, "/\\\x00") {
		return "", secretstorage.Scope{}, ErrInvalid
	}
	if kind != PersonalCredSubscription && kind != PersonalCredSSHKey {
		return "", secretstorage.Scope{}, ErrInvalid
	}
	scope := secretstorage.Scope{
		OrgID:   strings.TrimSpace(orgID),
		OwnerID: uID,
		Purpose: "personal:" + string(kind),
	}
	return uID + "|" + string(kind) + "|" + n, scope, nil
}
