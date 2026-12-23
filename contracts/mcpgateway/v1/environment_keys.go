package mcpgateway

import (
	"encoding/json"
	"fmt"
	binding "github.com/SkyMythos-ai/fusion-harness/contracts/valuebinding/v1"
	"sort"
)

// EnvironmentKeyConflict 表示不同 MCP 资产声明了同一个完整变量键，不包含变量值。
type EnvironmentKeyConflict struct {
	Key      string   `json:"key"`
	AssetIDs []string `json:"assetIds"`
}

func (e *EnvironmentKeyConflict) Error() string {
	return fmt.Sprintf("MCP environment variable %s is declared by multiple assets", e.Key)
}

// MCPEnvironmentKeys 只读取结构化 envRef；固定值及旧模板引用不占用新变量命名空间。
func MCPEnvironmentKeys(content json.RawMessage) ([]string, error) {
	var document struct {
		MCPServers map[string]Source `json:"mcpServers"`
	}
	if err := json.Unmarshal(content, &document); err != nil {
		return nil, err
	}
	keys := map[string]bool{}
	for _, source := range document.MCPServers {
		collectMCPEnvironmentKeys(source.ParameterBindings, keys)
	}
	out := make([]string, 0, len(keys))
	for key := range keys {
		out = append(out, key)
	}
	sort.Strings(out)
	return out, nil
}
func collectMCPEnvironmentKeys(values *ParameterBindings, keys map[string]bool) {
	if values == nil {
		return
	}
	for _, part := range []map[string]binding.Value{values.Headers, values.Query, values.Env} {
		for _, value := range part {
			if value.Kind == "envRef" {
				keys[value.Key] = true
			}
		}
	}
	for _, value := range values.Args {
		if value.Kind == "envRef" {
			keys[value.Key] = true
		}
	}
}

// CheckEnvironmentKeyOwnership 允许同一 MCP 内共享变量，拒绝不同资产的完整键碰撞。
func CheckEnvironmentKeyOwnership(owners map[string]string, assetID string, keys []string) error {
	for _, key := range keys {
		if old, exists := owners[key]; exists && old != assetID {
			return &EnvironmentKeyConflict{Key: key, AssetIDs: []string{old, assetID}}
		}
		owners[key] = assetID
	}
	return nil
}
