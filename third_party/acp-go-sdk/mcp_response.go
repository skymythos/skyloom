package acp

import (
	"bytes"
	"encoding/json"
	"errors"
)

// UnstableMessageMcpResponse 表达 schema-v1.25.0 的 MCP 结果或错误载体。
// Result=nil 表示不存在，json.RawMessage("null") 表示合法的 JSON null 结果。
// 内层 JSON 原样保留，避免工具结果中的大整数和 MCP 错误扩展字段丢失。
// 发送时必须恰有一个结果；接收双方都有时按官方约定优先 result。
type UnstableMessageMcpResponse struct {
	Result json.RawMessage
	Error  json.RawMessage
	Meta   map[string]any
}

// MarshalJSON 校验单一结果后编码；空结果或两个分支同时存在均返回错误。
func (v UnstableMessageMcpResponse) MarshalJSON() ([]byte, error) {
	if err := v.Validate(); err != nil {
		return nil, err
	}
	object := map[string]any{}
	if v.Result != nil {
		object["result"] = v.Result
	} else {
		object["error"] = v.Error
	}
	if v.Meta != nil {
		object["_meta"] = v.Meta
	}
	return json.Marshal(object)
}

// UnmarshalJSON 拒绝缺失的结果、null 错误和非对象载体；无效 _meta 按 schema 忽略。
func (v *UnstableMessageMcpResponse) UnmarshalJSON(data []byte) error {
	object, err := decodeMCPObject(data)
	if err != nil {
		return err
	}
	next := UnstableMessageMcpResponse{}
	if result, ok := object["result"]; ok {
		next.Result = bytes.Clone(result)
	} else if failure, ok := object["error"]; ok {
		next.Error = bytes.Clone(failure)
	}
	_ = json.Unmarshal(object["_meta"], &next.Meta)
	if err := next.Validate(); err != nil {
		return err
	}
	*v = next
	return nil
}

// Validate 区分外层 ACP 失败与内层 MCP 错误；后者必须是含 code/message 的对象。
func (v *UnstableMessageMcpResponse) Validate() error {
	if (v.Result == nil) == (v.Error == nil) {
		return errors.New("MCP outcome requires exactly one of result or error")
	}
	if v.Result != nil {
		if !json.Valid(v.Result) {
			return errors.New("invalid MCP result JSON")
		}
		return nil
	}
	return validateMCPError(v.Error)
}

func validateMCPError(data []byte) error {
	object, err := decodeMCPObject(data)
	if err != nil {
		return err
	}
	var code int64
	var message string
	if raw, ok := object["code"]; !ok || bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, &code) != nil {
		return errors.New("MCP error requires an integer code")
	}
	if raw, ok := object["message"]; !ok || bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, &message) != nil {
		return errors.New("MCP error requires a string message")
	}
	return nil
}

func decodeMCPObject(data []byte) (map[string]json.RawMessage, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, err
	}
	if object == nil {
		return nil, errors.New("MCP carrier must be an object")
	}
	return object, nil
}
