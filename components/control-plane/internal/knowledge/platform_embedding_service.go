package knowledge

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type platformEmbeddingRegistry interface {
	EmbeddingOptions(context.Context) (llmgateway.EmbeddingGatewayOptions, error)
	ListEmbeddingAdmin(context.Context) ([]llmgateway.Gateway, error)
	StatusEmbeddingPlatform(context.Context, string) ([]llmgateway.PlatformCredentialStatus, error)
	SaveEmbeddingService(context.Context, llmgateway.SaveEmbeddingServiceRequest) (llmgateway.SaveEmbeddingServiceResult, error)
}

// PlatformEmbeddingService 只公开服务连接和脱敏鉴权状态，不公开模型选择和维度字段。
type PlatformEmbeddingService struct {
	BuiltinEnabled     bool   `json:"builtinEnabled"`
	BaseURL            string `json:"baseUrl"`
	HeaderKey          string `json:"headerKey"`
	Configured         bool   `json:"configured"`
	Revision           uint64 `json:"revision"`
	CredentialRevision uint64 `json:"credentialRevision"`
}

// SavePlatformEmbeddingServiceInput 以两个 revision 保留原子连接/凭据 CAS；空 Value 仅复用原地址同 Header 的凭据。
type SavePlatformEmbeddingServiceInput struct {
	BaseURL                    string `json:"baseUrl"`
	HeaderKey                  string `json:"headerKey"`
	HeaderValue                string `json:"headerValue,omitempty"`
	ExpectedRevision           uint64 `json:"expectedRevision"`
	ExpectedCredentialRevision uint64 `json:"expectedCredentialRevision"`
}

type platformEmbeddingState struct {
	view     PlatformEmbeddingService
	gateway  llmgateway.Gateway
	selected *PlatformModel
}

func (s *Service) embeddingServiceState(ctx context.Context, principal Principal) (platformEmbeddingState, error) {
	if err := requireKnowledgePlatformAdmin(principal); err != nil {
		return platformEmbeddingState{}, err
	}
	registry, ok := s.gatewayModels.(platformEmbeddingRegistry)
	if !ok {
		return platformEmbeddingState{}, ErrBackendUnavailable
	}
	return s.readEmbeddingServiceState(ctx, registry)
}

func (s *Service) readEmbeddingServiceState(ctx context.Context, registry platformEmbeddingRegistry) (platformEmbeddingState, error) {
	models, err := s.repository.ListPlatformModels(ctx)
	if err != nil {
		return platformEmbeddingState{}, err
	}
	selected, err := defaultEmbeddingModel(models)
	if err != nil {
		return platformEmbeddingState{}, err
	}
	options, err := registry.EmbeddingOptions(ctx)
	if err != nil {
		return platformEmbeddingState{}, err
	}
	values, err := registry.ListEmbeddingAdmin(ctx)
	if err != nil {
		return platformEmbeddingState{}, err
	}
	state := platformEmbeddingState{selected: selected, gateway: llmgateway.Gateway{ID: options.Custom.GatewayID}, view: PlatformEmbeddingService{HeaderKey: "Authorization"}}
	if selected == nil && options.Builtin.Available {
		state.view.BuiltinEnabled, state.view.Configured = true, true
		return state, nil
	}
	gateway, found := selectEmbeddingServiceGateway(values, selected)
	if found {
		return embeddingStateForGateway(ctx, registry, gateway, selected, options)
	}

	if selected != nil {
		return platformEmbeddingState{}, ErrBackendUnavailable
	}
	return state, nil
}

type builtinEmbeddingModels interface {
	ResolveBuiltinEmbedding(context.Context) (llmgateway.ResolvedEmbedding, error)
}

// ResolveCurrentPlatformEmbedding 为内部记忆桥解析当前生效的平台级 Embedding 连接与鉴权头。
// 例如管理员已保存 custom-embedding → 返回最新地址与凭据；仅启用内置服务 → 返回 builtin-embedding；均未配置 → ErrBackendUnavailable。
func (s *Service) ResolveCurrentPlatformEmbedding(ctx context.Context) (llmgateway.ResolvedEmbedding, error) {
	values, err := s.repository.ListPlatformModels(ctx)
	if err != nil {
		return llmgateway.ResolvedEmbedding{}, err
	}
	selected, err := defaultEmbeddingModel(values)
	if err != nil {
		return llmgateway.ResolvedEmbedding{}, err
	}
	if selected != nil {
		return s.resolveCurrentDefaultEmbedding(ctx, selected)
	}
	builtin, ok := s.gatewayModels.(builtinEmbeddingModels)
	if !ok {
		return llmgateway.ResolvedEmbedding{}, ErrBackendUnavailable
	}
	resolved, err := builtin.ResolveBuiltinEmbedding(ctx)
	if err != nil || !validCurrentPlatformEmbedding(resolved, resolved.Dimension) {
		return llmgateway.ResolvedEmbedding{}, ErrBackendUnavailable
	}
	return resolved, nil
}

func (s *Service) resolveCurrentDefaultEmbedding(ctx context.Context, selected *PlatformModel) (llmgateway.ResolvedEmbedding, error) {
	models, ok := s.gatewayModels.(platformEmbeddingModels)
	if !ok {
		return llmgateway.ResolvedEmbedding{}, ErrBackendUnavailable
	}
	resolved, err := models.ResolvePlatformEmbeddingAt(ctx, llmgateway.ModelRef{GatewayID: selected.GatewayID, Model: selected.GatewayModel}, 0)
	if err != nil || !validCurrentPlatformEmbedding(resolved, selected.Parameters.EmbeddingDimension) {
		return llmgateway.ResolvedEmbedding{}, ErrBackendUnavailable
	}
	return resolved, nil
}

func validCurrentPlatformEmbedding(resolved llmgateway.ResolvedEmbedding, expectedDimension int) bool {
	return resolved.CredentialSource == llmgateway.CredentialSourcePlatform && resolved.CredentialRevision > 0 && resolved.Dimension > 0 && resolved.Dimension == expectedDimension
}

// GetPlatformEmbeddingService 内置部署只返回启用状态；外部连接不回传鉴权值。
func (s *Service) GetPlatformEmbeddingService(ctx context.Context, principal Principal) (PlatformEmbeddingService, error) {
	state, err := s.embeddingServiceState(ctx, principal)
	return state.view, err
}

// SavePlatformEmbeddingService 自动保留现行默认模型身份，首次接入才自动发现唯一模型。
// 网关提交后默认引用若失败会显式返回错误，重试复用已存连接，不把部分成功伪装完成。
func (s *Service) SavePlatformEmbeddingService(ctx context.Context, principal Principal, input SavePlatformEmbeddingServiceInput) (PlatformEmbeddingService, error) {
	state, err := s.embeddingServiceState(ctx, principal)
	if err != nil {
		return PlatformEmbeddingService{}, err
	}
	request, err := preparePlatformEmbeddingSave(state, input)
	if err != nil {
		return PlatformEmbeddingService{}, err
	}
	registry := s.gatewayModels.(platformEmbeddingRegistry)
	result, err := registry.SaveEmbeddingService(ctx, request)
	if err != nil {
		return PlatformEmbeddingService{}, err
	}
	if err = s.ensurePlatformEmbeddingDefault(ctx, principal, state, result); err != nil {
		return PlatformEmbeddingService{}, err
	}
	return s.GetPlatformEmbeddingService(ctx, principal)
}

func preparePlatformEmbeddingSave(state platformEmbeddingState, input SavePlatformEmbeddingServiceInput) (llmgateway.SaveEmbeddingServiceRequest, error) {
	if state.view.BuiltinEnabled {
		return llmgateway.SaveEmbeddingServiceRequest{}, ErrInvalid
	}
	baseURL, err := normalizedEmbeddingServiceURL(input.BaseURL)
	if err != nil {
		return llmgateway.SaveEmbeddingServiceRequest{}, err
	}
	if input.ExpectedRevision != state.view.Revision || input.ExpectedCredentialRevision != state.view.CredentialRevision {
		return llmgateway.SaveEmbeddingServiceRequest{}, llmgateway.ErrRevisionConflict
	}
	key := http.CanonicalHeaderKey(strings.TrimSpace(input.HeaderKey))
	if input.HeaderValue == "" && !embeddingServiceCredentialReusable(state.view, key, baseURL) {
		return llmgateway.SaveEmbeddingServiceRequest{}, llmgateway.ErrSecretUnavailable
	}
	request := llmgateway.SaveEmbeddingServiceRequest{GatewayID: state.gateway.ID, BaseURL: baseURL, ExpectedRevision: input.ExpectedRevision, Credential: llmgateway.EmbeddingCredentialInput{ExpectedRevision: input.ExpectedCredentialRevision}}
	if input.HeaderValue != "" {
		request.Credential.HeaderKey, request.Credential.HeaderValue = key, input.HeaderValue
	}
	if state.selected != nil {
		request.ModelID = state.selected.GatewayModel
	}
	return request, nil
}

func embeddingServiceCredentialReusable(view PlatformEmbeddingService, key, baseURL string) bool {
	return view.Configured && key == view.HeaderKey && strings.TrimRight(baseURL, "/") == strings.TrimRight(view.BaseURL, "/")
}

func (s *Service) ensurePlatformEmbeddingDefault(ctx context.Context, principal Principal, state platformEmbeddingState, result llmgateway.SaveEmbeddingServiceResult) error {
	if state.selected != nil {
		return nil
	}
	_, err := s.SavePlatformModel(ctx, Principal{SubjectID: principal.SubjectID, SystemAdmin: true, PlatformOperator: true}, SavePlatformModelRequest{GatewayID: result.Gateway.ID, GatewayModel: result.ModelID, DisplayName: "Embedding", Type: DataPlaneModelEmbedding, Default: true})
	if err != nil {
		return errors.Join(ErrBackendUnavailable, err)
	}
	return nil
}

func selectEmbeddingServiceGateway(values []llmgateway.Gateway, selected *PlatformModel) (llmgateway.Gateway, bool) {
	for _, gateway := range values {
		if selected != nil {
			if gateway.ID == selected.GatewayID {
				return gateway, true
			}
			continue
		}
		if gateway.Source != llmgateway.GatewaySourceBuiltin {
			return gateway, true
		}
	}
	return llmgateway.Gateway{}, false
}

func normalizedEmbeddingServiceURL(value string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", ErrInvalid
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	if strings.HasSuffix(parsed.Path, "/v1/embeddings") {
		parsed.Path = strings.TrimSuffix(parsed.Path, "/embeddings")
	}
	return parsed.String(), nil
}

func embeddingStateForGateway(ctx context.Context, registry platformEmbeddingRegistry, gateway llmgateway.Gateway, selected *PlatformModel, options llmgateway.EmbeddingGatewayOptions) (platformEmbeddingState, error) {
	state := platformEmbeddingState{selected: selected, gateway: gateway, view: PlatformEmbeddingService{HeaderKey: "Authorization"}}
	if gateway.Source == llmgateway.GatewaySourceBuiltin {
		if !options.Builtin.Available {
			return platformEmbeddingState{}, ErrBackendUnavailable
		}
		state.view.BuiltinEnabled, state.view.Configured = true, true
		return state, nil
	}
	if selected != nil {
		model, exists := gateway.Models[selected.GatewayModel]
		if !exists || model.EmbeddingDimension != selected.Parameters.EmbeddingDimension {
			return platformEmbeddingState{}, ErrBackendUnavailable
		}
	}
	state.view.BaseURL, state.view.Revision = gateway.BaseURL, gateway.Revision
	credentials, err := registry.StatusEmbeddingPlatform(ctx, gateway.ID)
	if err != nil {
		return platformEmbeddingState{}, err
	}
	if len(credentials) > 0 {
		credential := credentials[0]
		state.view.Configured, state.view.CredentialRevision = credential.Configured && !credential.NeedsReauthorization, credential.Revision
		if credential.HeaderKey != "" {
			state.view.HeaderKey = credential.HeaderKey
		}
	}
	return state, nil
}
