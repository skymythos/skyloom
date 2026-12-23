package llmgateway

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type developerCLIModel struct {
	reference ModelRef
	model     Model
}

// developerCLIProfileBindingValid 允许无绑定的显式禁用记录；启用或有绑定时必须双字段完整。
func developerCLIProfileBindingValid(enabled bool, reference ModelRef) bool {
	if reference == (ModelRef{}) {
		return !enabled
	}
	return reference.GatewayID != "" && reference.Model != ""
}

// effectiveDeveloperAgentCLIProfiles 合并管理员覆盖与未保存 CLI 的自动模型选择。
// 自动选择只读模型目录，revision=0，不读取密钥或写配置；已有禁用和绑定保持原义。
func (r *Registry) effectiveDeveloperAgentCLIProfiles(ctx context.Context) ([]DeveloperAgentCLIProfile, error) {
	stored, err := r.repository.ListDeveloperAgentCLIProfiles(ctx)
	if err != nil {
		return nil, err
	}
	gateways, err := r.repository.ListGateways(ctx)
	if err != nil {
		return nil, err
	}
	models, err := developerCLIModels(gateways)
	if err != nil {
		return nil, err
	}
	selection, err := r.repository.GetPlatformAgentModel(ctx)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	preferred := ModelRef{GatewayID: selection.GatewayID, Model: selection.Model}
	byID := make(map[string]DeveloperAgentCLIProfile, len(stored))
	for _, profile := range stored {
		byID[profile.CLIID] = profile
	}
	catalog := agentruntime.Catalog()
	values := make([]DeveloperAgentCLIProfile, 0, len(catalog))
	for _, descriptor := range catalog {
		profile, saved := byID[descriptor.RuntimeID]
		profile.CLIID = descriptor.RuntimeID
		profile.DisplayName = descriptor.DisplayName
		profile.SupportedProtocols = nativeModelProtocols(descriptor.ModelProtocols)
		profile.RequiresTokenCapacities = agentruntime.RequiresTokenCapacities(descriptor.RuntimeID)
		if !saved {
			profile.Enabled = true
			reference := automaticDeveloperCLIModel(profile.CLIID, models, preferred)
			profile.GatewayID, profile.Model = reference.GatewayID, reference.Model
		}
		projectDeveloperCLIStatus(&profile, models)
		values = append(values, profile)
	}
	return values, nil
}

func developerCLIModels(gateways []Gateway) ([]developerCLIModel, error) {
	models := make([]developerCLIModel, 0)
	for _, gateway := range gateways {
		if gateway.Kind != GatewayKindLLM || !gatewayEnabled(gateway) {
			continue
		}
		if err := validateGateway(gateway); err != nil {
			return nil, fmt.Errorf("invalid Developer Agent CLI gateway %q: %w", gateway.ID, err)
		}
		for name, model := range gateway.Models {
			models = append(models, developerCLIModel{reference: ModelRef{GatewayID: gateway.ID, Model: name}, model: model})
		}
	}
	sort.Slice(models, func(i, j int) bool {
		if models[i].reference.GatewayID != models[j].reference.GatewayID {
			return models[i].reference.GatewayID < models[j].reference.GatewayID
		}
		return models[i].reference.Model < models[j].reference.Model
	})
	return models, nil
}

func automaticDeveloperCLIModel(cliID string, models []developerCLIModel, preferred ModelRef) ModelRef {
	var first ModelRef
	for _, candidate := range models {
		if !developerCLIModelReady(cliID, candidate.model) {
			continue
		}
		if candidate.reference == preferred {
			return preferred
		}
		if first == (ModelRef{}) {
			first = candidate.reference
		}
	}
	return first
}

func developerCLIModelReady(cliID string, model Model) bool {
	return developerAgentCLIModelSupported(cliID, model) &&
		(!agentruntime.RequiresTokenCapacities(cliID) || model.ContextWindowTokens > 0 && model.MaxOutputTokens > 0)
}

func projectDeveloperCLIStatus(profile *DeveloperAgentCLIProfile, models []developerCLIModel) {
	profile.StatusCode = ""
	if !profile.Enabled {
		profile.Status = "disabled"
		return
	}
	profile.Status, profile.StatusCode = "unavailable", "model_unavailable"
	for _, candidate := range models {
		if candidate.reference != (ModelRef{GatewayID: profile.GatewayID, Model: profile.Model}) {
			continue
		}
		if !developerAgentCLIModelSupported(profile.CLIID, candidate.model) {
			profile.StatusCode = "protocol_unsupported"
			return
		}
		if !developerCLIModelReady(profile.CLIID, candidate.model) {
			profile.StatusCode = "model_capabilities_missing"
			return
		}
		profile.Status, profile.StatusCode = "available", ""
		return
	}
}

func nativeModelProtocols(values []string) []runnerv1.ModelProtocol {
	result := make([]runnerv1.ModelProtocol, len(values))
	for i, value := range values {
		result[i] = runnerv1.ModelProtocol(value)
	}
	return result
}
