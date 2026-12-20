package imgateway

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

// SlackTextMessage 复用 IM 的纯文本发送参数；channel 为空时用于 Incoming Webhook。
func SlackTextMessage(channel, text string) map[string]any {
	body := map[string]any{"text": text, "unfurl_links": false, "unfurl_media": false, "parse": "none"}
	if channel != "" {
		body["channel"] = channel
	}
	return body
}

// LarkTextContent 生成飞书消息 API 和 Webhook 共用的 text 内容。
func LarkTextContent(text string) (string, error) {
	raw, err := json.Marshal(map[string]string{"text": text})
	return string(raw), err
}

// MessageUUID 对同一投递生成稳定的飞书去重键，长度为 32 字符。
func MessageUUID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:16])
}

// RunStatusText 是原生 IM 通知共用的运行终态文案。
func RunStatusText(status string) string {
	switch status {
	case "succeeded", "completed":
		return "已完成"
	case "canceled", "cancelled":
		return "已取消"
	case "failed":
		return "执行失败"
	default:
		return "已结束"
	}
}
