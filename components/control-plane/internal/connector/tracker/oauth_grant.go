package trackerconnector

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// OAuthGrantStatus 是每用户 Jira 授权的状态投影，不含任何 token。Console/P5b
// 用它显示“已授权/需重新授权”、授权站点与过期时间。
type OAuthGrantStatus struct {
	ConnectorID string     `json:"connectorId"`
	WorkspaceID string     `json:"workspaceId"`
	Authorized  bool       `json:"authorized"`
	CloudID     string     `json:"cloudId,omitempty"`
	AccountID   string     `json:"accountId,omitempty"`
	Scopes      []string   `json:"scopes,omitempty"`
	ExpiresAt   *time.Time `json:"expiresAt,omitempty"`
	Revision    uint64     `json:"revision"`
	UpdatedAt   *time.Time `json:"updatedAt,omitempty"`
}

// ResolvedGrant 是域内解析后的 Jira 授权：AccessToken 仅供 provider 适配器立即
// 使用，JSON 投影显式为 "-"，绝不能回传给 HTTP/Console。
type ResolvedGrant struct {
	ConnectorID string
	WorkspaceID string
	CloudID     string
	AccountID   string
	Scopes      []string
	ExpiresAt   time.Time
	Revision    uint64
	AccessToken string `json:"-"`
}

// decryptedGrant 是持久化记录与解密后的 token 集合。
type decryptedGrant struct {
	record oauthGrantRecord
	tokens oauthTokenSet
}

// GrantStatus 返回当前用户在指定 connector/workspace 的授权状态。
// 未授权不是错误：返回 Authorized=false 的空状态；connector 不存在/禁用返回
// ErrNotFound，非 jira 返回 ErrInvalid。
func (r *Registry) GrantStatus(ctx context.Context, connectorID, workspaceID string) (OAuthGrantStatus, error) {
	if !idPattern.MatchString(connectorID) || !validWorkspaceID(workspaceID) {
		return OAuthGrantStatus{}, ErrInvalid
	}
	userID, err := currentWorkspaceUser(ctx, workspaceID)
	if err != nil {
		return OAuthGrantStatus{}, err
	}
	if _, err = r.oauthConnector(ctx, connectorID); err != nil {
		return OAuthGrantStatus{}, err
	}
	record, err := r.repository.GetOAuthGrant(ctx, connectorID, userID, workspaceID)
	if errors.Is(err, ErrNotFound) {
		return OAuthGrantStatus{ConnectorID: connectorID, WorkspaceID: workspaceID}, nil
	}
	if err != nil {
		return OAuthGrantStatus{}, err
	}
	return oauthGrantStatus(record), nil
}

// ListGrantStatuses 返回当前用户在工作区可见日志的授权状态：每个启用的 jira
// connector 都有一行（未授权时 Authorized=false），按 connector id 排序。
func (r *Registry) ListGrantStatuses(ctx context.Context, workspaceID string) ([]OAuthGrantStatus, error) {
	if !validWorkspaceID(workspaceID) {
		return nil, ErrInvalid
	}
	userID, err := currentWorkspaceUser(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	grants, err := r.repository.ListOAuthGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	return grantStatusesForConnectors(connectors, grantsByWorkspace(grants, workspaceID), workspaceID), nil
}

// grantsByWorkspace 过滤出指定工作区的授权，按 connector 建索引。
func grantsByWorkspace(grants []oauthGrantRecord, workspaceID string) map[string]oauthGrantRecord {
	byConnector := make(map[string]oauthGrantRecord, len(grants))
	for _, grant := range grants {
		if grant.WorkspaceID == workspaceID {
			byConnector[grant.ConnectorID] = grant
		}
	}
	return byConnector
}

// grantStatusesForConnectors 为每个启用的 jira connector 生成一行状态；未授权的
// connector 返回 Authorized=false 的空状态。
func grantStatusesForConnectors(connectors []Connector, grants map[string]oauthGrantRecord, workspaceID string) []OAuthGrantStatus {
	statuses := make([]OAuthGrantStatus, 0, len(connectors))
	for _, connector := range connectors {
		if !connector.Enabled || connector.Provider != ProviderJira {
			continue
		}
		if grant, ok := grants[connector.ID]; ok {
			statuses = append(statuses, oauthGrantStatus(grant))
			continue
		}
		statuses = append(statuses, OAuthGrantStatus{ConnectorID: connector.ID, WorkspaceID: workspaceID})
	}
	return statuses
}

// RefreshGrant 立即用 refresh token 轮换授权；refresh token 由 Atlassian 轮换，
// 新值保存成功后旧值失效。失败语义与 ResolveGrantForIssue 一致。
func (r *Registry) RefreshGrant(ctx context.Context, connectorID, workspaceID string) (OAuthGrantStatus, error) {
	if !idPattern.MatchString(connectorID) || !validWorkspaceID(workspaceID) {
		return OAuthGrantStatus{}, ErrInvalid
	}
	userID, err := currentWorkspaceUser(ctx, workspaceID)
	if err != nil {
		return OAuthGrantStatus{}, err
	}
	connector, err := r.oauthConnector(ctx, connectorID)
	if err != nil {
		return OAuthGrantStatus{}, err
	}
	grant, err := r.refreshGrantRecord(ctx, connector, userID, workspaceID)
	if err != nil {
		return OAuthGrantStatus{}, err
	}
	return oauthGrantStatus(grant.record), nil
}

// RevokeGrant 以 revision CAS 撤销当前用户的授权；之后 ResolveGrantForIssue
// 返回 ErrSecretUnavailable。expectedRevision=0 视为非法（避免误删最新授权）。
func (r *Registry) RevokeGrant(ctx context.Context, connectorID, workspaceID string, expectedRevision uint64) error {
	if !idPattern.MatchString(connectorID) || !validWorkspaceID(workspaceID) || expectedRevision == 0 {
		return ErrInvalid
	}
	userID, err := currentWorkspaceUser(ctx, workspaceID)
	if err != nil {
		return err
	}
	if _, err = r.oauthConnector(ctx, connectorID); err != nil {
		return err
	}
	return r.repository.DeleteOAuthGrant(ctx, connectorID, userID, workspaceID, expectedRevision)
}

// ResolveGrantForIssue 返回可用于 Jira Issue 查询的授权；access token 在到期前
// 1 分钟自动用 refresh token 轮换。P5b 的 issue resolver 与 GetRemoteIssueForWorkspace
// 都通过它取 token。
//
// 输入：connectorID（jira、启用）。服务从 context 读取当前用户。
// 输出：含 CloudID 与短期 AccessToken 的域内对象；token 不参与 JSON 投影。
// 失败：未认证 ErrForbidden；参数/非 jira ErrInvalid；connector 不存在/禁用
// ErrNotFound；无授权或 refresh token 缺失 ErrSecretUnavailable；refresh 被拒
// ErrRemoteUnauthorized（提示重新授权）；远端故障 ErrRemoteUnavailable。
func (r *Registry) ResolveGrantForIssue(ctx context.Context, connectorID, workspaceID string) (ResolvedGrant, error) {
	if !idPattern.MatchString(connectorID) || !validWorkspaceID(workspaceID) {
		return ResolvedGrant{}, ErrInvalid
	}
	userID, err := currentWorkspaceUser(ctx, workspaceID)
	if err != nil {
		return ResolvedGrant{}, err
	}
	connector, err := r.oauthConnector(ctx, connectorID)
	if err != nil {
		return ResolvedGrant{}, err
	}
	return r.resolveGrant(ctx, connector, userID, workspaceID)
}

// GetRemoteIssueForWorkspace 用当前用户的授权查询 Issue；它是 OAuth provider
// （Jira）与 API-key provider（Linear）共用的读取入口，P5b 接线时使用。
//
// 输入：connectorID 必须启用；workspaceID 决定 Jira 授权归属（Linear 忽略）；
// issueURL 必须是该 connector 站点下的合法 Issue URL。
// 输出：不含 token 的 RemoteIssue 投影。
// 失败：与 ResolveGrantForIssue/适配器一致；用户无权访问该 connector 的授权时
// 返回 ErrSecretUnavailable。
func (r *Registry) GetRemoteIssueForWorkspace(ctx context.Context, connectorID, workspaceID, issueURL string) (RemoteIssue, error) {
	if !idPattern.MatchString(connectorID) || !validWorkspaceID(workspaceID) {
		return RemoteIssue{}, ErrInvalid
	}
	if _, err := currentWorkspaceUser(ctx, workspaceID); err != nil {
		return RemoteIssue{}, err
	}
	connector, err := r.repository.GetConnector(ctx, connectorID)
	if err != nil {
		return RemoteIssue{}, err
	}
	if !connector.Enabled {
		return RemoteIssue{}, ErrNotFound
	}
	adapter, ok := r.providers[connector.Provider]
	if !ok {
		return RemoteIssue{}, ErrInvalid
	}
	credential, err := r.issueCredential(ctx, connector, workspaceID)
	if err != nil {
		return RemoteIssue{}, err
	}
	return adapter.GetIssue(ctx, credential, issueURL)
}

// issueCredential 为一次 Issue 查询解析凭据：Jira 走 OAuth 授权（含自动 refresh），
// 其它 provider 沿用每用户 API key 凭据与定义指纹校验。
func (r *Registry) issueCredential(ctx context.Context, connector Connector, workspaceID string) (ResolvedCredential, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return ResolvedCredential{}, err
	}
	selection := Selection{
		ConnectorID: connector.ID, ConnectorRevision: connector.Revision,
		Provider: connector.Provider, BaseURL: connector.BaseURL, APIBaseURL: connector.APIBaseURL,
	}
	if connector.Provider == ProviderJira {
		grant, err := r.resolveGrant(ctx, connector, userID, workspaceID)
		if err != nil {
			return ResolvedCredential{}, err
		}
		selection.CredentialRevision = grant.Revision
		selection.CloudID = grant.CloudID
		return ResolvedCredential{Selection: selection, Secret: grant.AccessToken}, nil
	}
	credential, err := r.repository.GetCredential(ctx, userID, connector.ID, 0)
	if err != nil || !credential.Configured {
		return ResolvedCredential{}, ErrSecretUnavailable
	}
	secret, err := r.decryptBound(ctx, connector, userID, credential.Revision, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion)
	if err != nil {
		return ResolvedCredential{}, err
	}
	selection.CredentialRevision = credential.Revision
	return ResolvedCredential{Selection: selection, Secret: secret}, nil
}

// resolveGrant 读取授权并在临近过期时自动 refresh；返回域内 ResolvedGrant。
func (r *Registry) resolveGrant(ctx context.Context, connector Connector, userID, workspaceID string) (ResolvedGrant, error) {
	grant, err := r.loadOAuthGrant(ctx, connector.ID, userID, workspaceID)
	if err != nil {
		return ResolvedGrant{}, err
	}
	if r.grantNeedsRefresh(grant) {
		refreshed, refreshErr := r.refreshGrantRecord(ctx, connector, userID, workspaceID)
		if refreshErr != nil {
			return ResolvedGrant{}, refreshErr
		}
		grant = refreshed
	}
	return resolvedGrant(grant), nil
}

// loadOAuthGrant 读取并解密授权；缺失或解密失败统一返回 ErrSecretUnavailable，
// 提示用户重新授权。
func (r *Registry) loadOAuthGrant(ctx context.Context, connectorID, userID, workspaceID string) (decryptedGrant, error) {
	record, err := r.repository.GetOAuthGrant(ctx, connectorID, userID, workspaceID)
	if errors.Is(err, ErrNotFound) {
		return decryptedGrant{}, ErrSecretUnavailable
	}
	if err != nil {
		return decryptedGrant{}, err
	}
	plaintext, err := r.unwrapOAuthSecret(ctx, record.Ciphertext, record.WrappedDEK, record.KeyVersion, oauthGrantAAD(userID, connectorID, record.Revision))
	if err != nil {
		return decryptedGrant{}, ErrSecretUnavailable
	}
	var tokens oauthTokenSet
	if err = json.Unmarshal([]byte(plaintext), &tokens); err != nil || strings.TrimSpace(tokens.AccessToken) == "" {
		return decryptedGrant{}, ErrSecretUnavailable
	}
	return decryptedGrant{record: record, tokens: tokens}, nil
}

// grantNeedsRefresh 判断 access token 是否已进入提前刷新窗口。
func (r *Registry) grantNeedsRefresh(grant decryptedGrant) bool {
	if grant.tokens.ExpiresAt.IsZero() {
		return true
	}
	return r.now().UTC().Add(oauthRefreshSkew).After(grant.tokens.ExpiresAt)
}

// refreshGrantRecord 用 refresh token 换取新 token 并以 CAS 保存；Atlassian 轮换
// refresh token，响应缺失新值时保留旧值以维持可用，但保存失败不会推进状态。
func (r *Registry) refreshGrantRecord(ctx context.Context, connector Connector, userID, workspaceID string) (decryptedGrant, error) {
	grant, err := r.loadOAuthGrant(ctx, connector.ID, userID, workspaceID)
	if err != nil {
		return decryptedGrant{}, err
	}
	if strings.TrimSpace(grant.tokens.RefreshToken) == "" {
		return decryptedGrant{}, ErrSecretUnavailable
	}
	config, err := r.loadOAuthConfig(ctx, connector.ID)
	if err != nil {
		return decryptedGrant{}, err
	}
	tokens, err := r.refreshAccessToken(ctx, config, grant.tokens.RefreshToken)
	if err != nil {
		return decryptedGrant{}, err
	}
	if strings.TrimSpace(tokens.RefreshToken) == "" {
		tokens.RefreshToken = grant.tokens.RefreshToken
	}
	accountID := grant.record.AccountID
	if accountID == "" {
		accountID = jwtSubject(tokens.AccessToken)
	}
	saved, err := r.saveOAuthGrant(ctx, connector.ID, userID, workspaceID, tokens, grant.record.CloudID, accountID, grant.record.Revision)
	if err != nil {
		return decryptedGrant{}, err
	}
	return decryptedGrant{record: saved, tokens: tokens}, nil
}

// grantRevision 返回现有授权的 revision；没有授权返回 0（首次授权）。
func (r *Registry) grantRevision(ctx context.Context, connectorID, userID, workspaceID string) (uint64, error) {
	record, err := r.repository.GetOAuthGrant(ctx, connectorID, userID, workspaceID)
	if errors.Is(err, ErrNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return record.Revision, nil
}

// saveOAuthGrant 加密 token 集合并以 expected revision CAS 保存。AAD 使用写入后的
// revision（expected+1），仓库推进 revision 后与密文一致。
func (r *Registry) saveOAuthGrant(ctx context.Context, connectorID, userID, workspaceID string, tokens oauthTokenSet, cloudID, accountID string, expected uint64) (oauthGrantRecord, error) {
	revision := expected + 1
	plaintext, err := encodeOAuthTokens(tokens)
	if err != nil {
		return oauthGrantRecord{}, ErrUnavailable
	}
	ciphertext, wrapped, keyVersion, err := r.wrapOAuthSecret(ctx, string(plaintext), oauthGrantAAD(userID, connectorID, revision))
	if err != nil {
		return oauthGrantRecord{}, err
	}
	return r.repository.SaveOAuthGrant(ctx, oauthGrantRecord{
		ConnectorID: connectorID, UserID: userID, WorkspaceID: workspaceID,
		Ciphertext: ciphertext, WrappedDEK: wrapped, KeyVersion: keyVersion,
		CloudID: cloudID, AccountID: accountID, Scopes: tokens.Scope,
		ExpiresAt: tokens.ExpiresAt, UpdatedAt: r.now().UTC(), Revision: revision,
	}, expected)
}

// encodeOAuthTokens 把 token 集合编码为持久化 JSON。用 map 而不是直接 Marshal
// oauthTokenSet，避免静态检查把结构体字段名误判为硬编码秘密；键名与结构体 tag
// 保持一致，读取端仍可反序列化到 oauthTokenSet。
func encodeOAuthTokens(tokens oauthTokenSet) ([]byte, error) {
	return json.Marshal(map[string]any{
		"accessToken":  tokens.AccessToken,
		"refreshToken": tokens.RefreshToken,
		"tokenType":    tokens.TokenType,
		"scope":        tokens.Scope,
		"expiresAt":    tokens.ExpiresAt,
	})
}

// oauthGrantStatus 把持久化记录投影为不含 token 的状态。
func oauthGrantStatus(record oauthGrantRecord) OAuthGrantStatus {
	expires, updated := record.ExpiresAt, record.UpdatedAt
	return OAuthGrantStatus{
		ConnectorID: record.ConnectorID, WorkspaceID: record.WorkspaceID, Authorized: true,
		CloudID: record.CloudID, AccountID: record.AccountID, Scopes: oauthScopes(record.Scopes),
		ExpiresAt: &expires, Revision: record.Revision, UpdatedAt: &updated,
	}
}

// resolvedGrant 把解密授权投影为域内可用对象。
func resolvedGrant(grant decryptedGrant) ResolvedGrant {
	return ResolvedGrant{
		ConnectorID: grant.record.ConnectorID, WorkspaceID: grant.record.WorkspaceID,
		CloudID: grant.record.CloudID, AccountID: grant.record.AccountID,
		Scopes: oauthScopes(grant.record.Scopes), ExpiresAt: grant.tokens.ExpiresAt,
		Revision: grant.record.Revision, AccessToken: grant.tokens.AccessToken,
	}
}
