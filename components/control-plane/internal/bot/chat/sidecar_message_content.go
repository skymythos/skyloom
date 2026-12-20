package workspaceagent

import (
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

// sidecarRuntimeTranscript 将浏览器持有的临时正文投影为受限文字历史。
// UI-only 助手消息保留在浏览器正文，不作为空字符串发给文字运行时；用户空输入仍拒绝。
func sidecarRuntimeTranscript(messages []SidecarMessage) ([]SidecarMessage, error) {
	result := make([]SidecarMessage, 0, len(messages))
	total := 0
	for _, message := range messages {
		message.Role = strings.TrimSpace(message.Role)
		if !validContextRole(message.Role) {
			return nil, ErrInvalid
		}
		if message.Content != nil {
			message.Text = chatcontent.Text(message.Content)
		}
		message.Text = strings.TrimSpace(message.Text)
		if message.Text == "" && message.Role == "assistant" && message.Content != nil {
			continue
		}
		if message.Text == "" || len(message.Text) > 32<<10 {
			return nil, ErrInvalid
		}
		total += len(message.Text)
		if total > 256<<10 {
			return nil, ErrInvalid
		}
		result = append(result, SidecarMessage{Role: message.Role, Text: message.Text})
	}
	return result, nil
}
