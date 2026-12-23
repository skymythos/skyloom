package agentruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/dshconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/qwenconfig"
)

const (
	ProtocolOpenAIResponses       = piconfig.ProtocolOpenAIResponses
	ProtocolAnthropicMessages     = piconfig.ProtocolAnthropicMessages
	ProtocolOpenAIChatCompletions = piconfig.ProtocolOpenAIChatCompletions
)

// ModelConfiguration 只包含已授权的非秘密配置；凭据由执行所有者逐次注入。
type ModelConfiguration struct {
	ModelID             string
	BaseURL             string
	Protocol            string
	APIKeyEnv           string
	ContextWindowTokens uint64
	MaxOutputTokens     uint64
	InputModalities     []string
	Instructions        string
}

// File 复用原生配置文件合同，路径相对于调用者已验证的原生目录。
type File = piconfig.File

// Configuration 返回原生文件与配置目录变量，不拥有文件或进程生命周期。
type Configuration struct {
	Files       []File
	Environment map[string]string
}

// Configure 生成指定 Harness 的平台路由配置；未知 runtime 拒绝而不回退。
func Configure(runtimeID string, entry ModelConfiguration) (Configuration, error) {
	var configuration Configuration
	var err error
	switch runtimeID {
	case "codex":
		configuration, err = configureCodex(entry)
	case "claude":
		configuration, err = configureClaude(entry)
	case "pi":
		configuration, err = configurePi(entry)
	case "deepseek":
		configuration, err = configureDeepSeek(entry)
	case "qwen":
		configuration, err = configureQwen(entry)
	default:
		return Configuration{}, errors.New("unsupported Agent runtime")
	}
	if err != nil {
		return Configuration{}, err
	}
	definition, _ := Get(runtimeID)
	configuration.Environment = map[string]string{definition.HomeEnv: "${CONFIG_DIR}"}
	return configuration, nil
}

func configureCodex(entry ModelConfiguration) (Configuration, error) {
	if entry.Protocol != ProtocolOpenAIResponses {
		return Configuration{}, fmt.Errorf("%s does not support protocol %q", "Codex", entry.Protocol)
	}
	model, _ := json.Marshal(entry.ModelID)
	baseURL, _ := json.Marshal(entry.BaseURL)
	instructions, _ := json.Marshal(entry.Instructions)
	content := fmt.Appendf(nil, "model = %s\ndeveloper_instructions = %s\nweb_search = \"disabled\"\nmodel_provider = \"fusion-development-gateway\"\n\n[model_providers.fusion-development-gateway]\nname = \"Fusion LLM Gateway\"\nbase_url = %s\nenv_key = \"%s\"\nwire_api = \"responses\"\nrequires_openai_auth = false\n", model, instructions, baseURL, entry.APIKeyEnv)
	content = append(content, []byte("\n[memories]\ngenerate_memories = false\nuse_memories = false\n")...)
	return Configuration{Files: []File{{Path: "config.toml", Content: content}}}, nil
}

func configureClaude(entry ModelConfiguration) (Configuration, error) {
	if entry.Protocol != ProtocolAnthropicMessages {
		return Configuration{}, fmt.Errorf("%s does not support protocol %q", "Claude", entry.Protocol)
	}
	content, err := ClaudeSettingsJSON(entry.BaseURL, entry.ModelID, entry.APIKeyEnv, entry.MaxOutputTokens)
	if err != nil {
		return Configuration{}, err
	}
	return Configuration{Files: []File{{Path: "settings.json", Content: content}}}, nil
}

func configurePi(entry ModelConfiguration) (Configuration, error) {
	files, err := piconfig.Build(piconfig.Request{
		Models: []piconfig.Model{{
			Route:               piconfig.Route{ProviderID: piconfig.ProviderID, ModelID: entry.ModelID},
			BaseURL:             entry.BaseURL,
			Protocol:            entry.Protocol,
			APIKeyEnvironment:   entry.APIKeyEnv,
			ContextWindowTokens: entry.ContextWindowTokens,
			MaxOutputTokens:     entry.MaxOutputTokens,
			Inputs:              slices.Clone(entry.InputModalities),
		}},
		Primary: piconfig.Route{ProviderID: piconfig.ProviderID, ModelID: entry.ModelID},
	})
	if err != nil {
		return Configuration{}, fmt.Errorf("build Pi configuration: %w", err)
	}
	return Configuration{Files: files}, nil
}

func configureDeepSeek(entry ModelConfiguration) (Configuration, error) {
	content, err := dshconfig.Build(piconfig.Model{
		Route: piconfig.Route{ModelID: entry.ModelID}, BaseURL: entry.BaseURL, Protocol: entry.Protocol,
		APIKeyEnvironment: entry.APIKeyEnv, ContextWindowTokens: entry.ContextWindowTokens, MaxOutputTokens: entry.MaxOutputTokens, Inputs: slices.Clone(entry.InputModalities),
	})
	if err != nil {
		return Configuration{}, err
	}
	return Configuration{Files: []File{{Path: dshconfig.PatchFile, Content: content}}}, nil
}

func configureQwen(entry ModelConfiguration) (Configuration, error) {
	content, err := qwenconfig.Build(piconfig.Model{
		Route: piconfig.Route{ProviderID: qwenconfig.SettingsFile, ModelID: entry.ModelID}, BaseURL: entry.BaseURL, Protocol: entry.Protocol,
		APIKeyEnvironment: entry.APIKeyEnv, ContextWindowTokens: entry.ContextWindowTokens, MaxOutputTokens: entry.MaxOutputTokens, Inputs: slices.Clone(entry.InputModalities),
	})
	if err != nil {
		return Configuration{}, err
	}
	return Configuration{Files: []File{{Path: qwenconfig.SettingsFile, Content: content}}}, nil
}
