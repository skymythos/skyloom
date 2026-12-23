package project

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// projectIDEUserBase 让用户设置和扩展以 Workspace 与项目根为身份跨运行代次复用。
// 首次升级优先复用最新的完整旧代目录；只有部分状态时保留最新可用目录。
// 不移动用户数据，当前代的 socket 和控制文件仍写入当前代目录。
func projectIDEUserBase(runtimeRoot, workspaceID, root string) (string, error) {
	digest := sha256.Sum256([]byte(workspaceID + "\x00" + filepath.Clean(root)))
	stable := filepath.Join(runtimeRoot, "p-"+hex.EncodeToString(digest[:12]))
	if info, err := os.Lstat(stable); err == nil {
		if !info.IsDir() {
			return "", errors.New("project IDE user state must be a directory")
		}
		return stable, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("inspect project IDE user state: %w", err)
	}

	entries, err := os.ReadDir(runtimeRoot)
	if err != nil {
		return "", fmt.Errorf("list legacy project IDE state: %w", err)
	}
	var selected string
	var selectedGeneration uint64
	var selectedComplete bool
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), "g") {
			continue
		}
		generationText, _, ok := strings.Cut(strings.TrimPrefix(entry.Name(), "g"), "-")
		if !ok {
			continue
		}
		generation, err := strconv.ParseUint(generationText, 10, 64)
		if err != nil || generation == 0 || entry.Name() != projectIDEKey(generation, workspaceID, root) {
			continue
		}
		candidate := filepath.Join(runtimeRoot, entry.Name())
		data, err := projectIDEStateDirectory(filepath.Join(candidate, "data"))
		if err != nil {
			return "", err
		}
		extensions, err := projectIDEStateDirectory(filepath.Join(candidate, "extensions"))
		if err != nil {
			return "", err
		}
		if !data && !extensions {
			continue
		}
		complete := data && extensions
		if selected == "" || (complete && !selectedComplete) || (complete == selectedComplete && generation > selectedGeneration) {
			selected, selectedGeneration, selectedComplete = candidate, generation, complete
		}
	}
	if selected != "" {
		return selected, nil
	}
	if err := os.Mkdir(stable, 0o750); err != nil {
		return "", fmt.Errorf("create project IDE user state: %w", err)
	}
	return stable, nil
}

func projectIDEStateDirectory(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect project IDE state %s: %w", path, err)
	}
	if !info.IsDir() {
		return false, fmt.Errorf("project IDE state must be a directory: %s", path)
	}
	return true, nil
}

func writeProjectIDESettings(root *os.Root) error {
	const settingsPath = "data/User/settings.json"
	settings := map[string]any{}
	raw, err := root.ReadFile(settingsPath)
	if err == nil {
		if json.Unmarshal(raw, &settings) != nil || settings == nil {
			return errors.New("invalid project IDE settings")
		}
		// FusionBot 是唯一 Agent 对话入口；即使用户调整其它 IDE 偏好，也持续关闭原生 AI UI。
		settings["chat.disableAIFeatures"] = true
	} else if errors.Is(err, os.ErrNotExist) {
		settings = map[string]any{
			"chat.disableAIFeatures":                       true,
			"extensions.autoCheckUpdates":                  false,
			"extensions.autoUpdate":                        false,
			"security.workspace.trust.enabled":             false,
			"telemetry.telemetryLevel":                     "off",
			"workbench.colorTheme":                         "Default Light Modern",
			"workbench.secondarySideBar.defaultVisibility": "hidden",
			"workbench.startupEditor":                      "none",
		}
	} else {
		return err
	}
	ensureIntegratedTerminalOrigin(settings)
	encoded, err := json.MarshalIndent(settings, "", "  ")
	if err != nil {
		return err
	}
	return writeProjectIDEFile(root, settingsPath, encoded, 0o640)
}

func ensureIntegratedTerminalOrigin(settings map[string]any) {
	env, ok := settings["terminal.integrated.env.linux"].(map[string]any)
	if !ok || env == nil {
		settings["terminal.integrated.env.linux"] = map[string]any{"FUSION_PROCESS_ORIGIN": "user"}
		return
	}
	if _, exists := env["FUSION_PROCESS_ORIGIN"]; !exists {
		env["FUSION_PROCESS_ORIGIN"] = "user"
	}
}
