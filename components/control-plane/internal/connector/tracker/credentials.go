package trackerconnector

import "context"

// SetCurrent 写入或轮换当前用户在指定 connector 上的 tracker token。
//
// 输入：request.ConnectorID 必须是已启用（enabled）的部署级 connector；
// request.Token 非空、无控制字符、≤16KiB 且首尾无空白；ExpectedRevision
// 必须等于当前凭据 revision（0 表示首次配置）。
// 输出：只含 configured/revision/updatedAt 的状态投影，明文不会回传。
// 失败：token/ID 非法返回 ErrInvalid；connector 不存在或禁用返回 ErrNotFound；
// revision 过期返回 ErrRevisionConflict；加密或持久化失败不改变既有凭据。
func (r *Registry) SetCurrent(ctx context.Context, request SetCredentialRequest) (CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !idPattern.MatchString(request.ConnectorID) || !validToken(request.Token) {
		return CredentialStatus{}, ErrInvalid
	}
	connector, err := r.repository.GetConnector(ctx, request.ConnectorID)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !connector.Enabled {
		return CredentialStatus{}, ErrNotFound
	}
	revision := request.ExpectedRevision + 1
	ciphertext, wrapped, err := r.encryptBound(ctx, connector, userID, request.Token, revision)
	if err != nil {
		return CredentialStatus{}, err
	}
	saved, err := r.repository.SaveCredential(ctx, encryptedCredential{
		UserID:      userID,
		ConnectorID: request.ConnectorID,
		Ciphertext:  ciphertext,
		WrappedDEK:  wrapped,
		KeyVersion:  r.keys.Version(),
		Configured:  true,
		Revision:    revision,
		UpdatedAt:   r.now().UTC(),
	}, request.ExpectedRevision)
	if err != nil {
		return CredentialStatus{}, err
	}
	return credentialStatus(saved), nil
}

// StatusCurrent 返回当前用户可见 connector 的凭据状态（可用 connectorID 过滤）。
// 对每个 enabled connector：无凭据时返回 Configured=false；有凭据时比较密文
// 前缀中的定义指纹与当前定义，不一致则 NeedsReauthorization=true 且
// Configured=false（provider/地址变化后旧密文不能再用）。
//
// 失败：未认证返回 ErrForbidden；指定了非法/不存在或 disabled 的 connectorID
// 返回 ErrInvalid/ErrNotFound。
func (r *Registry) StatusCurrent(ctx context.Context, connectorID string) ([]CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return nil, err
	}
	if connectorID != "" && !idPattern.MatchString(connectorID) {
		return nil, ErrInvalid
	}
	connectors, err := r.repository.ListConnectors(ctx)
	if err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListCredentials(ctx, userID)
	if err != nil {
		return nil, err
	}
	values := credentialStatuses(connectors, credentials, userID, connectorID)
	if connectorID != "" && len(values) == 0 {
		return nil, ErrNotFound
	}
	return values, nil
}

// credentialStatuses 把定义列表与最新凭据投影成状态列表，按 enabled 与可选
// connectorID 过滤；无凭据的 enabled connector 返回 Configured=false。
func credentialStatuses(connectors []Connector, credentials []encryptedCredential, userID, connectorID string) []CredentialStatus {
	byID := make(map[string]encryptedCredential, len(credentials))
	for _, credential := range credentials {
		byID[credential.ConnectorID] = credential
	}
	values := make([]CredentialStatus, 0, len(connectors))
	for _, connector := range connectors {
		if !connector.Enabled || connectorID != "" && connector.ID != connectorID {
			continue
		}
		values = append(values, credentialStatusFor(connector, byID[connector.ID], userID))
	}
	return values
}

// credentialStatusFor 计算单个 connector 的凭据状态；密文前缀与当前定义
// 指纹不一致时标记 needsReauthorization 并清空 configured。
func credentialStatusFor(connector Connector, credential encryptedCredential, userID string) CredentialStatus {
	if credential.ConnectorID == "" {
		return CredentialStatus{ConnectorID: connector.ID}
	}
	value := credentialStatus(credential)
	value.NeedsReauthorization = credential.Configured && !bindingMatches(userID, connector, credential.Ciphertext)
	value.Configured = value.Configured && !value.NeedsReauthorization
	return value
}

// DeleteCurrent 删除当前用户在指定 connector 上的 token（CAS）；删除后保留
// Configured=false 的墓碑 revision，旧密文不能再用于 Issue 查询。
func (r *Registry) DeleteCurrent(ctx context.Context, request DeleteCredentialRequest) (CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !idPattern.MatchString(request.ConnectorID) || request.ExpectedRevision == 0 {
		return CredentialStatus{}, ErrInvalid
	}
	saved, err := r.repository.DeleteCredential(ctx, userID, request.ConnectorID, request.ExpectedRevision, r.now().UTC())
	if err != nil {
		return CredentialStatus{}, err
	}
	return credentialStatus(saved), nil
}

// credentialStatus 把持久化形态投影为 API 可返回的状态；UpdatedAt 保留
// 原始 UTC 时间，不包含任何密文信息。
func credentialStatus(value encryptedCredential) CredentialStatus {
	updated := value.UpdatedAt
	return CredentialStatus{ConnectorID: value.ConnectorID, Configured: value.Configured, Revision: value.Revision, UpdatedAt: &updated}
}
