package workspaceagent

import (
	"encoding/json"
	"strings"
)

const (
	chatMessageMaxBytes = 32 << 10
	// 页面编写会把已允许上传承载的完整草稿冻结进用户消息：Skill 上限 1 MiB，
	// 模板上限 2 MiB。这里为草稿、页面上下文与 JSON 转义保留独立余量，但不取消总量限制。
	assistantAuthoringMessageMaxBytes = 4 << 20
)

// assistantAuthoringMessage 只识别客户端冻结在尾部页面快照里的编写请求。
// 普通聊天正文即使包含相同文字也不获得额外预算，避免从文本关键字推断编写意图。
func assistantAuthoringMessage(text string) bool {
	index := strings.LastIndex(text, assistantPageContextStart)
	if index < 0 || !strings.HasSuffix(text, assistantPageContextEnd) {
		return false
	}
	var envelope struct {
		Authoring *struct {
			RequestID   string `json:"requestId"`
			Instruction string `json:"instruction"`
		} `json:"authoring"`
	}
	encoded := text[index+len(assistantPageContextStart) : len(text)-len(assistantPageContextEnd)]
	if json.Unmarshal([]byte(encoded), &envelope) != nil || envelope.Authoring == nil {
		return false
	}
	return strings.TrimSpace(envelope.Authoring.RequestID) != "" && strings.TrimSpace(envelope.Authoring.Instruction) != ""
}

// validChatMessageText 保持普通聊天 32 KiB 上限；只有 assistant_chat 的编写请求
// 可以使用独立预算；调用者必须从创建参数或已存会话核对会话类型。
func validChatMessageText(text string, authoringAllowed bool) bool {
	if len(text) <= chatMessageMaxBytes {
		return true
	}
	return authoringAllowed && assistantAuthoringMessage(text) && len(text) <= assistantAuthoringMessageMaxBytes
}
