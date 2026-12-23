package llmgateway

import (
	"context"
	"strings"
)

type ResolvedEmbedding struct {
	ResolvedModel
	AuthHeaderKey   string `json:"-"`
	AuthHeaderValue string `json:"-"`
	Dimension       int
}

// ResolveWorkspaceEmbeddingAt 固定工作区授权版本，只用于工作区知识索引服务。
func (r *Registry) ResolveWorkspaceEmbeddingAt(ctx context.Context, workspaceID string, reference ModelRef, revision uint64) (ResolvedEmbedding, error) {
	if !validWorkspaceID(workspaceID) || !idPattern.MatchString(reference.GatewayID) || !modelIDPattern.MatchString(reference.Model) {
		return ResolvedEmbedding{}, ErrInvalid
	}
	if err := r.authorizeWorkspaceCredentials(ctx, workspaceID); err != nil {
		return ResolvedEmbedding{}, err
	}
	gateway, err := r.getGatewayKind(ctx, reference.GatewayID, GatewayKindEmbedding)
	if err != nil {
		return ResolvedEmbedding{}, err
	}
	model, ok := gateway.Models[reference.Model]
	if !ok || model.EmbeddingDimension <= 0 {
		return ResolvedEmbedding{}, ErrNotFound
	}
	revision, err = r.workspaceEmbeddingRevision(ctx, workspaceID, gateway.ID, revision)
	if err != nil {
		return ResolvedEmbedding{}, err
	}
	secret, err := r.workspaceSecretAt(ctx, workspaceID, gateway.ID, revision)
	if err != nil {
		return ResolvedEmbedding{}, err
	}
	return ResolvedEmbedding{ResolvedModel: resolvedModel(gateway, model, reference.Model, revision, CredentialSourceWorkspace, secret), Dimension: model.EmbeddingDimension, AuthHeaderKey: "Authorization", AuthHeaderValue: "Bearer " + secret}, nil
}

func (r *Registry) workspaceEmbeddingRevision(ctx context.Context, workspaceID, gatewayID string, revision uint64) (uint64, error) {
	if revision != 0 {
		return revision, nil
	}
	credential, err := r.repository.GetWorkspaceCredential(ctx, workspaceID, gatewayID, 0)
	if err = unavailableUnlessConfigured(err, credential.Configured); err != nil {
		return 0, err
	}
	return credential.Revision, nil
}

// ResolvePlatformEmbeddingAt 解析平台来源的确切凭据版本，同时返回内部鉴权 Header。
func (r *Registry) ResolvePlatformEmbeddingAt(ctx context.Context, reference ModelRef, revision uint64) (ResolvedEmbedding, error) {
	if !idPattern.MatchString(reference.GatewayID) || !modelIDPattern.MatchString(reference.Model) {
		return ResolvedEmbedding{}, ErrInvalid
	}
	gateway, err := r.getGatewayKind(ctx, reference.GatewayID, GatewayKindEmbedding)
	if err != nil {
		return ResolvedEmbedding{}, err
	}
	if err = r.requireBuiltinEmbeddingConfigured(gateway); err != nil {
		return ResolvedEmbedding{}, err
	}
	model, ok := gateway.Models[reference.Model]
	if !ok || model.EmbeddingDimension <= 0 {
		return ResolvedEmbedding{}, ErrNotFound
	}
	return r.resolvePlatformEmbeddingSnapshot(ctx, gateway, reference.Model, model, revision)
}

func (r *Registry) resolvePlatformEmbeddingSnapshot(ctx context.Context, gateway Gateway, modelName string, model Model, revision uint64) (ResolvedEmbedding, error) {
	credential, key, value, err := r.platformEmbeddingAuth(ctx, gateway, revision)
	if err != nil {
		return ResolvedEmbedding{}, err
	}
	secret := value
	if credentialAuthMode(credential) == "bearer" {
		secret = strings.TrimPrefix(value, "Bearer ")
	}
	return ResolvedEmbedding{ResolvedModel: resolvedModel(gateway, model, modelName, credential.Revision, CredentialSourcePlatform, secret), Dimension: model.EmbeddingDimension, AuthHeaderKey: key, AuthHeaderValue: value}, nil
}
