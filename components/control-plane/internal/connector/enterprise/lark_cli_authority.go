package enterpriseconnector

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// LarkCLIConnection 是当前用户的 CLI 授权摘要；不含供应商或平台凭据。
type LarkCLIConnection struct {
	ID, Provider, AppID, ExternalSubject, ExternalTenantID string
	GrantedScopes                                          []string
	Ready                                                  bool
	// Active 表示连接与应用身份仍有效；恢复提示不要求令牌可用。
	Active bool
}

type LarkCLIRequest struct{ WorkspaceID, ConnectionID string }

// LarkCLIAccess 只在受信代理的短回调中使用；不返回给 Runner，也不持久化。
type LarkCLIAccess struct {
	Provider, AppID, ExternalSubject, ExternalTenantID, UserAccessToken string
	GrantedScopes                                                       []string
}

// ListLarkCLIConnections 仅发现本人当前 Workspace 的连接，不刷新 Token。
// 撤权、应用变更、缺少真实外部身份的历史授权均不会成为可执行连接。
func (s *service) ListLarkCLIConnections(ctx context.Context, principal Principal, workspaceID string) ([]LarkCLIConnection, error) {
	org, err := s.larkContentOrganization(ctx, principal, workspaceID)
	if err != nil {
		return nil, err
	}
	connections, err := s.repository.ListConnections(ctx, workspaceID, principal.SubjectID)
	if err != nil {
		return nil, err
	}
	result := []LarkCLIConnection{}
	for _, provider := range []string{"lark", "feishu"} {
		record, err := s.repository.GetProviderConfig(ctx, org, provider)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		config := record.Config
		if !config.ContentEnabled || !config.LarkCLIEnabled {
			continue
		}
		rows, err := s.larkCLIRows(ctx, config, connections)
		if err != nil {
			return nil, err
		}
		result = append(result, rows...)

	}
	return result, nil
}

// WithLarkCLICredential 每次 HTTP 请求复验连接并沿既有状态机续期。
// 例如 u1/w1/conn-u1 → 本人 UAT 回调；u2/conn-u1 → ErrForbidden，回调不执行。
// OAuth scopes 的上限由供应商执行；这里不维护另一份 CLI 命令/API 白名单。
func (s *service) WithLarkCLICredential(ctx context.Context, principal Principal, request LarkCLIRequest, use func(LarkCLIAccess) error) error {
	if use == nil || strings.TrimSpace(request.ConnectionID) == "" {
		return ErrInvalid
	}
	connection, credential, config, err := s.authorizeLarkCLI(ctx, principal, request)
	if err != nil {
		return err
	}
	grant, err := s.unwrapGrantedCredential(ctx, connection, credential, nil)
	if err != nil {
		return err
	}
	if err := s.recheckLarkCLI(ctx, connection, config, grant); err != nil {
		return err
	}
	access := LarkCLIAccess{Provider: connection.Provider, AppID: config.AppID, ExternalSubject: connection.ExternalSubject, ExternalTenantID: connection.ExternalTenantID, UserAccessToken: grant.AccessToken, GrantedScopes: cloneStrings(grant.Scopes)}
	if err := use(access); err != nil {
		return err
	}
	return s.recheckLarkCLI(ctx, connection, config, grant)
}

func (s *service) authorizeLarkCLI(ctx context.Context, p Principal, request LarkCLIRequest) (ContentConnection, connectionCredential, ProviderConfig, error) {
	org, err := s.larkContentOrganization(ctx, p, request.WorkspaceID)
	if err != nil {
		return ContentConnection{}, connectionCredential{}, ProviderConfig{}, err
	}
	connection, credential, err := s.repository.GetConnection(ctx, request.ConnectionID)
	if err != nil {
		return ContentConnection{}, connectionCredential{}, ProviderConfig{}, err
	}
	if connection.OwnerUserID != p.SubjectID || connection.WorkspaceID != request.WorkspaceID || connection.OrganizationID != org {
		return ContentConnection{}, connectionCredential{}, ProviderConfig{}, ErrForbidden
	}
	record, err := s.repository.GetProviderConfig(ctx, org, connection.Provider)
	if err != nil {
		return ContentConnection{}, connectionCredential{}, ProviderConfig{}, err
	}
	config := record.Config
	if !readyCLIConfig(config, connection) {
		return ContentConnection{}, connectionCredential{}, ProviderConfig{}, ErrProviderUnavailable
	}
	return connection, credential, config, nil
}

func (s *service) recheckLarkCLI(ctx context.Context, connection ContentConnection, config ProviderConfig, grant grantedCredential) error {
	if err := s.recheckLarkContentUse(ctx, connection, config, grant); err != nil {
		return err
	}
	current, err := s.repository.GetProviderConfig(ctx, config.OrganizationID, config.ID)
	if err != nil || !current.Config.LarkCLIEnabled {
		return ErrProviderUnavailable
	}
	return nil
}

func (s *service) larkCLIRows(ctx context.Context, config ProviderConfig, connections []ContentConnection) ([]LarkCLIConnection, error) {
	result := []LarkCLIConnection{}
	for _, connection := range connections {
		if connection.Provider != config.ID || connection.OrganizationID != config.OrganizationID {
			continue
		}
		current, credential, err := s.repository.GetConnection(ctx, connection.ID)
		if err != nil {
			return nil, err
		}
		active := current.Revision == connection.Revision && validLarkContentConnection(current, config)
		ready := active && s.readyLarkCredential(ctx, connection, credential)
		result = append(result, LarkCLIConnection{ID: connection.ID, Provider: config.ID, AppID: connection.AppID, ExternalSubject: connection.ExternalSubject, ExternalTenantID: connection.ExternalTenantID, GrantedScopes: cloneStrings(connection.GrantedScopes), Ready: ready, Active: active})
	}
	return result, nil
}

func readyCLIConfig(config ProviderConfig, c ContentConnection) bool {
	return (config.ID == "lark" || config.ID == "feishu") && config.ContentEnabled && config.LarkCLIEnabled && validLarkContentConnection(c, config)
}

func (s *service) LarkMCPEnabled(ctx context.Context) (bool, error) {
	for _, provider := range []string{"lark", "feishu"} {
		record, err := s.repository.GetProviderConfig(ctx, defaultOrganizationID, provider)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		if record.Config.ContentEnabled && record.Config.LarkCLIEnabled {
			return true, nil
		}
	}
	return false, nil
}

func (s *service) ResolveLarkMCPApplicationScopes(ctx context.Context, principal Principal, workspaceID string) (bool, []string, error) {
	org, err := s.larkContentOrganization(ctx, principal, workspaceID)
	if err != nil {
		return false, nil, err
	}
	connections, err := s.repository.ListConnections(ctx, workspaceID, principal.SubjectID)
	if err != nil {
		return false, nil, err
	}
	enabled := false
	var collected []string
	for _, provider := range []string{"lark", "feishu"} {
		record, err := s.repository.GetProviderConfig(ctx, org, provider)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return false, nil, err
		}
		cfg := record.Config
		if !cfg.ContentEnabled || !cfg.LarkCLIEnabled {
			continue
		}
		enabled = true
		if scopes := s.cachedOrFetchLarkScopes(ctx, org, provider, cfg); len(scopes) > 0 {
			collected = append(collected, scopes...)
			continue
		}
		collected = append(collected, grantedScopesForConfig(connections, cfg)...)
	}
	return enabled, uniqueStrings(collected), nil
}

func (s *service) cachedOrFetchLarkScopes(ctx context.Context, org, provider string, cfg ProviderConfig) []string {
	key := fmt.Sprintf("%s|%s|%s|%d", org, provider, cfg.AppID, cfg.Revision)
	now := s.now().UTC()
	s.larkScopeMu.Lock()
	if s.larkScopes != nil {
		if entry, ok := s.larkScopes[key]; ok && entry.expiresAt.After(now) {
			s.larkScopeMu.Unlock()
			return cloneStrings(entry.scopes)
		}
	}
	s.larkScopeMu.Unlock()

	s.providerMu.RLock()
	rt := s.providers[providerConfigKey(org, provider)]
	s.providerMu.RUnlock()
	adapter, ok := rt.provider.(*LarkAdapter)
	if !ok || adapter == nil {
		return nil
	}
	scopes, err := adapter.mcpAppUserScopes(ctx)
	if err != nil || len(scopes) == 0 {
		return nil
	}
	s.larkScopeMu.Lock()
	if s.larkScopes == nil {
		s.larkScopes = make(map[string]cachedLarkScopes)
	}
	s.larkScopes[key] = cachedLarkScopes{scopes: cloneStrings(scopes), expiresAt: now.Add(5 * time.Minute)}
	s.larkScopeMu.Unlock()
	return scopes
}

func grantedScopesForConfig(connections []ContentConnection, cfg ProviderConfig) []string {
	var out []string
	for _, c := range connections {
		if validLarkContentConnection(c, cfg) {
			out = append(out, c.GrantedScopes...)
		}
	}
	return out
}
