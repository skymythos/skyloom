package llmgateway

import (
	"context"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func (r *Registry) SetCurrent(ctx context.Context, request SetCredentialRequest) (CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !idPattern.MatchString(request.GatewayID) || strings.TrimSpace(request.APIKey) != request.APIKey || request.APIKey == "" || len(request.APIKey) > 16<<10 {
		return CredentialStatus{}, ErrInvalid
	}
	gateway, err := r.getGatewayKind(ctx, request.GatewayID, GatewayKindLLM)
	if err != nil {
		return CredentialStatus{}, err
	}
	return r.saveUserCredential(ctx, userID, gateway, request)
}

func (r *Registry) saveUserCredential(ctx context.Context, userID string, gateway Gateway, request SetCredentialRequest) (CredentialStatus, error) {
	revision := request.ExpectedRevision + 1
	aad := credentialAAD(userID, gateway.ID, revision)
	ciphertext, wrapped, err := r.encryptBoundGateway(ctx, gateway, request.APIKey, aad)
	if err != nil {
		return CredentialStatus{}, err
	}
	value, err := r.repository.SaveCredential(ctx, encryptedCredential{UserID: userID, GatewayID: gateway.ID, Ciphertext: ciphertext, WrappedDEK: wrapped, KeyVersion: r.keys.Version(), Configured: true, Revision: revision, UpdatedAt: r.now().UTC()}, request.ExpectedRevision)
	if err != nil {
		return CredentialStatus{}, err
	}
	return status(value), nil
}

func (r *Registry) workspaceFallbackCredentials(ctx context.Context, userID string) (map[string]encryptedWorkspaceCredential, error) {
	workspaceID := WorkspaceModelScopeFromContext(ctx)
	if workspaceID == "" {
		return nil, nil
	}
	if err := r.authorizeUserWorkspaceScope(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	credentials, err := r.repository.ListWorkspaceCredentials(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]encryptedWorkspaceCredential, len(credentials))
	for _, credential := range credentials {
		byID[credential.GatewayID] = credential
	}
	return byID, nil
}

func (r *Registry) authorizeUserWorkspaceScope(ctx context.Context, userID, workspaceID string) error {
	if !validWorkspaceID(workspaceID) {
		return ErrInvalid
	}
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID != userID || principal.IsService() || !principal.CanAccessWorkspace(workspaceID) {
		return ErrForbidden
	}
	if err := r.authorizePersonalCredentials(ctx, userID); err != nil {
		return err
	}
	return r.authorizeWorkspaceCredentials(ctx, workspaceID)
}

func currentGatewayCredentialStatus(g Gateway, c encryptedCredential, wc encryptedWorkspaceCredential) CredentialStatus {
	if c.Configured {
		value := status(c)
		value.NeedsReauthorization = !bindingMatches(g, c.Ciphertext)
		value.Configured = !value.NeedsReauthorization
		if value.Configured {
			value.Source = CredentialSourceUser
		}
		return value
	}
	if wc.Configured && bindingMatches(g, wc.Ciphertext) {
		updated := wc.UpdatedAt
		return CredentialStatus{GatewayID: g.ID, Source: CredentialSourceWorkspace, Configured: true, Revision: wc.Revision, UpdatedAt: &updated}
	}
	if c.GatewayID != "" || c.Revision > 0 {
		return status(c)
	}
	return CredentialStatus{GatewayID: g.ID}
}
func (r *Registry) DeleteCurrent(ctx context.Context, request DeleteCredentialRequest) (CredentialStatus, error) {
	userID, err := currentUser(ctx)
	if err != nil {
		return CredentialStatus{}, err
	}
	if !idPattern.MatchString(request.GatewayID) || request.ExpectedRevision == 0 {
		return CredentialStatus{}, ErrInvalid
	}
	if _, err = r.getGatewayKind(ctx, request.GatewayID, GatewayKindLLM); err != nil {
		return CredentialStatus{}, err
	}
	value, err := r.repository.DeleteCredential(ctx, userID, request.GatewayID, request.ExpectedRevision, r.now().UTC())
	if err != nil {
		return CredentialStatus{}, err
	}
	return status(value), nil
}

func (r *Registry) SetPlatform(ctx context.Context, request SetPlatformCredentialRequest) (PlatformCredentialStatus, error) {
	return r.setPlatformKind(ctx, request, GatewayKindLLM)
}

func (r *Registry) SetEmbeddingPlatform(ctx context.Context, request SetPlatformCredentialRequest) (PlatformCredentialStatus, error) {
	return r.setPlatformKind(ctx, request, GatewayKindEmbedding)
}

func (r *Registry) setPlatformKind(ctx context.Context, request SetPlatformCredentialRequest, kind GatewayKind) (PlatformCredentialStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return PlatformCredentialStatus{}, err
	}
	if !idPattern.MatchString(request.GatewayID) {
		return PlatformCredentialStatus{}, ErrInvalid
	}
	gateway, err := r.getAdminKind(ctx, request.GatewayID, kind)
	if err != nil {
		return PlatformCredentialStatus{}, err
	}
	if gateway.Source == GatewaySourceBuiltin {
		return PlatformCredentialStatus{}, ErrInvalid
	}
	input := EmbeddingCredentialInput{APIKey: request.APIKey, HeaderKey: request.HeaderKey, HeaderValue: request.HeaderValue, ExpectedRevision: request.ExpectedRevision}
	if kind == GatewayKindLLM && (input.HeaderKey != "" || input.HeaderValue != "") {
		return PlatformCredentialStatus{}, ErrInvalid
	}
	encrypted, err := r.encryptEmbeddingCredential(ctx, gateway, input)
	if err != nil {
		return PlatformCredentialStatus{}, err
	}
	value, err := r.repository.SavePlatformCredential(ctx, encrypted, request.ExpectedRevision)
	if err != nil {
		return PlatformCredentialStatus{}, err
	}
	return platformStatus(value), nil
}

func (r *Registry) StatusPlatform(ctx context.Context, gatewayID string) ([]PlatformCredentialStatus, error) {
	return r.statusPlatformKind(ctx, gatewayID, GatewayKindLLM)
}

func (r *Registry) StatusEmbeddingPlatform(ctx context.Context, gatewayID string) ([]PlatformCredentialStatus, error) {
	return r.statusPlatformKind(ctx, gatewayID, GatewayKindEmbedding)
}

func (r *Registry) DeletePlatform(ctx context.Context, request DeletePlatformCredentialRequest) (PlatformCredentialStatus, error) {
	return r.deletePlatformKind(ctx, request, GatewayKindLLM)
}

func (r *Registry) DeleteEmbeddingPlatform(ctx context.Context, request DeletePlatformCredentialRequest) (PlatformCredentialStatus, error) {
	return r.deletePlatformKind(ctx, request, GatewayKindEmbedding)
}

func (r *Registry) deletePlatformKind(ctx context.Context, request DeletePlatformCredentialRequest, kind GatewayKind) (PlatformCredentialStatus, error) {
	if err := requireAdmin(ctx); err != nil {
		return PlatformCredentialStatus{}, err
	}
	if !idPattern.MatchString(request.GatewayID) || request.ExpectedRevision == 0 {
		return PlatformCredentialStatus{}, ErrInvalid
	}
	if _, err := r.getAdminKind(ctx, request.GatewayID, kind); err != nil {
		return PlatformCredentialStatus{}, err
	}
	if err := r.requireMutableGateway(ctx, request.GatewayID); err != nil {
		return PlatformCredentialStatus{}, err
	}
	value, err := r.repository.DeletePlatformCredential(ctx, request.GatewayID, request.ExpectedRevision, r.now().UTC())
	if err != nil {
		return PlatformCredentialStatus{}, err
	}
	return platformStatus(value), nil
}

func (r *Registry) SetWorkspace(ctx context.Context, request SetWorkspaceCredentialRequest) (WorkspaceCredentialStatus, error) {
	return r.setWorkspaceKind(ctx, request, GatewayKindLLM)
}

func (r *Registry) StatusWorkspace(ctx context.Context, workspaceID, gatewayID string) ([]WorkspaceCredentialStatus, error) {
	return r.statusWorkspaceKind(ctx, workspaceID, gatewayID, GatewayKindLLM)
}

func (r *Registry) DeleteWorkspace(ctx context.Context, request DeleteWorkspaceCredentialRequest) (WorkspaceCredentialStatus, error) {
	return r.deleteWorkspaceKind(ctx, request, GatewayKindLLM)
}

func (r *Registry) deleteWorkspaceKind(ctx context.Context, request DeleteWorkspaceCredentialRequest, kind GatewayKind) (WorkspaceCredentialStatus, error) {
	if err := requireWorkspaceAdmin(ctx, request.WorkspaceID); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	if err := r.authorizeWorkspaceCredentials(ctx, request.WorkspaceID); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	request.WorkspaceID, request.GatewayID = strings.TrimSpace(request.WorkspaceID), strings.TrimSpace(request.GatewayID)
	if !validWorkspaceID(request.WorkspaceID) || !idPattern.MatchString(request.GatewayID) || request.ExpectedRevision == 0 {
		return WorkspaceCredentialStatus{}, ErrInvalid
	}
	if _, err := r.getGatewayKind(ctx, request.GatewayID, kind); err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	value, err := r.repository.DeleteWorkspaceCredential(ctx, request.WorkspaceID, request.GatewayID, request.ExpectedRevision, r.now().UTC())
	if err != nil {
		return WorkspaceCredentialStatus{}, err
	}
	return workspaceStatus(value), nil
}

// ResolveWorkspaceModel 检查工作区模型授权，并复用平台 Key 解析 Fusion Agents 模型。
// 平台凭据缺失、删除或解密失败均拒绝执行，不读取个人或工作区 Key。
func (r *Registry) ResolveWorkspaceModel(ctx context.Context, workspaceID string, reference ModelRef) (ResolvedModel, error) {
	if err := r.authorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
		return ResolvedModel{}, err
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if !validWorkspaceID(workspaceID) {
		return ResolvedModel{}, ErrInvalid
	}
	if err := r.authorizeNewWorkspaceModel(ctx, workspaceID, reference); err != nil {
		return ResolvedModel{}, err
	}
	return r.ResolvePlatformModel(ctx, reference, 0)
}

func (r *Registry) getGatewayKind(ctx context.Context, id string, kind GatewayKind) (Gateway, error) {
	gateway, err := r.repository.GetGateway(ctx, id)
	if err != nil {
		return Gateway{}, err
	}
	if gateway.Kind != kind {
		return Gateway{}, ErrNotFound
	}
	return gateway, nil
}

func (r *Registry) decryptWorkspaceCredential(ctx context.Context, credential encryptedWorkspaceCredential) (string, error) {
	return r.decryptBound(ctx, credential.GatewayID, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, workspaceCredentialAAD(credential.WorkspaceID, credential.GatewayID, credential.Revision))
}

func (r *Registry) decryptPlatformCredential(ctx context.Context, credential encryptedPlatformCredential) (string, error) {
	return r.decryptBound(ctx, credential.GatewayID, credential.Ciphertext, credential.WrappedDEK, credential.KeyVersion, platformAuthAAD(credential))
}
