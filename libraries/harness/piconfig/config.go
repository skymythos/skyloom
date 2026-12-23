// Package piconfig projects Fusion's already-authorized model routes into the
// non-secret files consumed by Pi Coding Agent.
package piconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const (
	ProtocolAnthropicMessages     = "anthropic-messages"
	ProtocolOpenAIResponses       = "openai-responses"
	ProtocolOpenAIChatCompletions = "openai-chat-completions"
	ProviderID                    = "fusion-development-gateway"
)

var environmentName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

type Route struct {
	ProviderID string
	ModelID    string
}

// Model 保留调用方声明的能力；effort 的可传输选项由协议决定，不与型号登记关联。
// 显式 false 禁用 reasoning；容量和输入类型不推测。
type Model struct {
	Route
	BaseURL             string
	Protocol            string
	APIKeyEnvironment   string
	ContextWindowTokens uint64
	MaxOutputTokens     uint64
	Inputs              []string
	Reasoning           *bool
}

type Request struct {
	Models  []Model
	Primary Route
}

type File struct {
	Path    string
	Content []byte
}

// Build 生成原生 Pi 模型和默认设置文件，不再要求 Reducer。
func Build(request Request) ([]File, error) {
	models, err := validate(request)
	if err != nil {
		return nil, err
	}
	providers := make(map[string]provider)
	for _, model := range models {
		current, found := providers[model.ProviderID]
		if !found {
			current = provider{BaseURL: model.BaseURL, API: piAPI(model.Protocol), APIKey: "$" + model.APIKeyEnvironment, AuthHeader: true}
		} else if current.BaseURL != model.BaseURL || current.API != piAPI(model.Protocol) || current.APIKey != "$"+model.APIKeyEnvironment {
			return nil, fmt.Errorf("Pi provider %q has inconsistent route configuration", model.ProviderID)
		}
		current.Models = append(current.Models, NativeModel(model))
		providers[model.ProviderID] = current
	}
	for id, current := range providers {
		sort.Slice(current.Models, func(i, j int) bool { return current.Models[i].ID < current.Models[j].ID })
		providers[id] = current
	}
	modelJSON, err := json.MarshalIndent(struct {
		Providers map[string]provider `json:"providers"`
	}{Providers: providers}, "", "  ")
	if err != nil {
		return nil, err
	}
	settingsJSON, err := buildSettings(request.Primary, models)
	if err != nil {
		return nil, err
	}
	return []File{{Path: "models.json", Content: append(modelJSON, '\n')}, {Path: "settings.json", Content: append(settingsJSON, '\n')}}, nil
}

func buildSettings(primary Route, models []Model) ([]byte, error) {
	settings := struct {
		DefaultProvider      string `json:"defaultProvider"`
		DefaultModel         string `json:"defaultModel"`
		DefaultThinkingLevel string `json:"defaultThinkingLevel,omitempty"`
	}{DefaultProvider: primary.ProviderID, DefaultModel: primary.ModelID}
	for _, model := range models {
		if model.Route != primary {
			continue
		}
		profile := reasoningFor(model)
		if profile != nil {
			settings.DefaultThinkingLevel = DefaultThinkingLevel(model)
		}
		break
	}
	return json.MarshalIndent(settings, "", "  ")
}

type provider struct {
	BaseURL    string    `json:"baseUrl"`
	API        string    `json:"api"`
	APIKey     string    `json:"apiKey"`
	AuthHeader bool      `json:"authHeader"`
	Models     []piModel `json:"models"`
}

type piModel struct {
	ID                   string             `json:"id"`
	ContextWindow        uint64             `json:"contextWindow,omitempty"`
	MaxTokens            uint64             `json:"maxTokens,omitempty"`
	Input                []string           `json:"input,omitempty"`
	Reasoning            *bool              `json:"reasoning,omitempty"`
	ThinkingLevelMap     map[string]*string `json:"thinkingLevelMap,omitempty"`
	NativeThinkingLevels []string           `json:"fusionNativeThinkingLevels,omitempty"`
	Compat               *piCompatibility   `json:"compat,omitempty"`
}

// NativeModel 返回声明的模型能力与按协议定义的 effort 设置。
func NativeModel(model Model) piModel {
	profile := reasoningFor(model)
	result := piModel{ID: model.ModelID, ContextWindow: model.ContextWindowTokens, MaxTokens: model.MaxOutputTokens, Input: append([]string(nil), model.Inputs...), Reasoning: model.Reasoning}
	if profile == nil {
		return result
	}
	reasoning := true
	result.Reasoning = &reasoning
	result.ThinkingLevelMap = thinkingLevelMap(*profile)
	result.NativeThinkingLevels = append([]string(nil), profile.levels...)
	result.Compat = profile.compatibility
	return result
}

func piAPI(protocol string) string {
	switch protocol {
	case ProtocolAnthropicMessages, ProtocolOpenAIResponses:
		return protocol
	case ProtocolOpenAIChatCompletions:
		return "openai-completions"
	default:
		return ""
	}
}

func validate(request Request) ([]Model, error) {
	if len(request.Models) == 0 || !validRoute(request.Primary) {
		return nil, errors.New("configuration requires models plus an explicit Pi primary route")
	}
	seen := make(map[Route]struct{}, len(request.Models))
	primary := false
	models := append([]Model(nil), request.Models...)
	sort.Slice(models, func(i, j int) bool {
		if models[i].ProviderID == models[j].ProviderID {
			return models[i].ModelID < models[j].ModelID
		}
		return models[i].ProviderID < models[j].ProviderID
	})
	for _, model := range models {
		if err := ValidateModel(model); err != nil {
			return nil, err
		}
		if _, duplicate := seen[model.Route]; duplicate {
			return nil, fmt.Errorf("duplicate Pi model route %q/%q", model.ProviderID, model.ModelID)
		}
		seen[model.Route] = struct{}{}
		if model.Route == request.Primary {
			primary = true
		}
		for _, input := range model.Inputs {
			if input != "text" && input != "image" {
				return nil, fmt.Errorf("unsupported Pi model input %q", input)
			}
		}
	}
	if !primary {
		return nil, errors.New("primary Pi route must be included in models")
	}
	return models, nil
}

func validRoute(route Route) bool {
	return strings.TrimSpace(route.ProviderID) == route.ProviderID && route.ProviderID != "" && strings.TrimSpace(route.ModelID) == route.ModelID && route.ModelID != ""
}

func validURL(value string) bool {
	parsed, err := url.ParseRequestURI(value)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}

// ValidateModel 校验 pi-ai 原生 Harness 共用的路由、协议、凭据变量和输入声明。
// 容量能否缺失由消费方决定；本函数不补模型能力或选择替代路由。

// ValidateModel 校验共享的模型路由与输入能力。
func ValidateModel(model Model) error {
	if !validRoute(model.Route) || !environmentName.MatchString(model.APIKeyEnvironment) || !validURL(model.BaseURL) || piAPI(model.Protocol) == "" {
		return errors.New("invalid Pi model route")
	}
	for _, input := range model.Inputs {
		if input != "text" && input != "image" {
			return fmt.Errorf("unsupported Pi model input %q", input)
		}
	}
	return nil
}
