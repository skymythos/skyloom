package acpbot

import "encoding/json"

// completeUIArtifact 保存显式只读 UI 结果，独立于展示摘要的结构和字节预算。
// 宿主身份仍取已授权事件；组件目录及树的有效性由展示端校验。
func completeUIArtifact(text string, secrets []string) json.RawMessage {
	if len(text) > toolDisplayLimit {
		return nil
	}
	var value map[string]json.RawMessage
	if json.Unmarshal([]byte(redact(text, secrets)), &value) != nil {
		return nil
	}
	var version string
	if json.Unmarshal(value["schemaVersion"], &version) != nil || version != "fusion.ui/1" {
		return nil
	}
	encoded, err := json.Marshal(value)
	if err != nil || len(encoded) > toolDisplayLimit {
		return nil
	}
	return encoded
}
