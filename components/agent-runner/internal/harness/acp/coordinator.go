package acpharness

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/qwenconfig"
)

// prepareCoordinatorTools 收紧项目主会话的原生命令和文件写工具，不改变批准模式。
// Codex 0.147.0 的模型目录决定 shell/apply_patch 是否注册；每次启动均从
// 原目录重新派生，普通会话和后续恢复不会继承另一角色的工具配置。
func PrepareCoordinatorTools(home, runtimeID string, coordinator bool) error {
	if !coordinator {
		return nil
	}
	if runtimeID == "qwen" {
		return qwenconfig.WriteCoordinatorTools(filepath.Join(home, ".qwen"))
	}
	if runtimeID != "codex" {
		return nil
	}
	root, err := os.OpenRoot(filepath.Join(home, ".codex"))
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(CodexCatalogFile)
	if err != nil {
		return err
	}
	data, err = coordinatorModelCatalog(data)
	if err != nil {
		return err
	}
	if err = writeCatalogFile(root, CodexCatalogFile, data); err != nil {
		return err
	}
	startup, err := root.ReadFile("config.toml")
	if err != nil {
		return err
	}
	// UnifiedExec 默认功能会覆盖模型的 disabled shell_type；必须同时关闭执行功能。
	startup = append(startup, []byte("\nfeatures.shell_tool = false\nfeatures.unified_exec = false\nfeatures.multi_agent = false\n")...)
	return writeCatalogFile(root, "config.toml", startup)
}

func coordinatorModelCatalog(data []byte) ([]byte, error) {
	var catalog CodexModelCatalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, err
	}
	if len(catalog.Models) == 0 {
		return nil, errors.New("coordinator model catalog is empty")
	}
	for index, raw := range catalog.Models {
		var entry map[string]json.RawMessage
		if err := json.Unmarshal(raw, &entry); err != nil {
			return nil, err
		}
		if entry == nil {
			return nil, errors.New("coordinator model catalog entry is invalid")
		}
		entry["shell_type"] = json.RawMessage(`"disabled"`)
		entry["apply_patch_tool_type"] = json.RawMessage(`null`)
		entry["experimental_supported_tools"] = json.RawMessage(`[]`)
		encoded, err := json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		catalog.Models[index] = encoded
	}
	return json.Marshal(catalog)
}

func CoordinatorEnvironment(environment []string, runtimeID string, coordinator bool) ([]string, error) {
	flag := "0"
	if coordinator {
		flag = "1"
	}
	environment = append(environment, "FUSION_PROJECT_COORDINATOR="+flag)
	if !coordinator || runtimeID != "codex" {
		return environment, nil
	}
	for index, entry := range environment {
		if !strings.HasPrefix(entry, "CODEX_CONFIG=") {
			continue
		}
		var settings map[string]any
		if err := json.Unmarshal([]byte(strings.TrimPrefix(entry, "CODEX_CONFIG=")), &settings); err != nil {
			return nil, err
		}
		if settings == nil {
			return nil, errors.New("coordinator native configuration unavailable")
		}
		settings["features.shell_tool"], settings["features.unified_exec"] = false, false
		settings["features.multi_agent"] = false
		encoded, err := json.Marshal(settings)
		if err != nil {
			return nil, err
		}
		environment[index] = "CODEX_CONFIG=" + string(encoded)
		return environment, nil
	}
	return nil, errors.New("coordinator native configuration unavailable")
}

func CoordinatorSessionMeta(runtimeID string, coordinator bool) map[string]any {
	if !coordinator || runtimeID != "claude" {
		return nil
	}
	return map[string]any{"claudeCode": map[string]any{"options": map[string]any{
		"tools": []string{"Read", "Grep", "Glob"},
	}}}
}
