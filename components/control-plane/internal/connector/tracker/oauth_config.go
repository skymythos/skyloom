package trackerconnector

import (
	"context"
	"errors"
	"strings"
	"time"
)

// oauthClientIDLimit/oauthClientSecretLimit 约束管理员提交的 Jira OAuth app 配置，
// 避免把异常长度的值写入持久化或 OAuth 请求。
const (
	oauthClientIDLimit     = 256
	oauthClientSecretLimit = 4096
)

// SaveOAuthConfigRequest 是管理员保存部署级 Jira OAuth app 配置的输入；
// ExpectedRevision=0 表示首次配置，否则必须等于当前 revision。
type SaveOAuthConfigRequest struct {
	ConnectorID      string `json:"connectorId"`
	ClientID         string `json:"clientId"`
	ClientSecret     string `json:"clientSecret"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// OAuthConfigStatus 是部署级 OAuth app 配置的状态投影，绝不包含 client secret。
// 管理端用它判断是否需要配置/轮换 client secret。
type OAuthConfigStatus struct {
	ConnectorID      string     `json:"connectorId"`
	ClientID         string     `json:"clientId"`
	SecretConfigured bool       `json:"secretConfigured"`
	Revision         uint64     `json:"revision"`
	UpdatedAt        *time.Time `json:"updatedAt,omitempty"`
}

// OAuthAppConfig 是解密后的部署级 OAuth app 配置。ClientSecret 只在域内用于
// token 端点 Basic 认证，JSON 投影显式为 "-"：HTTP/Console 只能通过
// OAuthConfigStatus 判断是否已配置，绝不回传明文。
type OAuthAppConfig struct {
	ConnectorID  string    `json:"connectorId"`
	ClientID     string    `json:"clientId"`
	ClientSecret string    `json:"-"`
	Revision     uint64    `json:"revision"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// SaveOAuthConfig 保存（或轮换）部署级 Jira OAuth app 配置；只有 system admin
// 可以调用。client secret 立即加密，接口不回传明文。
//
// 输入：request.ConnectorID 必须是已存在的 jira provider connector；
// ClientID/ClientSecret 非空、无控制字符、长度受限；ExpectedRevision=0 表示
// 首次配置，否则必须等于当前 revision。
// 输出：只含 clientId/secretConfigured/revision/updatedAt 的状态投影。
// 失败：权限不足 ErrForbidden；字段/ provider 非法 ErrInvalid；connector 不存在
// ErrNotFound；revision 过期 ErrRevisionConflict；密钥缺失 ErrUnavailable。
func (r *Registry) SaveOAuthConfig(ctx context.Context, request SaveOAuthConfigRequest) (OAuthConfigStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return OAuthConfigStatus{}, err
	}
	if !idPattern.MatchString(request.ConnectorID) || !validOAuthClientID(request.ClientID) || !validOAuthClientSecret(request.ClientSecret) {
		return OAuthConfigStatus{}, ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, request.ConnectorID)
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	if connector.Provider != ProviderJira {
		return OAuthConfigStatus{}, ErrInvalid
	}
	ciphertext, wrapped, keyVersion, err := r.wrapOAuthSecret(ctx, request.ClientSecret, oauthConfigAAD(request.ConnectorID))
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	saved, err := r.repository.SaveOAuthConfig(ctx, oauthConfigRecord{
		ConnectorID:            request.ConnectorID,
		ClientID:               request.ClientID,
		ClientSecretCiphertext: ciphertext,
		WrappedDEK:             wrapped,
		KeyVersion:             keyVersion,
		UpdatedAt:              r.now().UTC(),
	}, request.ExpectedRevision)
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	return oauthConfigStatus(saved), nil
}

// OAuthConfigStatus 读取部署级 OAuth app 配置状态（不含 secret）；只有 system
// admin 可以调用。尚未配置时返回 ErrNotFound。
func (r *Registry) OAuthConfigStatus(ctx context.Context, connectorID string) (OAuthConfigStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return OAuthConfigStatus{}, err
	}
	if !idPattern.MatchString(connectorID) {
		return OAuthConfigStatus{}, ErrInvalid
	}
	record, err := r.repository.GetOAuthConfig(ctx, connectorID)
	if err != nil {
		return OAuthConfigStatus{}, err
	}
	return oauthConfigStatus(record), nil
}

// oauthConfigStatus 把持久化记录投影为不含 secret 的状态。
func oauthConfigStatus(record oauthConfigRecord) OAuthConfigStatus {
	updated := record.UpdatedAt
	return OAuthConfigStatus{
		ConnectorID:      record.ConnectorID,
		ClientID:         record.ClientID,
		SecretConfigured: record.ClientSecretCiphertext != "",
		Revision:         record.Revision,
		UpdatedAt:        &updated,
	}
}

// GetOAuthConfig 解密并返回部署级 OAuth app 配置。仅供域内 OAuth 客户端与运维
// 排障使用，调用方绝不能把 ClientSecret 投影到 HTTP 响应或日志；普通用户流程请
// 使用 loadOAuthConfig（不需要 admin 权限）。
func (r *Registry) GetOAuthConfig(ctx context.Context, connectorID string) (OAuthAppConfig, error) {
	if err := requireAdmin(ctx); err != nil {
		return OAuthAppConfig{}, err
	}
	if !idPattern.MatchString(connectorID) {
		return OAuthAppConfig{}, ErrInvalid
	}
	return r.loadOAuthConfig(ctx, connectorID)
}

// loadOAuthConfig 读取并解密部署级 OAuth app 配置；未配置或密钥不可用时返回
// ErrUnavailable，表示该 connector 的 OAuth 流程整体不可用。
func (r *Registry) loadOAuthConfig(ctx context.Context, connectorID string) (OAuthAppConfig, error) {
	record, err := r.repository.GetOAuthConfig(ctx, connectorID)
	if errors.Is(err, ErrNotFound) {
		return OAuthAppConfig{}, ErrUnavailable
	}
	if err != nil {
		return OAuthAppConfig{}, err
	}
	secret, err := r.unwrapOAuthSecret(ctx, record.ClientSecretCiphertext, record.WrappedDEK, record.KeyVersion, oauthConfigAAD(connectorID))
	if err != nil {
		return OAuthAppConfig{}, ErrUnavailable
	}
	return OAuthAppConfig{
		ConnectorID:  record.ConnectorID,
		ClientID:     record.ClientID,
		ClientSecret: secret,
		Revision:     record.Revision,
		UpdatedAt:    record.UpdatedAt,
	}, nil
}

// validOAuthClientID 校验 client id：非空、首尾无空白、≤256 字节、无控制字符。
func validOAuthClientID(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && len(value) <= oauthClientIDLimit && !strings.ContainsFunc(value, isControlRune)
}

// validOAuthClientSecret 校验 client secret：非空、首尾无空白、≤4KiB、无控制字符。
func validOAuthClientSecret(value string) bool {
	return value != "" && strings.TrimSpace(value) == value && len(value) <= oauthClientSecretLimit && !strings.ContainsFunc(value, isControlRune)
}
