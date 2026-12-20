package agentconversationv1

import (
	"encoding/json"

	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

// MarshalJSON 保留显式空正文；缺失 content 是旧合同，[] 则表示正文已清空。
func (m Message) MarshalJSON() ([]byte, error) {
	type messageJSON Message
	var content *[]chatcontentv1.Part
	if m.Content != nil {
		content = &m.Content
	}
	return json.Marshal(struct {
		messageJSON
		Content *[]chatcontentv1.Part `json:"content,omitempty"`
	}{messageJSON(m), content})
}

// MarshalJSON 保留已冻结回执中的显式空正文，避免 RPC 重放时恢复旧展示内容。
func (r DirectDispatchReceipt) MarshalJSON() ([]byte, error) {
	type receiptJSON DirectDispatchReceipt
	var content *[]chatcontentv1.Part
	if r.Content != nil {
		content = &r.Content
	}
	return json.Marshal(struct {
		receiptJSON
		Content *[]chatcontentv1.Part `json:"content,omitempty"`
	}{receiptJSON(r), content})
}
