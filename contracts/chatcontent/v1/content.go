// Package chatcontent defines the ordered body shared by persisted chat messages
// and message snapshots. Routing, authorship and permissions belong to the message.
package chatcontent

import "encoding/json"

const (
	TextPart       = "text"
	UIPart         = "ui"
	FusionUIFormat = "fusion.ui/1"
)

// Part 是正式消息正文的一部分；数组顺序就是用户阅读顺序。
// 例如 text("说明") → ui("call-1") → text("结论") 不得在客户端重新分组。
// ID、ToolCallID、Revision 由生产端赋值，Candidate 中自报的身份不参与绑定。
type Part struct {
	Type       string          `json:"type"`
	ID         string          `json:"id,omitempty"`
	Text       string          `json:"text,omitempty"`
	Format     string          `json:"format,omitempty"`
	Candidate  json.RawMessage `json:"candidate,omitempty"`
	ToolCallID string          `json:"toolCallId,omitempty"`
	Revision   uint64          `json:"revision,omitempty"`
}

// Artifact 是旧 whole-turn 工具结果向正式正文转换时的输入，不是展示位置。
type Artifact struct {
	ToolCallID string          `json:"toolCallId"`
	Candidate  json.RawMessage `json:"candidate"`
}

// Snapshot 是事件通道携带的正式消息快照。ContentRevision 是消息写入版本，
// 与 SSE 游标、工具版本及 UI 候选中自报的 revision 无关。
type Snapshot struct {
	ID              string     `json:"id"`
	Role            string     `json:"role"`
	Text            string     `json:"text"`
	Content         []Part     `json:"content"`
	ContentRevision uint64     `json:"contentRevision"`
	ContentRef      *Reference `json:"contentRef,omitempty"`
}

// Reference 指向持久化的完整消息快照；读取方必须核对摘要、消息身份与版本。
type Reference struct {
	ID           string `json:"id"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	PreviewBytes int    `json:"previewBytes"`
}

// MarshalJSON 区分尚未加载的正文与显式清空的空数组。
func (s Snapshot) MarshalJSON() ([]byte, error) {
	type wire struct {
		ID              string     `json:"id"`
		Role            string     `json:"role"`
		Text            string     `json:"text,omitempty"`
		Content         *[]Part    `json:"content,omitempty"`
		ContentRevision uint64     `json:"contentRevision"`
		ContentRef      *Reference `json:"contentRef,omitempty"`
	}
	var content *[]Part
	if s.Content != nil {
		content = &s.Content
	}
	return json.Marshal(wire{ID: s.ID, Role: s.Role, Text: s.Text, Content: content, ContentRevision: s.ContentRevision, ContentRef: s.ContentRef})
}
