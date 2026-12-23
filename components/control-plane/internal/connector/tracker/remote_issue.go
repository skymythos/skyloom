package trackerconnector

import "context"

// GetRemoteIssue 用当前用户凭据查询 tracker Issue；这是 P4 只读能力对上层
// 的唯一入口，HTTP handler 与后续需求来源 resolver 都通过它取元数据。
//
// 输入：connectorID 必须是已启用的部署级 connector；issueURL 必须是该
// connector BaseURL 下的合法 Issue URL（由 provider 适配器校验）。
// 输出：不含 token 的 RemoteIssue 投影。
// 失败：未认证 ErrForbidden；connector 不存在/禁用 ErrNotFound；用户无凭据
//
//	或密文与当前定义不匹配 ErrSecretUnavailable；URL 不属于站点 ErrInvalid；
//	远端拒绝凭据 ErrRemoteUnauthorized；远端故障 ErrRemoteUnavailable；
//	Issue 不存在 ErrRemoteIssueNotFound。
func (r *Registry) GetRemoteIssue(ctx context.Context, connectorID, issueURL string) (RemoteIssue, error) {
	connector, secret, err := r.resolveCurrentCredential(ctx, connectorID)
	if err != nil {
		return RemoteIssue{}, err
	}
	adapter, ok := r.providers[connector.Provider]
	if !ok {
		return RemoteIssue{}, ErrInvalid
	}
	credential := ResolvedCredential{
		Selection: Selection{
			ConnectorID:       connector.ID,
			ConnectorRevision: connector.Revision,
			Provider:          connector.Provider,
			BaseURL:           connector.BaseURL,
			APIBaseURL:        connector.APIBaseURL,
		},
		Secret: secret,
	}
	return adapter.GetIssue(ctx, credential, issueURL)
}

// resolveCurrentCredential 读取当前用户在该 connector 上的最新凭据并解密。
// 解密前由 decryptBound 校验 AAD 与定义指纹；定义变化后这里直接返回
// ErrSecretUnavailable，调用方应先通过 StatusCurrent 展示重新授权状态。
func (r *Registry) resolveCurrentCredential(ctx context.Context, connectorID string) (Connector, string, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return Connector{}, "", err
	}
	if !idPattern.MatchString(connectorID) {
		return Connector{}, "", ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, connectorID)
	if err != nil {
		return Connector{}, "", err
	}
	if !connector.Enabled {
		return Connector{}, "", ErrNotFound
	}
	credential, err := r.repository.GetCredential(ctx, userID, connectorID, 0)
	if err != nil || !credential.Configured {
		return Connector{}, "", ErrSecretUnavailable
	}
	secret, err := r.decryptBound(ctx, connector, userID, credential.Revision, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion)
	if err != nil {
		return Connector{}, "", err
	}
	return connector, secret, nil
}
