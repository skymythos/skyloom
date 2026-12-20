package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type WorkspaceEmbeddingBinding struct {
	CredentialSource   llmgateway.CredentialSource `json:"credentialSource,omitempty"`
	BaseURL            string                      `json:"baseUrl,omitempty"`
	WorkspaceID        string                      `json:"workspaceId"`
	GatewayID          string                      `json:"gatewayId"`
	Model              string                      `json:"model"`
	ModelID            string                      `json:"modelId"`
	Dimension          int                         `json:"dimension"`
	CredentialRevision uint64                      `json:"credentialRevision"`
}

type NamespaceEmbedding struct {
	Model     string `json:"model"`
	Dimension int    `json:"dimension"`
	BindingID string `json:"binding_id"`
}

// workspaceEmbeddingModels 仅用于读取历史索引，新的索引绑定统一来自平台配置。
type workspaceEmbeddingModels interface {
	ResolveWorkspaceEmbeddingAt(context.Context, string, llmgateway.ModelRef, uint64) (llmgateway.ResolvedEmbedding, error)
}

type platformEmbeddingModels interface {
	ResolvePlatformEmbeddingAt(context.Context, llmgateway.ModelRef, uint64) (llmgateway.ResolvedEmbedding, error)
	ResolveFrozenPlatformEmbeddingAt(context.Context, llmgateway.ModelRef, llmgateway.Model, uint64) (llmgateway.ResolvedEmbedding, error)
}

func namespaceEmbedding(namespace string, binding *WorkspaceEmbeddingBinding) *NamespaceEmbedding {
	if binding == nil {
		return nil
	}
	encoded, _ := json.Marshal(binding)
	digest := sha256.Sum256(encoded)
	return &NamespaceEmbedding{Model: "fusion-kb:" + namespace, Dimension: binding.Dimension, BindingID: hex.EncodeToString(digest[:])}
}

// freezePlatformEmbedding 仅在没有默认模型时沿用 LightRAG 环境配置，配置失效必须阻止建库。
func (s *Service) freezePlatformEmbedding(ctx context.Context, workspaceID string) (*WorkspaceEmbeddingBinding, error) {
	values, err := s.repository.ListPlatformModels(ctx)
	if err != nil {
		return nil, err
	}
	selected, err := defaultEmbeddingModel(values)
	if err != nil {
		return nil, err
	}
	if selected == nil {
		return nil, nil
	}
	models, ok := s.gatewayModels.(platformEmbeddingModels)
	if !ok {
		return nil, ErrBackendUnavailable
	}
	resolved, err := models.ResolvePlatformEmbeddingAt(ctx, llmgateway.ModelRef{GatewayID: selected.GatewayID, Model: selected.GatewayModel}, 0)
	if err != nil {
		return nil, err
	}
	if resolved.CredentialSource != llmgateway.CredentialSourcePlatform || resolved.CredentialRevision == 0 || resolved.Dimension <= 0 || resolved.Dimension != selected.Parameters.EmbeddingDimension {
		return nil, ErrBackendUnavailable
	}
	return &WorkspaceEmbeddingBinding{CredentialSource: llmgateway.CredentialSourcePlatform, BaseURL: resolved.RawBaseURL, WorkspaceID: workspaceID, GatewayID: resolved.GatewayID, Model: resolved.Model, ModelID: resolved.ModelID, Dimension: resolved.Dimension, CredentialRevision: resolved.CredentialRevision}, nil
}

func defaultEmbeddingModel(values []PlatformModel) (*PlatformModel, error) {
	var selected *PlatformModel
	for _, value := range values {
		if value.Type != DataPlaneModelEmbedding || !value.Default {
			continue
		}
		if selected != nil {
			return nil, ErrConflict
		}
		selected = &value
	}
	return selected, nil
}

// ResolveKnowledgeEmbedding 供可信 LightRAG 服务取用，任何当前撤销或归档都拒绝后续请求。
func (s *Service) ResolveKnowledgeEmbedding(ctx context.Context, knowledgeBaseID string) (llmgateway.ResolvedEmbedding, error) {
	base, err := s.repository.GetKnowledgeBase(ctx, knowledgeBaseID)
	if err != nil || !base.hasFrozenEmbedding() {
		return llmgateway.ResolvedEmbedding{}, ErrForbidden
	}
	if err := s.requireWorkspace(ctx, base.OwnerWorkspaceID); err != nil {
		return llmgateway.ResolvedEmbedding{}, ErrForbidden
	}
	binding := base.Embedding
	resolved, err := s.resolveEmbeddingBinding(ctx, binding)
	if err != nil {
		return llmgateway.ResolvedEmbedding{}, err
	}
	if resolved.CredentialSource != binding.credentialSource() || resolved.CredentialRevision != binding.CredentialRevision || resolved.ModelID != binding.ModelID || resolved.Dimension != binding.Dimension {
		return llmgateway.ResolvedEmbedding{}, ErrConflict
	}
	return resolved, nil
}

func (s *Service) resolveEmbeddingBinding(ctx context.Context, binding *WorkspaceEmbeddingBinding) (llmgateway.ResolvedEmbedding, error) {
	reference := llmgateway.ModelRef{GatewayID: binding.GatewayID, Model: binding.Model}
	if binding.credentialSource() == llmgateway.CredentialSourcePlatform {
		models, ok := s.gatewayModels.(platformEmbeddingModels)
		if !ok {
			return llmgateway.ResolvedEmbedding{}, ErrBackendUnavailable
		}
		return models.ResolveFrozenPlatformEmbeddingAt(ctx, reference, llmgateway.Model{ModelID: binding.ModelID, EmbeddingDimension: binding.Dimension, BaseURL: binding.BaseURL}, binding.CredentialRevision)
	}
	models, ok := s.gatewayModels.(workspaceEmbeddingModels)
	if !ok {
		return llmgateway.ResolvedEmbedding{}, ErrBackendUnavailable
	}
	return models.ResolveWorkspaceEmbeddingAt(ctx, binding.WorkspaceID, reference, binding.CredentialRevision)
}

func (binding WorkspaceEmbeddingBinding) credentialSource() llmgateway.CredentialSource {
	if binding.CredentialSource == "" {
		return llmgateway.CredentialSourceWorkspace
	}
	return binding.CredentialSource
}

func (base KnowledgeBase) hasFrozenEmbedding() bool {
	if base.Status != KnowledgeBaseActive || base.Embedding == nil || base.Embedding.WorkspaceID == "" || base.Embedding.WorkspaceID != base.OwnerWorkspaceID || base.Embedding.CredentialRevision == 0 {
		return false
	}
	switch base.Embedding.credentialSource() {
	case llmgateway.CredentialSourceWorkspace:
		return base.Scope == KnowledgeScopeWorkspace
	case llmgateway.CredentialSourcePlatform:
		return base.Scope == KnowledgeScopeSelf || base.Scope == KnowledgeScopeWorkspace || base.Scope == KnowledgeScopePublic
	default:
		return false
	}
}

// cloneKnowledgeBase 防止内存仓库的调用方改写已冻结的模型绑定。
func cloneKnowledgeBase(value KnowledgeBase) KnowledgeBase {
	if value.Embedding != nil {
		binding := *value.Embedding
		value.Embedding = &binding
	}
	return value
}
