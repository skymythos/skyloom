package llmgateway

import (
	"context"
	"slices"
	"strings"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type workspaceModelScope struct{}

type WorkspaceDefaults interface {
	DefaultModelKey(context.Context, string) (string, error)
}

// WithWorkspaceModelScope 由完成准入的执行入口设置，只影响尚未冻结的新任务默认模型及工作区共享凭据降级。
func WithWorkspaceModelScope(ctx context.Context, workspaceID string) context.Context {
	return context.WithValue(ctx, workspaceModelScope{}, workspaceID)
}

// WorkspaceModelScopeFromContext 返回当前上下文绑定的工作区 ID，未绑定时返回空串。
func WorkspaceModelScopeFromContext(ctx context.Context) string {
	workspaceID, _ := ctx.Value(workspaceModelScope{}).(string)
	return strings.TrimSpace(workspaceID)
}

func (r *Registry) SetWorkspaceDefaults(defaults WorkspaceDefaults) error {
	if defaults == nil {
		return ErrInvalid
	}
	r.workspaceDefaults = defaults
	return nil
}

func (r *Registry) workspaceDefault(ctx context.Context) (ModelRef, bool, error) {
	workspaceID, _ := ctx.Value(workspaceModelScope{}).(string)
	if workspaceID == "" || r.workspaceDefaults == nil {
		return ModelRef{}, false, nil
	}
	principal, ok := identity.PrincipalFromContext(ctx)
	if !ok || !principal.CanAccessWorkspace(workspaceID) {
		return ModelRef{}, false, ErrForbidden
	}
	key, err := r.workspaceDefaults.DefaultModelKey(ctx, workspaceID)
	if err != nil || key == "" {
		return ModelRef{}, false, err
	}
	gatewayID, model, ok := strings.Cut(key, ":")
	if !ok {
		return ModelRef{}, false, ErrInvalid
	}
	return ModelRef{GatewayID: gatewayID, Model: model}, true, nil
}

func validateGateway(g Gateway) error {
	if g.Kind == GatewayKindPersonalProvider {
		provider, ok := lookupPersonalProvider(g.ID)
		if !ok {
			return ErrInvalid
		}
		_, err := provider.trustedGateway(g)
		if err != nil {
			return ErrInvalid
		}
		return nil
	}
	if err := validateGatewayMetadata(g); err != nil {
		return err
	}
	protocols, err := validateGatewayProtocols(g.Protocols)
	if err != nil {
		return err
	}
	return validateGatewayModels(g.Kind, g.Models, protocols)
}

func validateGatewayMetadata(g Gateway) error {
	if !validGatewaySourceAndKind(g) || !validGatewayIdentityAndName(g) || !validGatewayEndpointAndProtocols(g) {
		return ErrInvalid
	}
	return nil
}

func validGatewaySourceAndKind(g Gateway) bool {
	if g.Source != GatewaySourceCustom && g.Source != GatewaySourceBuiltin {
		return false
	}
	if g.Kind != GatewayKindLLM && g.Kind != GatewayKindEmbedding {
		return false
	}
	if g.Kind == GatewayKindLLM && g.Source != GatewaySourceCustom {
		return false
	}
	return g.SourceGatewayID == "" || (g.Kind == GatewayKindEmbedding && g.Source == GatewaySourceCustom && idPattern.MatchString(g.SourceGatewayID))
}

func validGatewayIdentityAndName(g Gateway) bool {
	trimmed := strings.TrimSpace(g.Name)
	return idPattern.MatchString(g.ID) && trimmed != "" && len(g.Name) <= 128 && trimmed == g.Name
}

func validGatewayEndpointAndProtocols(g Gateway) bool {
	if validateBaseURL(g.BaseURL) != nil {
		return false
	}
	if g.Kind == GatewayKindEmbedding {
		return len(g.Models) > 0 && len(g.Protocols) == 0
	}
	return len(g.Models) == 0 || len(g.Protocols) > 0
}

func validateGatewayProtocols(raw []runnerv1.ModelProtocol) (map[runnerv1.ModelProtocol]struct{}, error) {
	protocols := make(map[runnerv1.ModelProtocol]struct{}, len(raw))
	for _, protocol := range raw {
		if !protocol.Valid() {
			return nil, ErrInvalid
		}
		if _, duplicate := protocols[protocol]; duplicate {
			return nil, ErrInvalid
		}
		protocols[protocol] = struct{}{}
	}
	return protocols, nil
}

func validateGatewayModels(kind GatewayKind, models map[string]Model, protocols map[runnerv1.ModelProtocol]struct{}) error {
	for name, m := range models {
		if err := validateSingleGatewayModel(kind, name, m, protocols); err != nil {
			return err
		}
	}
	return nil
}

func validateSingleGatewayModel(kind GatewayKind, name string, m Model, protocols map[runnerv1.ModelProtocol]struct{}) error {
	if !validModelNameForKind(kind, name, m.ModelID) || !validModelCommonFields(m) {
		return ErrInvalid
	}
	if kind == GatewayKindEmbedding {
		return validateEmbeddingModelFields(m)
	}
	if err := validateLLMModelFields(m, protocols); err != nil {
		return err
	}
	return m.Pricing.Validate()
}

func validModelNameForKind(kind GatewayKind, name, modelID string) bool {
	if kind == GatewayKindEmbedding {
		return modelIDPattern.MatchString(name) && name == modelID
	}
	return modelNamePattern.MatchString(name)
}

func validModelCommonFields(m Model) bool {
	if !providerPattern.MatchString(m.ProviderID) || !modelIDPattern.MatchString(m.ModelID) || !validIconBrand(m.IconBrand) {
		return false
	}
	return m.BaseURL == "" || validateBaseURL(m.BaseURL) == nil
}

func validateEmbeddingModelFields(m Model) error {
	if m.PreferredRuntimeID != "" || m.Protocol != "" || len(m.SupportedProtocols) > 0 || len(m.InputModalities) > 0 || m.EmbeddingDimension <= 0 || m.ContextWindowTokens != 0 || m.MaxOutputTokens != 0 {
		return ErrInvalid
	}
	return m.Pricing.Validate()
}

func validateLLMModelFields(m Model, protocols map[runnerv1.ModelProtocol]struct{}) error {
	if validateModelInputModalities(m.InputModalities) != nil || !m.Protocol.Valid() || m.EmbeddingDimension != 0 || m.ContextWindowTokens < 0 || m.MaxOutputTokens < 0 {
		return ErrInvalid
	}
	if _, supported := protocols[m.Protocol]; !supported {
		return ErrInvalid
	}
	if m.PreferredRuntimeID != "" {
		if _, compatible := selectCompatibleAgentRuntime(m.PreferredRuntimeID, m.SupportedProtocols, m.ContextWindowTokens, m.MaxOutputTokens); !compatible {
			return ErrInvalid
		}
	}
	return validateModelSupportedProtocols(m.Protocol, m.SupportedProtocols, protocols)
}

func validateModelSupportedProtocols(primary runnerv1.ModelProtocol, supported []runnerv1.ModelProtocol, gatewayProtocols map[runnerv1.ModelProtocol]struct{}) error {
	capabilities := make(map[runnerv1.ModelProtocol]bool, len(supported))
	for _, capability := range supported {
		if !capability.Valid() || capabilities[capability] {
			return ErrInvalid
		}
		if _, exists := gatewayProtocols[capability]; !exists {
			return ErrInvalid
		}
		capabilities[capability] = true
	}
	if len(capabilities) > 0 && !capabilities[primary] {
		return ErrInvalid
	}
	return nil
}

func normalizeGateway(g Gateway) (Gateway, error) {
	normalizeGatewayDefaults(&g)
	g.Models = cloneModels(g.Models)
	if g.Kind == GatewayKindEmbedding {
		models, err := normalizeEmbeddingModels(g.Models)
		if err != nil {
			return Gateway{}, err
		}
		g.Models = models
	}
	seen, err := normalizeGatewayModels(g.Kind, g.Models)
	if err != nil {
		return Gateway{}, err
	}
	g.Protocols = make([]runnerv1.ModelProtocol, 0, len(seen))
	for protocol := range seen {
		g.Protocols = append(g.Protocols, protocol)
	}
	slices.Sort(g.Protocols)
	return g, nil
}

func normalizeGatewayDefaults(g *Gateway) {
	if g.Enabled == nil {
		enabled := true
		g.Enabled = &enabled
	}
	if g.Source == "" {
		g.Source = GatewaySourceCustom
	}
	if g.Kind == "" {
		g.Kind = GatewayKindLLM
	}
	g.SourceGatewayID = strings.TrimSpace(g.SourceGatewayID)
	if g.Kind != GatewayKindEmbedding || g.Source == GatewaySourceBuiltin {
		g.SourceGatewayID = ""
	}
}

func normalizeEmbeddingModels(input map[string]Model) (map[string]Model, error) {
	models := make(map[string]Model, len(input))
	for _, model := range input {
		modelID := strings.TrimSpace(model.ModelID)
		if _, duplicate := models[modelID]; duplicate {
			return nil, ErrInvalid
		}
		models[modelID] = model
	}
	return models, nil
}

func normalizeGatewayModels(kind GatewayKind, models map[string]Model) (map[runnerv1.ModelProtocol]bool, error) {
	seen := make(map[runnerv1.ModelProtocol]bool)
	for name, model := range models {
		model.PreferredRuntimeID = strings.TrimSpace(model.PreferredRuntimeID)
		model.DefaultRuntimeID = ""
		if kind == GatewayKindEmbedding {
			model.Protocol = ""
			models[name] = model
			continue
		}
		var err error
		model.Protocol, model.SupportedProtocols, err = normalizeModelProtocols(model.Protocol, model.SupportedProtocols)
		if err != nil {
			return nil, err
		}
		model.InputModalities, err = normalizeInputModalities(model.InputModalities)
		if err != nil {
			return nil, err
		}
		models[name] = model
		for _, protocol := range model.SupportedProtocols {
			seen[protocol] = true
		}
	}
	return seen, nil
}
