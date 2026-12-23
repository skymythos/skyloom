package workspaceagent

import (
	"encoding/json"

	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

// MarshalJSON 保留正文缺失与明确清空的区别，兼容尚未升级的历史消息。
func (message Message) MarshalJSON() ([]byte, error) {
	type wire Message
	if message.Content == nil {
		return json.Marshal(wire(message))
	}
	return json.Marshal(struct {
		wire
		Content []contentv1.Part `json:"content"`
	}{wire(message), message.Content})
}

// withMessageContent 在唯一读取边界兼容旧助手历史。已存在的正式正文保持原序，
// 历史工具展示结果只从同一成功 turn 取回，不由客户端推测消息归属。
func withMessageContent(detail ConversationDetail) ConversationDetail {
	artifacts := make(map[string][]UIArtifact)
	for _, event := range detail.Events {
		if event.Type != EventTurnSucceeded {
			continue
		}
		var data struct {
			UIArtifacts []UIArtifact `json:"uiArtifacts"`
		}
		if json.Unmarshal(event.Data, &data) == nil {
			artifacts[event.TurnID] = data.UIArtifacts
		}
	}
	for i := range detail.Messages {
		message := &detail.Messages[i]
		if message.Content != nil {
			continue
		}
		var ui []UIArtifact
		if message.Role == "assistant" {
			ui = artifacts[message.TurnID]
		}
		message.Content = chatcontent.FromResult(message.Text, ui)
	}
	return detail
}

func cloneMessageContent(message Message) Message {
	message.Content = chatcontent.Clone(message.Content)
	return message
}

// contentJSON 保留 SQL NULL 与明确 [] 的区别，JSONB 参数不经过字符串拼接。
func contentJSON(message Message) ([]byte, error) {
	if message.Content == nil {
		return nil, nil
	}
	return json.Marshal(message.Content)
}

func validAssistantMessage(message *Message) bool {
	if message == nil || message.ID == "" || message.Role != "assistant" {
		return false
	}
	if message.Text == "" && len(message.Content) == 0 {
		return false
	}
	_, err := contentJSON(*message)
	return err == nil
}
