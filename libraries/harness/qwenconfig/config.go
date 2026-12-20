// Package qwenconfig 将平台冻结的模型路由写入 Qwen Code 的受管非秘密配置。
package qwenconfig

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
)

const SettingsFile = "settings.json"

var environmentName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

var qwenAuthSuffixes = []string{"(openai)", "(openai-responses)", "(anthropic)", "(qwen-subscription)"}

var readOnlyCoreTools = []string{"read_file", "grep_search", "glob", "list_directory"}

// AuthType 将平台标准协议映射到 Qwen Code 的 security.auth.selectedType 值。
func AuthType(protocol string) (string, error) {
	switch protocol {
	case piconfig.ProtocolOpenAIChatCompletions:
		return "openai", nil
	case piconfig.ProtocolOpenAIResponses:
		return "openai-responses", nil
	case piconfig.ProtocolAnthropicMessages:
		return "anthropic", nil
	default:
		return "", errors.New("unsupported Qwen Code model protocol")
	}
}

// Build 返回受管 Qwen Code settings.json；只引用密钥变量名，不写入明文密钥。
func Build(model piconfig.Model) ([]byte, error) {
	authType, err := validateModel(model)
	if err != nil {
		return nil, err
	}
	provider := map[string]any{
		"id":      model.ModelID,
		"name":    model.ModelID,
		"baseUrl": model.BaseURL,
		"envKey":  model.APIKeyEnvironment,
	}
	if generation := buildGenerationConfig(model); len(generation) > 0 {
		provider["generationConfig"] = generation
	}
	settings := map[string]any{
		"security":       map[string]any{"auth": map[string]any{"selectedType": authType}},
		"model":          map[string]any{"name": model.ModelID},
		"telemetry":      map[string]any{"enabled": false},
		"memory":         disabledMemorySettings(),
		"tools":          map[string]any{"approvalMode": "default"},
		"modelProviders": map[string]any{authType: []any{provider}},
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func disabledMemorySettings() map[string]any {
	return map[string]any{
		"enableManagedAutoMemory": false,
		"enableManagedAutoDream":  false,
		"enableTeamMemory":        false,
		"enableTeamMemorySync":    false,
		"enableStructuredRecall":  false,
		"enableAutoSkill":         false,
		"autoSkillConfirm":        false,
	}
}

func buildGenerationConfig(model piconfig.Model) map[string]any {
	config := map[string]any{}
	if model.ContextWindowTokens > 0 {
		config["contextWindowSize"] = model.ContextWindowTokens
	}
	if model.MaxOutputTokens > 0 {
		config["maxTokens"] = model.MaxOutputTokens
	}
	return config
}

func validateModel(model piconfig.Model) (string, error) {
	if strings.TrimSpace(model.ModelID) != model.ModelID || model.ModelID == "" || strings.ContainsAny(model.ModelID, "\x00\r\n") {
		return "", errors.New("qwen code requires a valid model ID")
	}
	if !environmentName.MatchString(model.APIKeyEnvironment) || !validBaseURL(model.BaseURL) {
		return "", errors.New("qwen code requires a valid base URL and API key environment variable")
	}
	if err := validateModelInputsAndCapacities(model); err != nil {
		return "", err
	}
	return AuthType(model.Protocol)
}

func validateModelInputsAndCapacities(model piconfig.Model) error {
	if model.ContextWindowTokens > 1<<53-1 || model.MaxOutputTokens > 1<<53-1 {
		return errors.New("qwen code model token capacities exceed JSON integer range")
	}
	for _, input := range model.Inputs {
		if input != "text" && input != "image" {
			return errors.New("qwen code supports only text and image inputs")
		}
	}
	return nil
}

func validBaseURL(value string) bool {
	parsed, err := url.ParseRequestURI(value)
	return err == nil && (parsed.Scheme == "https" || parsed.Scheme == "http") && parsed.Host != "" && parsed.User == nil && parsed.RawQuery == "" && parsed.Fragment == ""
}

// Write 将 settings.json 原子写入隔离的 QWEN_HOME，并保留既有 mcpServers 配置。
func Write(home string, model piconfig.Model) error {
	content, err := Build(model)
	if err != nil {
		return err
	}
	root, err := openSafeHome(home)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	existing, readErr := readExistingSettings(root)
	if readErr != nil {
		return readErr
	}
	if existing != nil {
		content, err = MergePreservedMCP(existing, content)
		if err != nil {
			return err
		}
	}
	return writeAtomic(root, SettingsFile, content)
}

// WriteCoordinatorTools 在隔离的 QWEN_HOME 中收敛工具集为只读核心工具与受管 MCP。
func WriteCoordinatorTools(home string) error {
	root, err := openSafeHome(home)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	raw, err := readExistingSettings(root)
	if err != nil || raw == nil {
		return errors.New("qwen code settings unavailable for coordinator restriction")
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil || settings == nil {
		return errors.New("invalid Qwen Code settings for coordinator")
	}
	settings["tools"] = map[string]any{
		"approvalMode": "default",
		"core":         readOnlyCoreTools,
	}
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(root, SettingsFile, append(encoded, '\n'))
}

// MergePreservedMCP 将已有 settings.json 中的 mcpServers 合并到新生成的受管配置中。
func MergePreservedMCP(existing, generated []byte) ([]byte, error) {
	var prior map[string]json.RawMessage
	if err := json.Unmarshal(existing, &prior); err != nil {
		return nil, err
	}
	mcpServers, exists := prior["mcpServers"]
	if !exists || len(mcpServers) == 0 {
		return generated, nil
	}
	var parsedMCP map[string]json.RawMessage
	if err := json.Unmarshal(mcpServers, &parsedMCP); err != nil {
		return nil, err
	}
	var target map[string]json.RawMessage
	if err := json.Unmarshal(generated, &target); err != nil {
		return nil, err
	}
	target["mcpServers"] = mcpServers
	encoded, err := json.MarshalIndent(target, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

// SubscriptionModelValue 生成个人订阅会话下的 Qwen ACP 模型选项值。
func SubscriptionModelValue(modelID string) string {
	return modelID + "(qwen-subscription)"
}

// ModelValue 根据平台路由协议编码 Qwen ACP 模型选项值（与上游 formatAcpModelId 一致）。
func ModelValue(modelID, protocol string) string {
	authType, err := AuthType(protocol)
	if err != nil {
		return SubscriptionModelValue(modelID)
	}
	return modelID + "(" + authType + ")"
}

// ModelID 解码 Qwen Code 公开的 ACP 模型选项值并还原原生模型 ID。
func ModelID(value string) (string, bool) {
	for _, suffix := range qwenAuthSuffixes {
		if model, ok := strings.CutSuffix(value, suffix); ok {
			return model, model != "" && !strings.HasPrefix(model, "qwen-route:")
		}
	}
	return "", false
}

func openSafeHome(home string) (*os.Root, error) {
	if !filepath.IsAbs(home) {
		return nil, errors.New("qwen code home must be absolute")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe Qwen Code home")
	}
	return os.OpenRoot(home)
}

func readExistingSettings(root *os.Root) ([]byte, error) {
	info, err := root.Lstat(SettingsFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("qwen code settings target is not a regular file")
	}
	return root.ReadFile(SettingsFile)
}

func writeAtomic(root *os.Root, name string, content []byte) error {
	tempName := ".fusion-qwen-" + rand.Text()
	file, err := root.OpenFile(tempName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tempName) }()
	if _, writeErr := file.Write(content); writeErr != nil {
		_ = file.Close()
		return writeErr
	}
	if err := file.Close(); err != nil {
		return err
	}
	return root.Rename(tempName, name)
}
