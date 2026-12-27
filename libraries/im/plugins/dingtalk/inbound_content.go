package dingtalk

import (
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

type pendingMediaRef struct {
	kind         string
	name         string
	downloadCode string
}

func (m botMessage) messageContent(chatType imgateway.ChatType) (rawText, text string, media []pendingMediaRef, unsupported bool) {
	switch m.MessageType {
	case "text":
		return m.Text.Content, strings.TrimSpace(m.Text.Content), nil, false
	case "audio":
		raw, txt, unsup := audioText(m.Content, chatType)
		return raw, txt, nil, unsup
	case "picture":
		return "", "", extractPictureMedia(m.Content), true
	case "file":
		return "", "", extractFileMedia(m.Content), true
	case "richText":
		return parseRichTextContent(m.Content)
	default:
		return "", "", nil, true
	}
}

func extractPictureMedia(content json.RawMessage) []pendingMediaRef {
	var pic struct {
		DownloadCode        string `json:"downloadCode"`
		PictureDownloadCode string `json:"pictureDownloadCode"`
	}
	if json.Unmarshal(content, &pic) != nil {
		return nil
	}
	code := strings.TrimSpace(pic.DownloadCode)
	if code == "" {
		code = strings.TrimSpace(pic.PictureDownloadCode)
	}
	if code == "" {
		return nil
	}
	return []pendingMediaRef{{kind: "image", name: "image", downloadCode: code}}
}

func extractFileMedia(content json.RawMessage) []pendingMediaRef {
	var f struct {
		DownloadCode string `json:"downloadCode"`
		FileName     string `json:"fileName"`
	}
	if json.Unmarshal(content, &f) != nil {
		return nil
	}
	code := strings.TrimSpace(f.DownloadCode)
	if code == "" {
		return nil
	}
	name := strings.TrimSpace(f.FileName)
	if name == "" {
		name = "attachment"
	}
	return []pendingMediaRef{{kind: "file", name: name, downloadCode: code}}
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

// parseRichTextContent 按顺序提取文本与 picture 项；存在未知项或混合保留命令时，
// 保持正文不可执行且不返回命令文本，避免图片+文本绕过命令边界。
func parseRichTextContent(content json.RawMessage) (rawText, text string, media []pendingMediaRef, unsupported bool) {
	var rich struct {
		Items []json.RawMessage `json:"richText"`
	}
	if json.Unmarshal(content, &rich) != nil {
		return "", "", nil, true
	}
	var body strings.Builder
	hasUnknown := false
	for _, item := range rich.Items {
		if part, ok := richTextPart(item); ok {
			body.WriteString(part)
			continue
		}
		if ref, ok := richTextPicture(item); ok {
			media = append(media, ref)
			continue
		}
		hasUnknown = true
	}
	raw := body.String()
	trimmed := strings.TrimSpace(raw)
	if hasUnknown {
		return raw, "", nil, true
	}
	if len(media) > 0 && looksLikeReservedCommand(trimmed) {
		return raw, "", media, true
	}
	if trimmed == "" && len(media) == 0 {
		return raw, "", nil, true
	}
	return raw, trimmed, media, trimmed == ""
}

func looksLikeReservedCommand(text string) bool {
	if strings.HasPrefix(text, "/sky-") {
		return true
	}
	return strings.HasPrefix(text, "@") && strings.Contains(text, "/sky-")
}

func richTextPicture(item json.RawMessage) (pendingMediaRef, bool) {
	var pic struct {
		Type         string `json:"type"`
		DownloadCode string `json:"downloadCode"`
	}
	if json.Unmarshal(item, &pic) != nil || pic.Type != "picture" {
		return pendingMediaRef{}, false
	}
	code := strings.TrimSpace(pic.DownloadCode)
	if code == "" {
		return pendingMediaRef{}, false
	}
	return pendingMediaRef{kind: "image", name: "image", downloadCode: code}, true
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
