package gateway

import (
	"encoding/json"
	"regexp"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var toolName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

// validateTools 在 SDK AddTool 之前拒绝不完整声明，避免上游坏 Schema 引起 panic 断连。
// 工具数量与编码体积也设总预算，OpenAPI 共享模型不能无限放大目录。
func validateTools(tools []*mcp.Tool) error {
	if len(tools) > 1000 {
		return ErrUpstream
	}
	seen := map[string]bool{}
	size := 0
	for _, tool := range tools {
		if !validTool(tool) {
			return ErrUpstream
		}
		if seen[tool.Name] {
			return ErrUpstream
		}
		seen[tool.Name] = true
		raw, err := json.Marshal(tool)
		if err != nil {
			return ErrUpstream
		}
		size += len(raw)
		if size > 2<<20 {
			return ErrUpstream
		}
	}
	return nil
}

func validTool(tool *mcp.Tool) bool {
	if tool == nil || !toolName.MatchString(tool.Name) || tool.InputSchema == nil {
		return false
	}
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		return false
	}
	var schema map[string]any
	if json.Unmarshal(raw, &schema) != nil {
		return false
	}
	return schema["type"] == "object"
}

// addTool 把 SDK 的声明 panic 转成上游失败；不可信扩展字段不能中断 HTTP 响应。
// SDK 还会检查 x-mcp-header 等扩展，Gateway 不复制其内部校验规则。
func addTool(server *mcp.Server, tool *mcp.Tool, handler mcp.ToolHandler) (err error) {
	defer func() {
		if recover() != nil {
			err = ErrUpstream
		}
	}()
	server.AddTool(tool, handler)
	return nil
}
