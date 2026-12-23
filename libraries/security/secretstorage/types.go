// Package secretstorage 提供 Fusion 平台两级可插拔密钥存储与多版本信封加密抽象。
// Tier 1（KeyProvider）负责多版本主密钥封装与解封（local-aes-multi / openbao-transit）；
// Tier 2（SecretStore）负责统一密文托管与外部引用解析（pg-encrypted / openbao KV v2）。
package secretstorage

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	// ProviderPGEncrypted 表示默认零外部依赖的控制面 PG 加密表存储后端。
	ProviderPGEncrypted = "pg-encrypted"
	// ProviderOpenBao 表示兼容 OpenBao 与 HashiCorp Vault KV v2 的外部密钥后端（PG 零密文）。
	ProviderOpenBao = "openbao"
	// ProviderExternalOpenBao 表示只读引用客户已在 OpenBao/Vault 预建的外部密钥路径。
	ProviderExternalOpenBao = "ext-openbao"
)

var (
	// ErrInvalid 表示输入参数、Scope 或 SecretRef 格式非法。
	ErrInvalid = errors.New("secretstorage: invalid input")
	// ErrNotFound 表示目标密钥不存在。
	ErrNotFound = errors.New("secretstorage: secret not found")
	// ErrScopeMismatch 表示请求方租户/工作区 Scope 与密钥归属不匹配。
	ErrScopeMismatch = errors.New("secretstorage: scope mismatch")
	// ErrKeyUnavailable 表示对应版本的解密主密钥不可用或认证标签校验失败。
	ErrKeyUnavailable = errors.New("secretstorage: key unavailable or ciphertext invalid")
	// ErrUnsupportedProvider 表示 SecretRef 指定了当前后端不支持的提供方。
	ErrUnsupportedProvider = errors.New("secretstorage: unsupported secret provider")
)

// Scope 标识一条密钥的租户归属与用途，作为 AEAD 关联数据（AAD）与越权读写校验依据。
type Scope struct {
	OrgID       string `json:"orgId,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	OwnerID     string `json:"ownerId,omitempty"`
	Purpose     string `json:"purpose"`
}

// Validate 校验 Scope 必填字段且不含换行或分隔控制符。
func (s Scope) Validate() error {
	if strings.TrimSpace(s.Purpose) == "" {
		return fmt.Errorf("%w: purpose is required", ErrInvalid)
	}
	for _, field := range []string{s.OrgID, s.WorkspaceID, s.OwnerID, s.Purpose} {
		if strings.ContainsAny(field, "\x00\r\n|") {
			return fmt.Errorf("%w: scope field contains forbidden character", ErrInvalid)
		}
	}
	return nil
}

// AAD 返回规范化后的租户关联数据字节，绑定组织、工作区、拥有者与用途。
func (s Scope) AAD() []byte {
	return []byte(strings.Join([]string{
		strings.TrimSpace(s.OrgID),
		strings.TrimSpace(s.WorkspaceID),
		strings.TrimSpace(s.OwnerID),
		strings.TrimSpace(s.Purpose),
	}, "|"))
}

// Equal 比较两个归一化后的 Scope 是否完全一致。
func (s Scope) Equal(other Scope) bool {
	return strings.TrimSpace(s.OrgID) == strings.TrimSpace(other.OrgID) &&
		strings.TrimSpace(s.WorkspaceID) == strings.TrimSpace(other.WorkspaceID) &&
		strings.TrimSpace(s.OwnerID) == strings.TrimSpace(other.OwnerID) &&
		strings.TrimSpace(s.Purpose) == strings.TrimSpace(other.Purpose)
}

// SecretRef 是业务表唯一保存的不透明密钥引用指针，例如 pg-encrypted://<id> 或 openbao://<id>。
type SecretRef string

// FormatSecretRef 构造规范的 <provider>://<locator> 密钥引用。
func FormatSecretRef(provider, locator string) (SecretRef, error) {
	p := strings.TrimSpace(provider)
	l := strings.TrimSpace(locator)
	if p == "" || l == "" || strings.ContainsAny(p+l, "\x00\r\n ") {
		return "", fmt.Errorf("%w: malformed secret ref", ErrInvalid)
	}
	return SecretRef(p + "://" + l), nil
}

// ParseSecretRef 将 SecretRef 拆解为提供方名称与内部定位符。
func ParseSecretRef(ref SecretRef) (provider, locator string, err error) {
	raw := strings.TrimSpace(string(ref))
	provider, locator, ok := strings.Cut(raw, "://")
	if !ok || provider == "" || locator == "" || strings.ContainsAny(raw, "\x00\r\n") {
		return "", "", fmt.Errorf("%w: invalid secret ref %q", ErrInvalid, ref)
	}
	return provider, locator, nil
}

// KeyProvider 定义 Tier 1 多版本信封加密提供方契约（支持平滑轮换历史密文）。
type KeyProvider interface {
	Name() string
	ActiveVersion() string
	Wrap(ctx context.Context, plaintext, aad []byte) (version, ciphertext string, err error)
	Unwrap(ctx context.Context, version, ciphertext string, aad []byte) ([]byte, error)
}

// SecretStore 定义 Tier 2 统一密文存储提供方契约，业务模块只持有 SecretRef。
type SecretStore interface {
	Provider() string
	Put(ctx context.Context, scope Scope, value []byte) (SecretRef, error)
	Get(ctx context.Context, scope Scope, ref SecretRef) ([]byte, error)
	Delete(ctx context.Context, scope Scope, ref SecretRef) error
	Rotate(ctx context.Context, scope Scope, ref SecretRef) error
	ValidateExternalRef(ctx context.Context, scope Scope, ref SecretRef) error
}
