package workspaceagent

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

const (
	// DefaultAssistantTurnTimeoutMinutes 是未单独保存平台超时配置时的默认单轮超时（15 分钟）。
	DefaultAssistantTurnTimeoutMinutes = 15
	MinAssistantTurnTimeoutMinutes     = 1
	MaxAssistantTurnTimeoutMinutes     = 60
	DefaultAssistantTurnTimeout        = DefaultAssistantTurnTimeoutMinutes * time.Minute
)

// RuntimeSettings 表示平台级助手/Agent 单轮执行超时与智能审批模型配置。
type RuntimeSettings struct {
	TurnTimeoutMinutes int        `json:"turnTimeoutMinutes"`
	SmartApprovalModel *ModelRef  `json:"smartApprovalModel,omitempty"`
	DefaultMinutes     int        `json:"defaultMinutes"`
	MinMinutes         int        `json:"minMinutes"`
	MaxMinutes         int        `json:"maxMinutes"`
	Revision           uint64     `json:"revision"`
	UpdatedBy          string     `json:"updatedBy,omitempty"`
	UpdatedAt          *time.Time `json:"updatedAt,omitempty"`
}

// SaveRuntimeSettingsRequest 表示管理员保存平台运行时设置的请求。
type SaveRuntimeSettingsRequest struct {
	TurnTimeoutMinutes int       `json:"turnTimeoutMinutes"`
	SmartApprovalModel *ModelRef `json:"smartApprovalModel,omitempty"`
	ExpectedRevision   uint64    `json:"expectedRevision"`
}

// RuntimeSettingsRepository 持久化平台级助手/Agent 运行时配置。
type RuntimeSettingsRepository interface {
	GetRuntimeSettings(context.Context) (RuntimeSettings, error)
	SaveRuntimeSettings(context.Context, RuntimeSettings, uint64) (RuntimeSettings, error)
}

// TurnTimeoutProvider 为 Worker、Sidecar 与飞书助手提供实时生效的单轮超时。
type TurnTimeoutProvider interface {
	EffectiveTurnTimeout(context.Context) (time.Duration, error)
}

// SmartApprovalPlatformModelResolver 解析并校验平台级网关与凭据。
type SmartApprovalPlatformModelResolver interface {
	ResolvePlatformModel(context.Context, llmgateway.ModelRef, uint64) (llmgateway.ResolvedModel, error)
}

// SmartApprovalModelProvider 为会话下发提供实时生效的智能审批独立轻量模型配置。
type SmartApprovalModelProvider interface {
	EffectiveSmartApprovalModel(context.Context) (*agentbotv1.Model, error)
}

// RuntimeSettingsService 管理平台级助手/Agent 运行时配置的读写与权限校验。
type RuntimeSettingsService struct {
	repository     RuntimeSettingsRepository
	platformModels SmartApprovalPlatformModelResolver
}

func NewRuntimeSettingsService(repository RuntimeSettingsRepository) (*RuntimeSettingsService, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &RuntimeSettingsService{repository: repository}, nil
}

// SetPlatformModels 绑定平台模型解析器，用于保存校验与下发时解密智能审批分类模型。
func (s *RuntimeSettingsService) SetPlatformModels(resolver SmartApprovalPlatformModelResolver) error {
	if s == nil || resolver == nil {
		return ErrInvalid
	}
	s.platformModels = resolver
	return nil
}

func defaultRuntimeSettings() RuntimeSettings {
	return RuntimeSettings{
		TurnTimeoutMinutes: DefaultAssistantTurnTimeoutMinutes,
		DefaultMinutes:     DefaultAssistantTurnTimeoutMinutes,
		MinMinutes:         MinAssistantTurnTimeoutMinutes,
		MaxMinutes:         MaxAssistantTurnTimeoutMinutes,
	}
}

func normalizeRuntimeSettings(value RuntimeSettings) RuntimeSettings {
	value.DefaultMinutes = DefaultAssistantTurnTimeoutMinutes
	value.MinMinutes = MinAssistantTurnTimeoutMinutes
	value.MaxMinutes = MaxAssistantTurnTimeoutMinutes
	if !validAssistantTurnTimeoutMinutes(value.TurnTimeoutMinutes) {
		value.TurnTimeoutMinutes = DefaultAssistantTurnTimeoutMinutes
	}
	if value.SmartApprovalModel != nil {
		gw := strings.TrimSpace(value.SmartApprovalModel.GatewayID)
		modelName := strings.TrimSpace(value.SmartApprovalModel.Model)
		if gw != "" && modelName != "" {
			value.SmartApprovalModel = &ModelRef{GatewayID: gw, Model: modelName}
		} else {
			value.SmartApprovalModel = nil
		}
	}
	return value
}

func validAssistantTurnTimeoutMinutes(minutes int) bool {
	return minutes >= MinAssistantTurnTimeoutMinutes && minutes <= MaxAssistantTurnTimeoutMinutes
}

func (s *RuntimeSettingsService) Get(ctx context.Context, principal identity.Principal) (RuntimeSettings, error) {
	if s == nil || s.repository == nil {
		return RuntimeSettings{}, ErrInvalid
	}
	if !principal.CanOperatePlatform() {
		return RuntimeSettings{}, ErrForbidden
	}
	stored, err := s.repository.GetRuntimeSettings(ctx)
	if errors.Is(err, ErrNotFound) {
		return defaultRuntimeSettings(), nil
	}
	if err != nil {
		return RuntimeSettings{}, err
	}
	return normalizeRuntimeSettings(stored), nil
}

func (s *RuntimeSettingsService) Save(ctx context.Context, principal identity.Principal, request SaveRuntimeSettingsRequest) (RuntimeSettings, error) {
	if s == nil || s.repository == nil {
		return RuntimeSettings{}, ErrInvalid
	}
	if !principal.CanOperatePlatform() {
		return RuntimeSettings{}, ErrForbidden
	}
	actorID := strings.TrimSpace(principal.SubjectID)
	if actorID == "" || !validAssistantTurnTimeoutMinutes(request.TurnTimeoutMinutes) {
		return RuntimeSettings{}, ErrInvalid
	}
	var smartApproval *ModelRef
	if request.SmartApprovalModel != nil {
		gw := strings.TrimSpace(request.SmartApprovalModel.GatewayID)
		modelName := strings.TrimSpace(request.SmartApprovalModel.Model)
		if gw == "" || modelName == "" {
			return RuntimeSettings{}, ErrInvalid
		}
		if s.platformModels != nil {
			resolved, resolveErr := s.platformModels.ResolvePlatformModel(ctx, llmgateway.ModelRef{GatewayID: gw, Model: modelName}, 0)
			if resolveErr != nil {
				return RuntimeSettings{}, ErrInvalid
			}
			if _, supported := llmgateway.SelectAgentProtocol(resolved.SupportedProtocols); !supported {
				return RuntimeSettings{}, ErrInvalid
			}
		}
		smartApproval = &ModelRef{GatewayID: gw, Model: modelName}
	}
	now := time.Now().UTC()
	saved, err := s.repository.SaveRuntimeSettings(ctx, RuntimeSettings{
		TurnTimeoutMinutes: request.TurnTimeoutMinutes,
		SmartApprovalModel: smartApproval,
		UpdatedBy:          actorID,
		UpdatedAt:          &now,
	}, request.ExpectedRevision)
	if err != nil {
		return RuntimeSettings{}, err
	}
	return normalizeRuntimeSettings(saved), nil
}

func (s *RuntimeSettingsService) EffectiveTurnTimeout(ctx context.Context) (time.Duration, error) {
	if s == nil || s.repository == nil {
		return DefaultAssistantTurnTimeout, nil
	}
	stored, err := s.repository.GetRuntimeSettings(ctx)
	if errors.Is(err, ErrNotFound) {
		return DefaultAssistantTurnTimeout, nil
	}
	if err != nil {
		return 0, err
	}
	normalized := normalizeRuntimeSettings(stored)
	return time.Duration(normalized.TurnTimeoutMinutes) * time.Minute, nil
}

// EffectiveSmartApprovalModel 解析平台级配置的智能审批独立轻量模型；未配置或解析失败时返回 nil 降级回退主模型。
func (s *RuntimeSettingsService) EffectiveSmartApprovalModel(ctx context.Context) (*agentbotv1.Model, error) {
	if s == nil || s.repository == nil || s.platformModels == nil {
		return nil, nil
	}
	stored, err := s.repository.GetRuntimeSettings(ctx)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		slog.Warn("load assistant runtime settings for smart approval failed", "error", err)
		return nil, nil
	}
	normalized := normalizeRuntimeSettings(stored)
	if normalized.SmartApprovalModel == nil {
		return nil, nil
	}
	resolved, err := s.platformModels.ResolvePlatformModel(ctx, llmgateway.ModelRef{
		GatewayID: normalized.SmartApprovalModel.GatewayID,
		Model:     normalized.SmartApprovalModel.Model,
	}, 0)
	if err != nil {
		slog.Warn("resolve smart approval platform model failed, falling back to session model",
			"gatewayId", normalized.SmartApprovalModel.GatewayID,
			"model", normalized.SmartApprovalModel.Model,
			"error", err,
		)
		return nil, nil
	}
	protocol, supported := llmgateway.SelectAgentProtocol(resolved.SupportedProtocols)
	if !supported {
		slog.Warn("smart approval platform model has no supported protocol, falling back to session model",
			"gatewayId", normalized.SmartApprovalModel.GatewayID,
			"model", normalized.SmartApprovalModel.Model,
		)
		return nil, nil
	}
	return &agentbotv1.Model{
		Protocol:   string(protocol),
		BaseURL:    modelRuntimeBaseURL(resolved, protocol),
		APIKey:     resolved.Secret,
		ModelID:    resolved.ModelID,
		ProviderID: resolved.ProviderID,
		Capabilities: modelv1.Capabilities{
			ContextWindowTokens: resolved.ContextWindowTokens,
			MaxOutputTokens:     resolved.MaxOutputTokens,
			InputModalities:     slices.Clone(resolved.InputModalities),
		},
	}, nil
}

func resolveRunSmartApprovalModel(ctx context.Context, mode ActionMode, settings TurnTimeoutProvider) *agentbotv1.Model {
	if mode != ActionModeSmartApproval {
		return nil
	}
	provider, ok := settings.(SmartApprovalModelProvider)
	if !ok || provider == nil {
		return nil
	}
	smartModel, err := provider.EffectiveSmartApprovalModel(ctx)
	if err != nil {
		return nil
	}
	return smartModel
}

func redactNativeEventData(data []byte, request agentbotv1.RunRequest) []byte {
	for _, secret := range []string{request.Model.APIKey, smartApprovalRequestAPIKey(request)} {
		if secret == "" {
			continue
		}
		encoded, _ := json.Marshal(secret)
		data = []byte(strings.ReplaceAll(string(data), string(encoded[1:len(encoded)-1]), "[REDACTED]"))
	}
	return data
}

func redactNativeSecretsText(text string, request agentbotv1.RunRequest) string {
	for _, secret := range []string{request.Model.APIKey, smartApprovalRequestAPIKey(request)} {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[REDACTED]")
		}
	}
	return text
}

func smartApprovalRequestAPIKey(request agentbotv1.RunRequest) string {
	if request.SmartApprovalModel == nil {
		return ""
	}
	return request.SmartApprovalModel.APIKey
}
