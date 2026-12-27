package notificationconnection

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestDingTalkAndWeComWebhookEncodingAndAuth(t *testing.T) {
	t.Parallel()
	ev := automation.Event{ID: "e1", Type: "cowork.run.succeeded", Source: "cowork", Data: map[string]any{"conclusion": "done"}}
	for _, tc := range []struct {
		format, auth, wantResp string
	}{
		{"dingtalk_webhook", "dingtalk_signature", "dingtalk"},
		{"dingtalk_webhook", "none", "dingtalk"},
		{"wecom_webhook", "none", "wecom"},
	} {
		c := Connection{MessageFormat: tc.format, AuthType: tc.auth, MessageTemplate: "完成：{{data.conclusion}}"}
		normalize(&c)
		if c.ResponseType != tc.wantResp || !validMessage(c) {
			t.Fatalf("%s: response=%s valid=%v", tc.format, c.ResponseType, validMessage(c))
		}
		raw, err := EncodeMessage(c, ev, "d1")
		if err != nil || !strings.Contains(string(raw), `"msgtype":"text"`) || !strings.Contains(string(raw), `"完成：done"`) {
			t.Fatalf("%s: raw=%s err=%v", tc.format, raw, err)
		}
	}
}

func TestNativeMessageTemplates(t *testing.T) {
	event := automation.Event{ID: "evt", Type: "cowork.run.succeeded", Data: map[string]any{"result": "a quote: \"\n正文"}}
	for _, format := range []string{"slack_webhook", "slack_api", "lark_webhook", "lark_api"} {
		t.Run(format, func(t *testing.T) {
			c := Connection{MessageFormat: format, MessageTemplate: "{{status}}: {{data.result}}"}
			if strings.HasSuffix(format, "_api") {
				c.ReceiverID = "channel-1"
			}
			if !validMessage(c) {
				t.Fatal("valid native template rejected")
			}
			raw, err := EncodeMessage(c, event, "delivery-1")
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err = json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			want := "succeeded: a quote: \"\n正文"
			switch format {
			case "slack_webhook", "slack_api":
				if body["text"] != want || body["mrkdwn"] != false {
					t.Fatal("Slack text was altered or interpreted as markdown")
				}
				if format == "slack_api" && body["channel"] != "channel-1" {
					t.Fatal("Slack recipient lost")
				}
			case "lark_webhook":
				if body["msg_type"] != "text" || body["content"].(map[string]any)["text"] != want {
					t.Fatal("invalid Lark webhook body")
				}
			case "lark_api":
				var content map[string]string
				if json.Unmarshal([]byte(body["content"].(string)), &content) != nil || content["text"] != want || body["receive_id"] != "channel-1" || len(body["uuid"].(string)) != 32 {
					t.Fatal("invalid Lark API body")
				}
				again, err := EncodeMessage(c, event, "delivery-1")
				if err != nil || string(again) != string(raw) {
					t.Fatal("retry changed the native message")
				}
			}
			c.MessageTemplate = ""
			if raw, err = EncodeMessage(c, event, "delivery-1"); err != nil || !strings.Contains(string(raw), "运行已完成") {
				t.Fatal("default native template failed", err)
			}
		})
	}
}

func TestMessageTemplatesFailClosedOnMissingOrOversizedFields(t *testing.T) {
	for _, pattern := range []string{"{{data.private}}", "{{data.result.missing}}", "{{unknown}}", "{{range .data}}", "{{data.result", "{{}}"} {
		c := Connection{MessageFormat: "slack_webhook", MessageTemplate: pattern}
		_, err := EncodeMessage(c, automation.Event{Data: map[string]any{"result": "public"}}, "d")
		if !errors.Is(err, ErrMessage) {
			t.Fatalf("template %q did not fail closed: %v", pattern, err)
		}
	}
	for _, value := range []string{strings.Repeat("x", messageTextLimit+1), strings.Repeat("\x01", 7000)} {
		_, err := EncodeMessage(Connection{MessageFormat: "lark_webhook", MessageTemplate: "{{data.result}}"}, automation.Event{Data: map[string]any{"result": value}}, "d")
		if !errors.Is(err, ErrMessage) {
			t.Fatal("oversized native payload accepted", err)
		}
	}
	for _, c := range []Connection{{MessageFormat: "event", MessageTemplate: "{{status}}"}, {MessageFormat: "unknown"}, {MessageFormat: "slack_api"}, {MessageFormat: "lark_webhook", ReceiverID: "unexpected"}, {MessageFormat: "lark_api", ReceiverID: "bad recipient"}, {MessageFormat: "slack_webhook", MessageTemplate: strings.Repeat("x", 4097)}} {
		if validMessage(c) {
			t.Fatal("invalid native configuration accepted")
		}
	}
}
