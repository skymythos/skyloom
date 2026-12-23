package cowork

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	autopilotservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"
)

const defaultAutopilotModelAPIKeyEnv = "FUSION_MODEL_API_KEY"

func BuildAutopilotSessionModelResolver(registry *llmgateway.Registry) autopilotservice.SessionModelResolver {
	if registry == nil {
		return nil
	}
	return func(ctx context.Context, workspaceID, modelRef string) (string, managed.ModelSpec, error) {
		return resolveAutopilotSessionModel(ctx, registry, workspaceID, modelRef)
	}
}

func resolveAutopilotSessionModel(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID, modelRef string,
) (string, managed.ModelSpec, error) {
	trimmed := strings.TrimSpace(modelRef)
	if trimmed == "" {
		return resolveDefaultAutopilotModel(ctx, registry, workspaceID)
	}
	return resolveNamedAutopilotModel(ctx, registry, workspaceID, trimmed)
}

func resolveDefaultAutopilotModel(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID string,
) (string, managed.ModelSpec, error) {
	if def, err := registry.ResolvePlatformAgentModel(ctx); err == nil {
		ref := llmgateway.ModelRef{GatewayID: def.GatewayID, Model: def.Model}
		if rt, spec, ok := tryResolveWorkspaceModel(ctx, registry, workspaceID, ref); ok {
			return rt, spec, nil
		}
	}
	items, err := registry.ListWorkspaceModels(ctx, workspaceID)
	if err != nil {
		return "", managed.ModelSpec{}, mapAutopilotModelErr(err, "")
	}
	for _, item := range items {
		gw, name, parseErr := automation.ParseModelKey(item.Key)
		if parseErr != nil {
			continue
		}
		if rt, spec, ok := tryResolveWorkspaceModel(ctx, registry, workspaceID, llmgateway.ModelRef{GatewayID: gw, Model: name}); ok {
			return rt, spec, nil
		}
	}
	return "", managed.ModelSpec{}, fmt.Errorf("%w: no usable workspace model configured", autopilotservice.ErrUnavailable)
}

func tryResolveWorkspaceModel(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID string,
	ref llmgateway.ModelRef,
) (string, managed.ModelSpec, bool) {
	resolved, err := registry.ResolveWorkspaceModel(ctx, workspaceID, ref)
	if err != nil {
		return "", managed.ModelSpec{}, false
	}
	rt, spec, err := buildAutopilotModelSpec(resolved)
	if err != nil {
		return "", managed.ModelSpec{}, false
	}
	return rt, spec, true
}

func resolveNamedAutopilotModel(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID, modelRef string,
) (string, managed.ModelSpec, error) {
	if gw, name, err := automation.ParseModelKey(modelRef); err == nil {
		return resolveExactAutopilotModel(ctx, registry, workspaceID, llmgateway.ModelRef{GatewayID: gw, Model: name}, modelRef)
	}
	if gw, name, ok := strings.Cut(modelRef, "/"); ok && gw != "" && name != "" {
		rt, spec, err := resolveExactAutopilotModel(ctx, registry, workspaceID, llmgateway.ModelRef{GatewayID: gw, Model: name}, modelRef)
		if err == nil || !errors.Is(err, autopilotservice.ErrInvalid) {
			return rt, spec, err
		}
	}
	return resolveCatalogAutopilotModel(ctx, registry, workspaceID, modelRef)
}

func resolveExactAutopilotModel(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID string,
	ref llmgateway.ModelRef,
	modelRef string,
) (string, managed.ModelSpec, error) {
	if resolved, ok := tryResolvePreferMemberModel(ctx, registry, workspaceID, ref); ok {
		autopilotservice.RecordResolvedGroupAttribution(ctx, "member", resolved.Pricing)
		return buildAutopilotModelSpec(resolved)
	}
	resolved, err := registry.ResolveWorkspaceModel(ctx, workspaceID, ref)
	if err != nil {
		return "", managed.ModelSpec{}, mapAutopilotModelErr(err, modelRef)
	}
	autopilotservice.RecordResolvedGroupAttribution(ctx, "bot", resolved.Pricing)
	return buildAutopilotModelSpec(resolved)
}

func tryResolvePreferMemberModel(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID string,
	ref llmgateway.ModelRef,
) (llmgateway.ResolvedModel, bool) {
	opt, ok := autopilotservice.GroupExecutionOptionsFromContext(ctx)
	if !ok || opt.CostAttribution != "prefer_member" || opt.OpenExternalCaller {
		return llmgateway.ResolvedModel{}, false
	}
	p, hasP := iam.PrincipalFromContext(ctx)
	if !hasP || p.SubjectID == "" || p.IsService() {
		return llmgateway.ResolvedModel{}, false
	}
	scopedCtx := llmgateway.WithWorkspaceModelScope(ctx, workspaceID)
	resolved, err := registry.ResolveForUser(scopedCtx, p.SubjectID, ref)
	if err != nil || resolved.CredentialSource != llmgateway.CredentialSourceUser || strings.TrimSpace(resolved.Secret) == "" {
		return llmgateway.ResolvedModel{}, false
	}
	return resolved, true
}

// HasMemberPersonalModelKey 仅在成员拥有对应网关个人 Key（而非工作区/平台回退 Key）时返回 true。
func HasMemberPersonalModelKey(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID, userID, modelRef string,
) bool {
	if registry == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(modelRef) == "" {
		return false
	}
	gw, name, err := automation.ParseModelKey(strings.TrimSpace(modelRef))
	if err != nil {
		gw, name, ok := strings.Cut(strings.TrimSpace(modelRef), "/")
		if !ok || gw == "" || name == "" {
			return false
		}
		return checkPersonalKeyRef(ctx, registry, workspaceID, userID, llmgateway.ModelRef{GatewayID: gw, Model: name})
	}
	return checkPersonalKeyRef(ctx, registry, workspaceID, userID, llmgateway.ModelRef{GatewayID: gw, Model: name})
}

func checkPersonalKeyRef(ctx context.Context, registry *llmgateway.Registry, workspaceID, userID string, ref llmgateway.ModelRef) bool {
	resolved, err := registry.ResolveForUser(llmgateway.WithWorkspaceModelScope(ctx, workspaceID), userID, ref)
	return err == nil && resolved.CredentialSource == llmgateway.CredentialSourceUser && strings.TrimSpace(resolved.Secret) != ""
}

func resolveCatalogAutopilotModel(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID, modelRef string,
) (string, managed.ModelSpec, error) {
	items, err := registry.ListWorkspaceModels(ctx, workspaceID)
	if err != nil {
		return "", managed.ModelSpec{}, mapAutopilotModelErr(err, modelRef)
	}
	var lastErr error
	for _, matchModelID := range []bool{false, true} {
		rt, spec, matched, resolveErr := resolveWorkspaceModelMatch(ctx, registry, workspaceID, items, modelRef, matchModelID)
		if resolveErr == nil && matched {
			return rt, spec, nil
		}
		if resolveErr != nil {
			lastErr = resolveErr
		}
	}
	if lastErr != nil {
		return "", managed.ModelSpec{}, lastErr
	}
	return "", managed.ModelSpec{}, fmt.Errorf("%w: workspace model %q unavailable", autopilotservice.ErrInvalid, modelRef)
}

func resolveWorkspaceModelMatch(
	ctx context.Context,
	registry *llmgateway.Registry,
	workspaceID string,
	items []llmgateway.WorkspaceModel,
	modelRef string,
	matchModelID bool,
) (string, managed.ModelSpec, bool, error) {
	var lastErr error
	for _, item := range items {
		gw, name, parseErr := automation.ParseModelKey(item.Key)
		if parseErr != nil {
			continue
		}
		target := name
		if matchModelID {
			target = item.ModelID
		}
		if target != modelRef {
			continue
		}
		rt, spec, err := resolveExactAutopilotModel(ctx, registry, workspaceID, llmgateway.ModelRef{GatewayID: gw, Model: name}, modelRef)
		if err == nil {
			return rt, spec, true, nil
		}
		lastErr = err
	}
	return "", managed.ModelSpec{}, false, lastErr
}

func buildAutopilotModelSpec(resolved llmgateway.ResolvedModel) (string, managed.ModelSpec, error) {
	runtimeID, protocol, ok := selectAutopilotRuntimeAndProtocol(resolved)
	if !ok {
		return "", managed.ModelSpec{}, fmt.Errorf("%w: model %q has no compatible agent runtime", autopilotservice.ErrInvalid, resolved.ModelID)
	}
	baseURL := resolved.BaseURL
	if raw := strings.TrimSpace(resolved.RawBaseURL); raw != "" {
		baseURL = llmgateway.RuntimeBaseURL(raw, protocol)
	}
	return runtimeID, managed.ModelSpec{
		RuntimeID:           runtimeID,
		ModelID:             resolved.ModelID,
		BaseURL:             baseURL,
		Protocol:            string(protocol),
		APIKeyEnv:           defaultAutopilotModelAPIKeyEnv,
		APIKey:              resolved.Secret,
		RuntimeCapabilities: modelv1.RuntimeCapabilities{ContextWindowTokens: uint64(max(resolved.ContextWindowTokens, 0)), MaxOutputTokens: uint64(max(resolved.MaxOutputTokens, 0)), InputModalities: slices.Clone(resolved.InputModalities)},
	}, nil
}

func selectAutopilotRuntimeAndProtocol(resolved llmgateway.ResolvedModel) (string, runnerv1.ModelProtocol, bool) {
	protocols := effectiveModelProtocols(resolved)
	if len(protocols) == 0 {
		return "", "", false
	}
	if rt, proto, ok := matchAutopilotRuntimeProtocol(resolved.PreferredRuntimeID, protocols); ok {
		return rt, proto, true
	}
	if rt, ok := llmgateway.SelectAgentRuntime(protocols, resolved.ContextWindowTokens, resolved.MaxOutputTokens); ok {
		if matchedRT, proto, match := matchAutopilotRuntimeProtocol(rt, protocols); match {
			return matchedRT, proto, true
		}
	}
	if proto, ok := llmgateway.SelectAgentProtocol(protocols); ok {
		if desc, found := agentruntime.Default(proto); found {
			return desc.RuntimeID, proto, true
		}
	}
	return "", "", false
}

func matchAutopilotRuntimeProtocol(runtimeID string, protocols []runnerv1.ModelProtocol) (string, runnerv1.ModelProtocol, bool) {
	trimmed := strings.TrimSpace(runtimeID)
	if trimmed == "" {
		return "", "", false
	}
	desc, ok := agentruntime.Lookup(trimmed)
	if !ok {
		return "", "", false
	}
	proto, match := llmgateway.SelectCLIProtocol(protocols, desc.ModelProtocols)
	if !match {
		return "", "", false
	}
	return trimmed, proto, true
}

func effectiveModelProtocols(resolved llmgateway.ResolvedModel) []runnerv1.ModelProtocol {
	if len(resolved.SupportedProtocols) > 0 {
		return resolved.SupportedProtocols
	}
	if resolved.Protocol.Valid() {
		return []runnerv1.ModelProtocol{resolved.Protocol}
	}
	return nil
}

func mapAutopilotModelErr(err error, modelRef string) error {
	switch {
	case errors.Is(err, llmgateway.ErrForbidden):
		return fmt.Errorf("%w: workspace model %q forbidden", autopilotservice.ErrForbidden, modelRef)
	case errors.Is(err, llmgateway.ErrNotFound), errors.Is(err, llmgateway.ErrInvalid):
		return fmt.Errorf("%w: workspace model %q unavailable", autopilotservice.ErrInvalid, modelRef)
	default:
		return fmt.Errorf("%w: resolve workspace model %q: %w", autopilotservice.ErrUnavailable, modelRef, err)
	}
}
