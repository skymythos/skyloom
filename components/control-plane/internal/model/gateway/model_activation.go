package llmgateway

import (
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"strings"

	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// ModelActivationIssue 描述一个模型字段未满足激活合同的原因。
type ModelActivationIssue struct {
	ModelID string `json:"modelId"`
	Field   string `json:"field"`
	Code    string `json:"code"`
}

// ModelActivationError 汇总同一次保存中的模型字段错误。
type ModelActivationError struct {
	Issues []ModelActivationIssue `json:"issues"`
}

// Error 返回稳定的错误类别，不包含敏感配置。
func (e *ModelActivationError) Error() string { return "invalid model activation" }

// Unwrap 保持与现有参数错误分类兼容。
func (e *ModelActivationError) Unwrap() error { return ErrInvalid }

// SaveActivatedModels 在保存前验证新增或改变执行合同的模型，并沿用版本比较写入。
func (r *Registry) SaveActivatedModels(ctx context.Context, request SaveRequest) (Gateway, error) {
	if err := requireAdmin(ctx); err != nil {
		return Gateway{}, err
	}
	if !idPattern.MatchString(request.Gateway.ID) {
		return Gateway{}, ErrInvalid
	}
	current, err := r.repository.GetGateway(ctx, request.Gateway.ID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Gateway{}, err
	}
	if errors.Is(err, ErrNotFound) {
		if request.ExpectedRevision != 0 {
			return Gateway{}, ErrRevisionConflict
		}
		current = Gateway{}
	}
	if err == nil && current.Revision != request.ExpectedRevision {
		return Gateway{}, ErrRevisionConflict
	}
	issues := validateModelActivation(current, request.Gateway)
	if len(issues) > 0 {
		return Gateway{}, &ModelActivationError{Issues: issues}
	}
	return r.Save(ctx, request)
}
func validateModelActivation(current, next Gateway) []ModelActivationIssue {
	names := make([]string, 0, len(next.Models))
	for name := range next.Models {
		names = append(names, name)
	}
	sort.Strings(names)
	counts := map[string]int{}
	for _, name := range names {
		counts[next.Models[name].ModelID]++
	}
	var issues []ModelActivationIssue
	for _, name := range names {
		model := next.Models[name]
		old, exists := current.Models[name]
		changed := !exists || current.BaseURL != next.BaseURL || activationChanged(old, model)
		if changed {
			issues = append(issues, validateActivatedModel(name, model, counts[model.ModelID])...)
		}
		if model.Pricing.Validate() != nil {
			issues = append(issues, invalidPricingIssues(model.ModelID, model.Pricing)...)
		}
	}
	return issues
}
func activationChanged(a, b Model) bool {
	_, oldProtocols, oldErr := normalizeModelProtocols(a.Protocol, a.SupportedProtocols)
	_, newProtocols, newErr := normalizeModelProtocols(b.Protocol, b.SupportedProtocols)
	oldModalities, oldModalityErr := normalizeInputModalities(a.InputModalities)
	newModalities, newModalityErr := normalizeInputModalities(b.InputModalities)
	return oldErr != nil || newErr != nil || !sameProtocols(oldProtocols, newProtocols) ||
		oldModalityErr != nil || newModalityErr != nil || !slices.Equal(oldModalities, newModalities) ||
		a.ModelID != b.ModelID || a.ProviderID != b.ProviderID || a.BaseURL != b.BaseURL ||
		a.PreferredRuntimeID != b.PreferredRuntimeID || a.ContextWindowTokens != b.ContextWindowTokens || a.MaxOutputTokens != b.MaxOutputTokens
}
func sameProtocols(a, b []runnerv1.ModelProtocol) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	counts := map[runnerv1.ModelProtocol]int{}
	for _, p := range a {
		counts[p]++
	}
	for _, p := range b {
		counts[p]--
	}
	for _, n := range counts {
		if n != 0 {
			return false
		}
	}
	return true
}
func validateActivatedModel(name string, model Model, duplicates int) []ModelActivationIssue {
	var issues []ModelActivationIssue
	add := func(field, code string) { issues = append(issues, ModelActivationIssue{model.ModelID, field, code}) }
	if !modelNamePattern.MatchString(name) {
		add("logicalName", "invalid")
	}
	if !modelIDPattern.MatchString(model.ModelID) {
		add("modelId", "invalid")
	} else if duplicates > 1 {
		add("modelId", "duplicate")
	}
	if !providerPattern.MatchString(model.ProviderID) {
		add("providerId", "invalid")
	}
	if model.BaseURL != "" && validateBaseURL(model.BaseURL) != nil {
		add("baseUrl", "invalid")
	}
	issues = append(issues, validateActivationCapacity(model)...)
	issues = append(issues, validateActivationProtocols(model)...)
	issues = append(issues, validateActivationInputModalities(model)...)

	return issues
}

func validateActivationInputModalities(model Model) []ModelActivationIssue {
	if err := validateModelInputModalities(model.InputModalities); err != nil {
		return []ModelActivationIssue{{model.ModelID, "inputModalities", "invalid"}}
	}
	return nil
}

func validateActivationCapacity(model Model) []ModelActivationIssue {
	var issues []ModelActivationIssue
	const maxSafeInteger int64 = 1<<53 - 1
	if model.ContextWindowTokens <= 0 || int64(model.ContextWindowTokens) > maxSafeInteger {
		issues = append(issues, ModelActivationIssue{model.ModelID, "contextWindowTokens", "invalid"})
	}
	if model.MaxOutputTokens <= 0 || int64(model.MaxOutputTokens) > maxSafeInteger {
		issues = append(issues, ModelActivationIssue{model.ModelID, "maxOutputTokens", "invalid"})
	} else if model.ContextWindowTokens > 0 && model.MaxOutputTokens > model.ContextWindowTokens {
		issues = append(issues, ModelActivationIssue{model.ModelID, "maxOutputTokens", "exceeds_context"})
	}
	return issues
}

func validateActivationProtocols(model Model) []ModelActivationIssue {
	_, protocols, err := normalizeModelProtocols(model.Protocol, model.SupportedProtocols)
	if err != nil {
		return []ModelActivationIssue{{model.ModelID, "supportedProtocols", "invalid"}}
	}
	if model.PreferredRuntimeID != "" {
		if _, ok := selectCompatibleAgentRuntime(strings.TrimSpace(model.PreferredRuntimeID), protocols, model.ContextWindowTokens, model.MaxOutputTokens); !ok {
			return []ModelActivationIssue{{model.ModelID, "preferredRuntimeId", "invalid"}}
		}
	}
	return nil
}

func invalidPricingIssues(name string, prices llmcost.Prices) []ModelActivationIssue {
	var issues []ModelActivationIssue
	addRates := func(prefix string, input, output, reasoning, read, write float64) {
		for _, rate := range []struct {
			field string
			value float64
		}{{"inputUsdPerMillion", input}, {"outputUsdPerMillion", output}, {"reasoningUsdPerMillion", reasoning}, {"cacheReadUsdPerMillion", read}, {"cacheWriteUsdPerMillion", write}} {
			if math.IsNaN(rate.value) || math.IsInf(rate.value, 0) || rate.value < 0 || rate.value > 1_000_000 {
				issues = append(issues, ModelActivationIssue{name, prefix + rate.field, "invalid"})
			}
		}
	}
	addRates("pricing.", prices.Input, prices.Output, prices.Reasoning, prices.CacheRead, prices.CacheWrite)
	if tier := prices.LongContext; tier != nil {
		if tier.ThresholdTokens <= 0 {
			issues = append(issues, ModelActivationIssue{name, "pricing.longContext.thresholdTokens", "invalid"})
		}
		addRates("pricing.longContext.", tier.Input, tier.Output, tier.Reasoning, tier.CacheRead, tier.CacheWrite)
	}
	if len(issues) == 0 {
		issues = append(issues, ModelActivationIssue{name, "pricing.longContext", "invalid"})
	}
	return issues
}
