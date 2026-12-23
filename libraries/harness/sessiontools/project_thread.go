package sessiontools

import (
	"encoding/json"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type projectThreadMessage struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	Text string `json:"text"`
}

type projectThreadTurn struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	FailureCode string `json:"failureCode,omitempty"`
}

// ProjectThreadDetail 在调用方核对 Thread 归属后构造有界输出，不暴露完整会话或执行凭据。
func ProjectThreadDetail(thread api.Thread, detail api.Detail) (json.RawMessage, error) {
	messages := make([]projectThreadMessage, 0, 12)
	for _, message := range detail.Messages[max(0, len(detail.Messages)-12):] {
		messages = append(messages, projectThreadMessage{ID: message.ID, Role: message.Role, Text: boundedProjectThreadMessage(message.Text)})
	}
	turns := make([]projectThreadTurn, 0, 12)
	for _, child := range detail.Turns[max(0, len(detail.Turns)-12):] {
		turns = append(turns, projectThreadTurn{ID: child.ID, Status: child.Status, FailureCode: child.FailureCode})
	}
	return json.Marshal(struct {
		Thread            api.Thread             `json:"thread"`
		Messages          []projectThreadMessage `json:"messages"`
		Turns             []projectThreadTurn    `json:"turns"`
		MessagesTruncated bool                   `json:"messagesTruncated"`
	}{thread, messages, turns, len(detail.Messages) > len(messages)})
}

func boundedProjectThreadMessage(text string) string {
	runes := []rune(text)
	if len(runes) > 2000 {
		return string(runes[:2000]) + "\n[消息已截断，完整记录请打开 Thread 会话]"
	}
	return text
}
