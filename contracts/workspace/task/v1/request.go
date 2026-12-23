package taskworkspace

import (
	"encoding/json"
)

// Request 只命名逻辑区域，物理目录与调用者身份由服务端解析。
type Request struct {
	Target    Scope           `json:"target"`
	Area      string          `json:"area"`
	Operation string          `json:"operation"`
	Payload   json.RawMessage `json:"payload"`
}

type Response struct {
	Target  Scope           `json:"target"`
	Area    string          `json:"area"`
	Payload json.RawMessage `json:"payload"`
}

// Valid 拒绝未知动作；每个动作的正文由文件引擎继续严格解析。
func (r Request) Valid() bool {
	var payload map[string]json.RawMessage
	if json.Unmarshal(r.Payload, &payload) != nil || payload == nil {
		return false
	}
	if !validArea(r.Area) {
		return false
	}
	if r.Operation == "resolve" {
		return len(payload) == 0 && r.Target.WorkspaceID != "" && r.Target.TaskID != "" && r.Target.WorkNodeID != ""
	}
	if !r.Target.Valid() {
		return false
	}
	switch r.Operation {
	case "list", "read", "control", "acquire", "renew", "release", "edit", "status", "reconcile", "changes", "diff", "close_ide":
		return true
	}
	return false
}

func validArea(area string) bool {
	switch area {
	case "inputs", "code", "artifacts":
		return true
	}
	return false
}
