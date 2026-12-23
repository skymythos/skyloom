package agentconversationv1

import "time"

// InstructionSnapshot 在接受 Turn 时冻结配置来源；无快照表示旧执行未知，不能用当前设置补写。
// Sources 中的正文仅供会话所有者和本轮执行读取，不能进入通用遥测或共享缓存。
type InstructionSnapshot struct {
	CapturedAt time.Time           `json:"capturedAt"`
	Sources    []InstructionSource `json:"sources"`
}

// PlatformAssistantEmployeeID 标识无需员工目录记录的内置平台助手。
const PlatformAssistantEmployeeID = "builtin-platform-assistant"

// PlatformAssistantAssignment 只接受唯一且启用的指定版本内置员工身份。
func PlatformAssistantAssignment(snapshot *InstructionSnapshot) (InstructionSource, bool) {
	if snapshot == nil {
		return InstructionSource{}, false
	}
	var assignment InstructionSource
	count := 0
	for _, source := range snapshot.Sources {
		if source.Kind != "employee_assignment" {
			continue
		}
		count++
		assignment = source
	}
	return assignment, count == 1 && assignment.Enabled && assignment.ID == PlatformAssistantEmployeeID && assignment.Version == "1"
}

// InstructionSource 保留配置版本和实际生效状态；Skill 文件来自精确发布包，按需读取而非全文注入。
type InstructionSource struct {
	Kind    string            `json:"kind"`
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Version string            `json:"version"`
	Content string            `json:"content"`
	Enabled bool              `json:"enabled"`
	Digest  string            `json:"digest,omitempty"`
	Files   []InstructionFile `json:"files,omitempty"`
}

type InstructionFile struct {
	Path       string `json:"path"`
	Content    []byte `json:"content"`
	Executable bool   `json:"executable,omitempty"`
}
