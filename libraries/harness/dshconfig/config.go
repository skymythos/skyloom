// Package dshconfig 将平台冻结的模型路由写入官方 DeepSeek Harness 的非秘密配置。
package dshconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/piconfig"
)

const ProviderID = "fusion-development-gateway"
const PatchFile = "cordis.patch.yml"

// Build 返回 JSON 格式的 Cordis YAML patch；只引用密钥变量，不接收密钥内容。
// 路由、容量或变量名无效时失败。配置固定单一路由，禁止个人设置及官方账号覆盖平台选择。
func Build(model piconfig.Model) ([]byte, error) {
	model.ProviderID = ProviderID
	if err := validate(model); err != nil {
		return nil, err
	}
	api := model.Protocol
	if api == piconfig.ProtocolOpenAIChatCompletions {
		api = "openai-completions"
	}
	entry := modelEntry(model)
	provider := map[string]any{"api": api, "baseURL": model.BaseURL, "apiKeyEnv": model.APIKeyEnvironment, "models": []any{entry}}
	if level := piconfig.DefaultThinkingLevel(model); level != "" {
		provider["reasoning"] = level
	}
	selection := map[string]string{"provider": ProviderID, "model": model.ModelID}
	patch := []map[string]any{
		{"id": "acp", "config": selection},
		{"id": "agent-default-model", "config": selection},
		{"id": "llm-pi-ai", "config": map[string]any{"providers": map[string]any{ProviderID: provider}}},
		// 原生工具按次申请提权，由 Fusion 的当前审批模式处理 request_permission。
		{"id": "sandbox-policy", "config": map[string]string{"mode": "read-only"}},
		{"id": "approval", "config": map[string]string{"policy": "ask"}},
	}
	for _, id := range []string{"llm-deepseek", "llm-deepseek-account", "deepseek-account", "credentials", "authorization", "settings", "config-editor", "plugin-manager", "session-telemetry-otel"} {
		patch = append(patch, map[string]any{"id": id, "disabled": true})
	}
	return json.MarshalIndent(patch, "", "  ")
}

// modelEntry 将声明的模型能力与协议 effort 选项映射为 DSH 的模型目录格式。
func modelEntry(model piconfig.Model) map[string]any {
	native := piconfig.NativeModel(model)
	entry := map[string]any{"id": model.ModelID, "contextWindow": model.ContextWindowTokens, "maxTokens": model.MaxOutputTokens}
	if len(native.Input) > 0 {
		entry["input"] = native.Input
	}
	if native.Compat != nil {
		entry["compat"] = native.Compat
	}
	if native.Reasoning != nil && !*native.Reasoning {
		entry["reasoningEfforts"] = false
	} else if len(native.NativeThinkingLevels) > 0 {
		efforts := make(map[string]*string, len(native.NativeThinkingLevels))
		for _, level := range native.NativeThinkingLevels {
			efforts[level] = native.ThinkingLevelMap[level]
		}
		entry["reasoningEfforts"] = efforts
	}
	return entry
}

func validate(model piconfig.Model) error {
	if err := piconfig.ValidateModel(model); err != nil {
		return err
	}
	if strings.ContainsAny(model.ModelID, "\x00\r\n") || model.ContextWindowTokens == 0 || model.MaxOutputTokens == 0 || model.ContextWindowTokens > 1<<53-1 || model.MaxOutputTokens > 1<<53-1 {
		return errors.New("DeepSeek Harness requires a valid frozen gateway, model, credential variable and token capacities")
	}
	return nil
}

// Write 将 patch 写入隔离的 DSH_HOME；home 必须为绝对路径且不是符号链接。
// 已有会话目录保留，替换配置使用私有临时文件及原子 rename。
func Write(home string, model piconfig.Model) error {
	content, err := Build(model)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(home) {
		return errors.New("DeepSeek Harness home must be absolute")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(home)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("unsafe DeepSeek Harness home")
	}
	file, err := os.CreateTemp(home, ".fusion-dsh-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, writeErr := file.Write(content)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(home, PatchFile))
}

// ModelValue 生成 DSH 的不透明 ACP 模型选项值，provider 始终固定为平台路由。
func ModelValue(modelID string) string {
	value, _ := json.Marshal([2]string{ProviderID, modelID})
	return string(value)
}

// ModelID 只接纳属于平台路由的 ACP 模型选项，拒绝其他 provider 的同名模型。
func ModelID(value string) (string, bool) {
	var route []string
	if json.Unmarshal([]byte(value), &route) != nil || len(route) != 2 || route[0] != ProviderID || route[1] == "" {
		return "", false
	}
	return route[1], true
}
