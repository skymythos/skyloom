package llmgateway

import (
	"context"
	"errors"
	"maps"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ErrEmbeddingModelAmbiguous 表示新服务目录没有唯一模型，不能替用户猜测索引模型身份。
var ErrEmbeddingModelAmbiguous = errors.New("embedding service does not expose one unambiguous model")

// SaveEmbeddingServiceRequest 支持保留默认模型身份、显式指定模型 ID，或引用已有平台 LLM Gateway。
type SaveEmbeddingServiceRequest struct {
	GatewayID, SourceGatewayID, ModelID, BaseURL string
	ExpectedRevision                             uint64
	Credential                                   EmbeddingCredentialInput
}

// SaveEmbeddingServiceResult 保留内部模型身份供知识服务更新默认引用，公开页面不显示这些字段。
type SaveEmbeddingServiceResult struct {
	EmbeddingConnectionResult
	ModelID string
}

// SaveEmbeddingService 首次从唯一目录自动选定模型并实测维度；已有模型身份和维度必须保留。
// 目录不唯一、探测失败或旧维度不匹配时，不保存连接或凭据。
func (r *Registry) SaveEmbeddingService(ctx context.Context, request SaveEmbeddingServiceRequest) (SaveEmbeddingServiceResult, error) {
	if err := requireEmbeddingServiceAdmin(ctx); err != nil {
		return SaveEmbeddingServiceResult{}, err
	}
	gateway, current, err := r.prepareEmbeddingServiceGateway(ctx, request)
	if err != nil {
		return SaveEmbeddingServiceResult{}, err
	}

	modelID, err := r.embeddingServiceModel(ctx, current, request)
	if err != nil {
		return SaveEmbeddingServiceResult{}, err
	}
	if _, exists := gateway.Models[modelID]; !exists {
		probe, probeErr := r.ProbeEmbedding(ctx, embeddingServiceProbe(current, request, modelID))
		if probeErr != nil {
			return SaveEmbeddingServiceResult{}, probeErr
		}
		gateway.Models[modelID] = Model{ProviderID: "openai", ModelID: modelID, EmbeddingDimension: probe.Dimension}
	}
	result, err := r.SaveEmbeddingConnection(ctx, SaveEmbeddingConnectionRequest{Gateway: gateway, SourceGatewayID: request.SourceGatewayID, ExpectedRevision: request.ExpectedRevision, Credential: &request.Credential})
	return SaveEmbeddingServiceResult{EmbeddingConnectionResult: result, ModelID: modelID}, err
}

func embeddingServiceProbe(current Gateway, request SaveEmbeddingServiceRequest, modelID string) ProbeEmbeddingRequest {
	return ProbeEmbeddingRequest{GatewayID: current.ID, SourceGatewayID: request.SourceGatewayID, BaseURL: request.BaseURL, ModelID: modelID, HeaderKey: request.Credential.HeaderKey, HeaderValue: request.Credential.HeaderValue}
}

func (r *Registry) embeddingServiceModel(ctx context.Context, current Gateway, request SaveEmbeddingServiceRequest) (string, error) {
	if modelID := strings.TrimSpace(request.ModelID); modelID != "" {
		if !modelIDPattern.MatchString(modelID) {
			return "", ErrInvalid
		}
		return modelID, nil
	}
	if len(current.Models) == 1 {
		for name := range current.Models {
			return name, nil
		}
	}
	if len(current.Models) > 1 {
		return "", ErrEmbeddingModelAmbiguous
	}
	values, err := r.DiscoverEmbeddingModels(ctx, DiscoverModelsRequest{GatewayID: current.ID, SourceGatewayID: request.SourceGatewayID, BaseURL: request.BaseURL, HeaderKey: request.Credential.HeaderKey, HeaderValue: request.Credential.HeaderValue})
	if err != nil {
		return "", err
	}
	if len(values) != 1 {
		return "", ErrEmbeddingModelAmbiguous
	}
	return values[0].ModelID, nil
}

func requireEmbeddingServiceAdmin(ctx context.Context) error {
	principal, authenticated := iam.PrincipalFromContext(ctx)
	if !authenticated || principal.SubjectID == "" || !principal.IsPlatformAdmin() || principal.Status != "" && principal.Status != iam.UserActive {
		return ErrForbidden
	}
	return nil
}

func (r *Registry) prepareEmbeddingServiceGateway(ctx context.Context, request SaveEmbeddingServiceRequest) (Gateway, Gateway, error) {
	current, err := r.repository.GetGateway(ctx, request.GatewayID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Gateway{}, Gateway{}, err
	}
	if current.Revision != request.ExpectedRevision {
		return Gateway{}, Gateway{}, ErrRevisionConflict
	}
	if current.Revision > 0 && (current.Kind != GatewayKindEmbedding || current.Source != GatewaySourceCustom) {
		return Gateway{}, Gateway{}, ErrInvalid
	}
	gateway := current
	if gateway.ID == "" {
		gateway = Gateway{ID: request.GatewayID, Name: "Embedding", Source: GatewaySourceCustom, Kind: GatewayKindEmbedding, Models: map[string]Model{}}
	}
	gateway.Models = maps.Clone(gateway.Models)
	gateway.BaseURL = request.BaseURL
	return gateway, current, nil
}
