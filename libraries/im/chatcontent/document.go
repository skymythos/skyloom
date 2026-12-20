package chatcontent

import (
	"bytes"
	"encoding/json"

	content "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

type uiDocument struct {
	SchemaVersion  string          `json:"schemaVersion"`
	CatalogVersion string          `json:"catalogVersion"`
	Spec           json.RawMessage `json:"spec"`
	Summary        string          `json:"summary,omitempty"`
}

// Document 只接收显式 UI 结果，校验传输边界并去掉模型自报的身份字段。
// 组件及 props 的白名单仍由协议对应的渲染器校验；这里不复制前端目录。
// 普通 JSON/Markdown 不会被猜成 UI，未知协议和超过 64 KiB 的文档返回 false。
func Document(raw json.RawMessage) (json.RawMessage, bool) {
	var envelope uiDocument
	if len(raw) == 0 || len(raw) > MaxUIBytes || json.Unmarshal(raw, &envelope) != nil {
		return nil, false
	}
	if envelope.SchemaVersion != content.FusionUIFormat || envelope.CatalogVersion != "fusion.console/1" || len(envelope.Summary) > 4096 {
		return nil, false
	}
	if !validRootSpec(envelope.Spec) {
		return nil, false
	}
	result, err := json.Marshal(envelope)
	return result, err == nil && len(result) <= MaxUIBytes
}

func validRootSpec(raw json.RawMessage) bool {
	var spec map[string]json.RawMessage
	if json.Unmarshal(raw, &spec) != nil || len(spec) != 1 {
		return false
	}
	root := bytes.TrimSpace(spec["root"])
	return len(root) > 0 && !bytes.Equal(root, []byte("null"))
}
