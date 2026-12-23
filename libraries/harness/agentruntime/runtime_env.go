package agentruntime

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// RuntimeEnvOptions 描述为 5 类受管 Agent Runtime 构造环境变量时的模式与差异选项。
type RuntimeEnvOptions struct {
	ModelID                      string
	BaseURL                      string
	APIKey                       string
	APIKeyEnv                    string
	ProviderID                   string
	MaxOutputTokens              uint64
	PiExecutable                 string
	Sandbox                      bool
	IncludeNoBrowser             bool
	IncludeInitialAgentMode      bool
	AlwaysDisablePromptCaching   bool
	OnlySetAuthWhenAPIKeyPresent bool
	IncludePiExecutable          bool
}

// RuntimeEnvEntries 返回按稳定顺序构造的 KEY=VALUE 切片，供进程启动环境直接追加。
func RuntimeEnvEntries(runtimeID string, opts RuntimeEnvOptions) []string {
	envs := make(map[string]string, 10)
	ApplyRuntimeEnv(runtimeID, opts, envs)
	order := runtimeEnvKeyOrder(runtimeID, opts)
	entries := make([]string, 0, len(order))
	for _, key := range order {
		if value, ok := envs[key]; ok {
			entries = append(entries, key+"="+value)
		}
	}
	return entries
}

// ApplyRuntimeEnv 按统一 5-CLI 契约向 envs 写入各运行时所需的模型、网关与沙箱变量。
func ApplyRuntimeEnv(runtimeID string, opts RuntimeEnvOptions, envs map[string]string) {
	if envs == nil {
		return
	}
	if opts.IncludeNoBrowser {
		envs["NO_BROWSER"] = "1"
	}
	switch runtimeID {
	case "claude":
		applyClaudeEnv(opts, envs)
	case "codex":
		if opts.IncludeInitialAgentMode {
			envs["INITIAL_AGENT_MODE"] = "agent-full-access"
		}
	case "pi":
		applyPiEnv(opts, envs)
	case "deepseek", "qwen":
		if opts.APIKeyEnv != "" {
			envs[opts.APIKeyEnv] = opts.APIKey
		}
	}
}

func applyClaudeEnv(opts RuntimeEnvOptions, envs map[string]string) {
	if opts.Sandbox {
		envs["IS_SANDBOX"] = "1"
	}
	envs["ANTHROPIC_MODEL"] = opts.ModelID
	envs["ANTHROPIC_CUSTOM_MODEL_OPTION"] = opts.ModelID
	envs["ANTHROPIC_BASE_URL"] = opts.BaseURL
	envs["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] = "1"
	if opts.MaxOutputTokens > 0 {
		envs["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] = strconv.FormatUint(opts.MaxOutputTokens, 10)
	}
	isAnthropic := strings.EqualFold(strings.TrimSpace(opts.ProviderID), "anthropic")
	if opts.AlwaysDisablePromptCaching || !isAnthropic {
		envs["DISABLE_PROMPT_CACHING"] = "1"
	}
	if opts.OnlySetAuthWhenAPIKeyPresent && opts.APIKey == "" {
		return
	}
	if isAnthropic && !opts.Sandbox {
		envs["ANTHROPIC_API_KEY"] = opts.APIKey
		envs["ANTHROPIC_AUTH_TOKEN"] = ""
		return
	}
	envs["ANTHROPIC_API_KEY"] = ""
	envs["ANTHROPIC_AUTH_TOKEN"] = opts.APIKey
}

func applyPiEnv(opts RuntimeEnvOptions, envs map[string]string) {
	if opts.APIKeyEnv != "" {
		envs[opts.APIKeyEnv] = opts.APIKey
	}
	envs["FUSION_PI_CONFIG_SOURCE"] = "platform"
	if opts.IncludePiExecutable {
		exec := strings.TrimSpace(opts.PiExecutable)
		if exec == "" {
			exec = "pi"
		}
		envs["FUSION_PI_EXECUTABLE"] = exec
	}
	if opts.ModelID != "" {
		envs["FUSION_PI_MODEL"] = opts.ModelID
	}
}

func runtimeEnvKeyOrder(runtimeID string, opts RuntimeEnvOptions) []string {
	var keys []string
	if opts.IncludeNoBrowser {
		keys = append(keys, "NO_BROWSER")
	}
	switch runtimeID {
	case "claude":
		keys = append(keys,
			"IS_SANDBOX",
			"ANTHROPIC_MODEL",
			"ANTHROPIC_CUSTOM_MODEL_OPTION",
			"ANTHROPIC_BASE_URL",
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC",
			"CLAUDE_CODE_MAX_OUTPUT_TOKENS",
			"DISABLE_PROMPT_CACHING",
			"ANTHROPIC_API_KEY",
			"ANTHROPIC_AUTH_TOKEN",
		)
	case "codex":
		keys = append(keys, "INITIAL_AGENT_MODE")
	case "pi":
		keys = append(keys, opts.APIKeyEnv, "FUSION_PI_CONFIG_SOURCE", "FUSION_PI_EXECUTABLE", "FUSION_PI_MODEL")
	case "deepseek", "qwen":
		keys = append(keys, opts.APIKeyEnv)
	}
	return keys
}

// ClaudeSettingsJSON 生成 Claude Code settings.json 的标准非交互网关配置（含 apiKeyHelper 与禁用自动记忆/缓存策略）。
func ClaudeSettingsJSON(baseURL, modelID, apiKeyEnv string, maxOutputTokens uint64) ([]byte, error) {
	settings := struct {
		APIKeyHelper string            `json:"apiKeyHelper"`
		Environment  map[string]string `json:"env"`
	}{
		APIKeyHelper: fmt.Sprintf("printf %%s \"$%s\"", apiKeyEnv),
		Environment: map[string]string{
			"ANTHROPIC_BASE_URL":                       baseURL,
			"ANTHROPIC_MODEL":                          modelID,
			"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
			"CLAUDE_CODE_DISABLE_AUTO_MEMORY":          "1",
			"DISABLE_PROMPT_CACHING":                   "1",
		},
	}
	if maxOutputTokens > 0 {
		settings.Environment["CLAUDE_CODE_MAX_OUTPUT_TOKENS"] = strconv.FormatUint(maxOutputTokens, 10)
	}
	content, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(content, '\n'), nil
}

// ApprovalModeValue 返回指定运行时在 ACP 会话配置中对应的审批模式枚举值；无需设置时返回 false。
func ApprovalModeValue(runtimeID, actionMode string) (string, bool) {
	switch runtimeID {
	case "deepseek":
		return "", false
	case "codex":
		if actionMode == "automatic" {
			return "agent-full-access", true
		}
		return "read-only", true
	case "claude":
		if actionMode == "automatic" {
			return "bypassPermissions", true
		}
	}
	return "default", true
}
