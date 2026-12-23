package automation

import (
	"errors"
	executionrun "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
)

// ToolContent 和 ToolCall 复用 Runner 的调用身份，Automation 仅提供查询页与采集版本。
type ToolContent = executionrun.ToolContent
type ToolCall = executionrun.ToolCall
type ToolSyncPage = executionrun.ToolSyncPage

// ToolCallPage 的游标固定在首次入库顺序；调用完成时不改变列表位置。
type ToolCallPage struct {
	Items          []ToolCall `json:"items"`
	NextCursor     string     `json:"nextCursor,omitempty"`
	Availability   string     `json:"availability"`
	ContentAllowed bool       `json:"contentAllowed"`
}

// ToolTraceVersion 标记 Worker 支持增量工具记录，零值表示历史版本未采集。
const ToolTraceVersion = 1
const ToolSyncLimit = executionrun.ToolSyncLimit

// ErrToolRecording 表示调用记录未能持久化；不得因节点重试策略继续产生未记录的副作用。
var ErrToolRecording = errors.New("tool trace could not be durably recorded")
