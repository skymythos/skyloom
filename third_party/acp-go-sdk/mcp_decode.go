package acp

import "encoding/json"

// UnmarshalJSON 只对 schema 标记容错的 _meta 使用默认值；错误的 params 仍拒绝。
func (v *UnstableMessageMcpRequest) UnmarshalJSON(data []byte) error {
	type alias UnstableMessageMcpRequest
	var next alias
	if err := decodeMCPEnvelope(data, &next); err != nil {
		return err
	}
	*v = UnstableMessageMcpRequest(next)
	return nil
}

// UnmarshalJSON 解码 provider 发回的通知，保留 serverId/requestId 关联。
func (v *UnstableMessageMcpNotification) UnmarshalJSON(data []byte) error {
	type alias UnstableMessageMcpNotification
	var next alias
	if err := decodeMCPEnvelope(data, &next); err != nil {
		return err
	}
	*v = UnstableMessageMcpNotification(next)
	return nil
}

func decodeMCPEnvelope(data []byte, target any) error {
	object, err := decodeMCPObject(data)
	if err != nil {
		return err
	}
	var meta map[string]any
	if json.Unmarshal(object["_meta"], &meta) != nil {
		delete(object, "_meta")
	}
	cleaned, err := json.Marshal(object)
	if err != nil {
		return err
	}
	return json.Unmarshal(cleaned, target)
}
