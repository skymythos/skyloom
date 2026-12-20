package dingtalk

import (
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func (m botMessage) messageText(chatType imgateway.ChatType) (rawText, text string, unsupported bool) {
	switch m.MessageType {
	case "text":
		return m.Text.Content, strings.TrimSpace(m.Text.Content), false
	case "audio":
		return audioText(m.Content, chatType)
	case "richText":
		rawText, complete := richTextBody(m.Content)
		if !complete {
			return rawText, "", true
		}
		return rawText, strings.TrimSpace(rawText), false
	default:
		return "", "", true
	}
}

// 钉钉只在人与机器人的单聊中给出语音识别结果。标记识别正文，避免识别出的
// "/sky-confirm abc" 被当成身份绑定命令。缺失识别结果时保留不支持的状态。
func audioText(content json.RawMessage, chatType imgateway.ChatType) (string, string, bool) {
	var audio struct {
		Recognition string `json:"recognition"`
	}
	if chatType != imgateway.ChatTypeDirect || json.Unmarshal(content, &audio) != nil {
		return "", "", true
	}
	text := strings.TrimSpace(audio.Recognition)
	if text == "" {
		return "", "", true
	}
	return audio.Recognition, "[语音转写] " + text, false
}

// richTextBody 按回调顺序拼接可读项。图片、下载码或未知项让正文保持不完整，
// 例如 ["看", 图片, "这里"] 返回原文片段“看这里”和不完整状态，无法发起执行。
func richTextBody(content json.RawMessage) (string, bool) {
	var rich struct {
		Items []json.RawMessage `json:"richText"`
	}
	if json.Unmarshal(content, &rich) != nil {
		return "", false
	}
	var body strings.Builder
	complete := true
	for _, item := range rich.Items {
		text, ok := richTextPart(item)
		if !ok {
			complete = false
			continue
		}
		body.WriteString(text)
	}
	text := body.String()
	return text, complete && strings.TrimSpace(text) != ""
}

func richTextPart(item json.RawMessage) (string, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(item, &fields) != nil {
		return "", false
	}
	var text *string
	if json.Unmarshal(fields["text"], &text) != nil || text == nil {
		return "", false
	}
	if len(fields) == 1 {
		return *text, true
	}
	var kind string
	if len(fields) == 2 && json.Unmarshal(fields["type"], &kind) == nil && kind == "text" {
		return *text, true
	}
	return "", false
}
