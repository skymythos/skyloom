package load

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ApplyMCPOverlay 只从固定官方快照更新 MCP-over-ACP，稳定协议继续使用原快照。
// 输入 schema 目录和原实验定义；输出原地替换的 MCP 定义与方法映射。
// 例如旧 connectionId 请求被移除，新请求使用 serverId/requestId；缺失引用返回错误。
func ApplyMCPOverlay(schemaDir string, meta *Meta, schema *Schema) error {
	dir := filepath.Join(schemaDir, "experimental")
	official, found, err := ReadSchemaUnstable(dir)
	if err != nil || !found {
		return err
	}
	officialMeta, found, err := ReadMetaUnstable(dir)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("experimental MCP schema requires matching metadata")
	}
	selected, err := selectMCPDefinitions(official)
	if err != nil {
		return err
	}
	for name, def := range schema.Defs {
		if strings.HasPrefix(def.XMethod, "mcp/") {
			delete(schema.Defs, name)
		}
	}
	for name, def := range selected {
		schema.Defs[name] = def
	}
	replaceMCPMethods(meta.AgentMethods, officialMeta.AgentMethods)
	replaceMCPMethods(meta.ClientMethods, officialMeta.ClientMethods)
	return nil
}

func selectMCPDefinitions(schema *Schema) (map[string]*Definition, error) {
	queue := []string{"McpCapabilities", "McpServer"}
	for name, def := range schema.Defs {
		if strings.HasPrefix(def.XMethod, "mcp/") {
			queue = append(queue, name)
		}
	}
	selected := make(map[string]*Definition)
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if selected[name] != nil {
			continue
		}
		def := schema.Defs[name]
		if def == nil {
			return nil, fmt.Errorf("official MCP schema missing %q", name)
		}
		selected[name] = deepCopyDefinition(def)
		for ref := range collectDefinitionRefs(def) {
			queue = append(queue, ref)
		}
	}
	return selected, nil
}

func replaceMCPMethods(target, source map[string]string) {
	for key, wire := range target {
		if strings.HasPrefix(wire, "mcp/") {
			delete(target, key)
		}
	}
	for key, wire := range source {
		if strings.HasPrefix(wire, "mcp/") {
			target[key] = wire
		}
	}
}
