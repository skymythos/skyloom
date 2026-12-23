package agentruntime

import (
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/qwenconfig"
	"github.com/pelletier/go-toml/v2"
)

// PreservesConfiguration 标识重新物化时需保留用户 MCP 配置的原生文件。
func PreservesConfiguration(runtimeID, path string) bool {
	return runtimeID == "codex" && path == "config.toml" || runtimeID == "qwen" && path == qwenconfig.SettingsFile
}

// PreservedConfiguration 读取 Codex 原生 MCP 段；损坏配置失败，不能静默清除用户配置。
func PreservedConfiguration(content []byte) ([]byte, error) {
	var parsed map[string]any
	if err := toml.Unmarshal(content, &parsed); err != nil {
		return nil, err
	}
	servers, exists := parsed["mcp_servers"]
	if !exists {
		return nil, nil
	}
	encoded, err := toml.Marshal(map[string]any{"mcp_servers": servers})
	if err != nil {
		return nil, err
	}
	return append([]byte("\n"), encoded...), nil
}

// MergePreservedConfiguration 将已有原生文件中的用户/已安装 MCP 段并入新生成配置。
func MergePreservedConfiguration(runtimeID, path string, existing, generated []byte) ([]byte, error) {
	if runtimeID == "qwen" && path == qwenconfig.SettingsFile {
		return qwenconfig.MergePreservedMCP(existing, generated)
	}
	suffix, err := PreservedConfiguration(existing)
	if err != nil {
		return nil, err
	}
	if len(suffix) > 0 {
		return append(append([]byte(nil), generated...), suffix...), nil
	}
	return generated, nil
}
