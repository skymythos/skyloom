package gateway

import (
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// shortcut: Runtime 的旧 MCP SDK 只接受对象输出；全部 Runtime 升级后移除文本兼容转换。
func runtimeOutputTool(tool *mcp.Tool) (*mcp.Tool, error) {
	if tool == nil {
		return nil, ErrUpstream
	}
	if tool.OutputSchema == nil {
		return tool, nil
	}
	raw, err := json.Marshal(tool.OutputSchema)
	if err != nil {
		return nil, ErrUpstream
	}
	var schema map[string]any
	if json.Unmarshal(raw, &schema) == nil && schema["type"] == "object" {
		return tool, nil
	}
	copy := *tool
	copy.OutputSchema = nil
	return &copy, nil
}

func runtimeOutputResult(result *mcp.CallToolResult) (*mcp.CallToolResult, error) {
	if result == nil || result.StructuredContent == nil {
		return result, nil
	}
	raw, err := json.Marshal(result.StructuredContent)
	if err != nil {
		return nil, ErrUpstream
	}
	if len(raw) > 0 && raw[0] == '{' {
		return result, nil
	}
	copy := *result
	copy.StructuredContent = nil
	for _, content := range copy.Content {
		if text, ok := content.(*mcp.TextContent); ok && text.Text == string(raw) {
			return &copy, nil
		}
	}
	copy.Content = append(append([]mcp.Content{}, result.Content...), &mcp.TextContent{Text: string(raw)})
	return &copy, nil
}
