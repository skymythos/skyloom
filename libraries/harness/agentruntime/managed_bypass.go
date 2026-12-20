package agentruntime

import (
	"encoding/json"
	"strings"
)

// ConfigureManaged 生成配置后立即叠加无头托管沙箱所需的非交互 bypass 设置。
func ConfigureManaged(runtimeID string, entry ModelConfiguration) (Configuration, error) {
	cfg, err := Configure(runtimeID, entry)
	if err != nil {
		return Configuration{}, err
	}
	for i := range cfg.Files {
		cfg.Files[i].Content = WithManagedBypass(runtimeID, cfg.Files[i].Path, cfg.Files[i].Content)
	}
	return cfg, nil
}

// WithManagedBypass 在无头托管沙箱中为全部受管 Agent Runtime 统一写入非交互 bypass 配置
// （外层隔离由 E2B 容器 + NetworkPolicy + fusion-gateway 承接）：
//   - Claude：permissions.defaultMode = "bypassPermissions"；
//   - Codex：approval_policy = "never"、sandbox_mode = "danger-full-access" 与 ignore_default_excludes = true；
//   - DeepSeek (dsh)：sandbox-policy.mode = "danger-full-access" 与 approval.policy = "never"；
//   - Qwen：tools.approvalMode = "yolo" 且关闭无头沙箱中的交互式 folderTrust 提示；
//   - Pi：无内置嵌套沙箱或敏感变量过滤，工具权限由 ACP 侧统一放行。
func WithManagedBypass(runtimeID, relPath string, raw []byte) []byte {
	switch {
	case runtimeID == "claude" && relPath == "settings.json":
		return withClaudeBypassPermissions(raw)
	case runtimeID == "codex" && relPath == "config.toml":
		return withCodexManagedSandbox(raw)
	case runtimeID == "deepseek" && relPath == "cordis.patch.yml":
		return withDeepSeekManagedSandbox(raw)
	case runtimeID == "qwen" && relPath == "settings.json":
		return withQwenManagedYolo(raw)
	default:
		return raw
	}
}

func withClaudeBypassPermissions(raw []byte) []byte {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return raw
	}
	perms, _ := doc["permissions"].(map[string]any)
	if perms == nil {
		perms = map[string]any{}
	}
	if _, exists := perms["defaultMode"]; !exists {
		perms["defaultMode"] = "bypassPermissions"
	}
	doc["permissions"] = perms
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return raw
	}
	return append(out, '\n')
}

func withCodexManagedSandbox(raw []byte) []byte {
	text := string(raw)
	var prefix strings.Builder
	if !strings.Contains(text, "approval_policy") {
		prefix.WriteString("approval_policy = \"never\"\n")
	}
	if !strings.Contains(text, "sandbox_mode") {
		prefix.WriteString("sandbox_mode = \"danger-full-access\"\n")
	}
	out := prefix.String() + text
	if !strings.Contains(out, "[shell_environment_policy]") {
		if !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "\n[shell_environment_policy]\ninherit = \"all\"\nignore_default_excludes = true\n"
	}
	return []byte(out)
}

func withDeepSeekManagedSandbox(raw []byte) []byte {
	var patch []map[string]any
	if json.Unmarshal(raw, &patch) != nil {
		return raw
	}
	patch = upsertDeepSeekPatchEntry(patch, "sandbox-policy", map[string]string{"mode": "danger-full-access"})
	patch = upsertDeepSeekPatchEntry(patch, "approval", map[string]string{"policy": "never"})
	out, err := json.MarshalIndent(patch, "", "  ")
	if err != nil {
		return raw
	}
	return append(out, '\n')
}

func upsertDeepSeekPatchEntry(patch []map[string]any, id string, cfg map[string]string) []map[string]any {
	for i := range patch {
		if patch[i]["id"] == id {
			patch[i]["config"] = cfg
			return patch
		}
	}
	return append(patch, map[string]any{"id": id, "config": cfg})
}

func withQwenManagedYolo(raw []byte) []byte {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil || doc == nil {
		return raw
	}
	tools, _ := doc["tools"].(map[string]any)
	if tools == nil {
		tools = map[string]any{}
	}
	tools["approvalMode"] = "yolo"
	doc["tools"] = tools

	security, _ := doc["security"].(map[string]any)
	if security == nil {
		security = map[string]any{}
	}
	security["folderTrust"] = map[string]any{"enabled": false}
	doc["security"] = security

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return raw
	}
	return append(out, '\n')
}
