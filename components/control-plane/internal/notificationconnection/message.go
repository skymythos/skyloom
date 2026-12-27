package notificationconnection

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

var ErrMessage = errors.New("notification message template cannot be rendered")

const messageTextLimit = 8000

func validMessage(c Connection) bool {
	if len(c.MessageTemplate) > 4096 || len(c.ReceiverID) > 200 || strings.ContainsAny(c.ReceiverID, "\x00\r\n\t ") {
		return false
	}
	if !slices.Contains([]string{"event", "slack_webhook", "slack_api", "lark_webhook", "lark_api", "dingtalk_webhook", "wecom_webhook"}, c.MessageFormat) {
		return false
	}
	if c.MessageFormat == "event" {
		return c.MessageTemplate == "" && c.ReceiverID == ""
	}
	if strings.HasSuffix(c.MessageFormat, "_api") != (c.ReceiverID != "") {
		return false
	}
	_, err := renderTemplate(c.MessageTemplate, func(path string) (string, error) {
		if !messageField(path) {
			return "", ErrMessage
		}
		return "", nil
	})
	return err == nil
}

func messageField(path string) bool {
	return slices.Contains([]string{"id", "type", "source", "subject", "status"}, path) || strings.HasPrefix(path, "data.") && fieldPath.MatchString(path)
}

// renderTemplate 只替换 {{字段路径}}，不执行循环、函数或代码；输出有独立字节上限。
func renderTemplate(pattern string, lookup func(string) (string, error)) (string, error) {
	var text strings.Builder
	for {
		literal, rest, found := strings.Cut(pattern, "{{")
		if strings.Contains(literal, "}}") {
			return "", ErrMessage
		}
		if text.Len()+len(literal) > messageTextLimit {
			return "", ErrMessage
		}
		text.WriteString(literal)
		if !found {
			return text.String(), nil
		}
		path, remaining, closed := strings.Cut(rest, "}}")
		if !closed {
			return "", ErrMessage
		}
		value, err := lookup(strings.TrimSpace(path))
		if err != nil || text.Len()+len(value) > messageTextLimit {
			return "", ErrMessage
		}
		text.WriteString(value)
		pattern = remaining
	}
}

func messageText(c Connection, event automation.Event) (string, error) {
	status := strings.TrimPrefix(event.Type, "cowork.run.")
	if c.MessageTemplate == "" {
		return defaultMessageText(status, event.Data)
	}
	values := map[string]any{"id": event.ID, "type": event.Type, "source": event.Source, "subject": event.Subject, "status": status, "data": event.Data}
	return renderTemplate(c.MessageTemplate, func(path string) (string, error) {
		if !messageField(path) {
			return "", ErrMessage
		}
		var value any = values
		for key := range strings.SplitSeq(path, ".") {
			object, ok := value.(map[string]any)
			if !ok {
				return "", ErrMessage
			}
			value, ok = object[key]
			if !ok {
				return "", ErrMessage
			}
		}
		return displayMessageValue(value)
	})
}

func defaultMessageText(status string, data map[string]any) (string, error) {
	var text strings.Builder
	text.WriteString("运行" + imgateway.RunStatusText(status))
	for _, key := range slices.Sorted(maps.Keys(data)) {
		value, err := displayMessageValue(data[key])
		if err != nil || text.Len()+len(key)+len(value)+3 > messageTextLimit {
			return "", ErrMessage
		}
		text.WriteString("\n" + key + ": " + value)
	}
	return text.String(), nil
}

func displayMessageValue(value any) (string, error) {
	if text, ok := value.(string); ok {
		return text, nil
	}
	raw, err := json.Marshal(value)
	return string(raw), err
}

// EncodeMessage 只接收已按通知导出规则裁剪的事件；一次入队固定消息，重试保持内容和 UUID。
func EncodeMessage(c Connection, event automation.Event, deliveryID string) ([]byte, error) {
	normalize(&c)
	if c.MessageFormat == "event" {
		return json.Marshal(event)
	}
	text, err := messageText(c, event)
	if err != nil || strings.TrimSpace(text) == "" {
		return nil, ErrMessage
	}
	var body any
	switch c.MessageFormat {
	case "slack_webhook", "slack_api":
		message := imgateway.SlackTextMessage(c.ReceiverID, text)
		message["mrkdwn"] = false
		body = message
	case "lark_webhook", "lark_api":
		content, contentErr := imgateway.LarkTextContent(text)
		if contentErr != nil {
			return nil, ErrMessage
		}
		message := map[string]any{"msg_type": "text", "content": json.RawMessage(content)}
		if c.MessageFormat == "lark_api" {
			message["content"], message["receive_id"], message["uuid"] = content, c.ReceiverID, imgateway.MessageUUID(deliveryID)
		}
		body = message
	case "dingtalk_webhook", "wecom_webhook":
		body = plainWebhookTextMessage{MsgType: "text", Text: plainWebhookTextBody{Content: text}}
	default:
		return nil, ErrMessage
	}
	raw, err := json.Marshal(body)
	if err != nil || len(raw) > (20<<10)-256 {
		return nil, ErrMessage
	}
	return raw, nil
}

type plainWebhookTextMessage struct {
	MsgType string               `json:"msgtype"`
	Text    plainWebhookTextBody `json:"text"`
}

type plainWebhookTextBody struct {
	Content string `json:"content"`
}
