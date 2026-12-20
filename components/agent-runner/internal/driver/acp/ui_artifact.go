package acpdriver

import (
	"encoding/json"
	acpsdk "github.com/coder/acp-go-sdk"
)

// sessionUIArtifact 只从工具结果提取显式协议，正文授权仍由宿主会话负责。
func sessionUIArtifact(content []acpsdk.ToolCallContent, output any) json.RawMessage {
	candidates := []any{output}
	for _, item := range content {
		if item.Content != nil && item.Content.Content.Text != nil {
			candidates = append(candidates, item.Content.Content.Text.Text)
		}
	}
	for _, candidate := range candidates {
		var encoded []byte
		if text, ok := candidate.(string); ok {
			encoded = []byte(text)
		} else {
			encoded, _ = json.Marshal(candidate)
		}
		if len(encoded) > 64<<10 {
			continue
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(encoded, &envelope) != nil {
			continue
		}
		var version string
		if json.Unmarshal(envelope["schemaVersion"], &version) == nil && version == "fusion.ui/1" {
			return json.RawMessage(encoded)
		}
	}
	return nil
}
