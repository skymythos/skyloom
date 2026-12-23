package dingtalk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 语音转写是普通私聊输入，文本出现保留命令时也不进入绑定或工作选择。
func TestAudioTranscriptionRoutesAsDirectText(t *testing.T) {
	for _, recognition := range []string{" 请总结昨天的讨论。 ", "/sky-setup token 1", "/sky-confirm code"} {
		t.Run(recognition, func(t *testing.T) {
			var event imgateway.InboundEvent
			setup := &setupHandler{}
			cfg := contentCallbackConfig(&event)
			cfg.RoleSetup = setup
			adapter, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			content, err := json.Marshal(map[string]string{"recognition": recognition, "downloadCode": "voice-secret"})
			if err != nil {
				t.Fatal(err)
			}
			callback := contentCallback(t, "1", "audio", string(content), false)
			if err := adapter.handleCallback(t.Context(), callback); err != nil {
				t.Fatal(err)
			}
			if !setup.action.Role.IsZero() || event.UnsupportedContent || event.Text != "[语音转写] "+strings.TrimSpace(recognition) || event.RawText != recognition || event.ChatType != imgateway.ChatTypeDirect || event.ExternalChatID != "staff" {
				t.Fatalf("setup=%+v event=%+v", setup.action, event)
			}
			if strings.Contains(string(event.Payload), "voice-secret") || strings.Contains(string(event.Payload), "downloadCode") {
				t.Fatal("voice download credential in normalized payload")
			}
		})
	}
}

func TestUnsupportedVoiceCallbackShapes(t *testing.T) {
	for _, tc := range []struct{ chat, content string }{
		{"1", `{"downloadCode":"media-secret"}`},
		{"1", `{"recognition":" "}`},
		{"1", `{"recognition":123}`},
		{"2", `{"recognition":"group transcription"}`},
	} {
		t.Run(tc.chat+tc.content, func(t *testing.T) {
			event := handleContentCallback(t, contentCallback(t, tc.chat, "audio", tc.content, true))
			if !event.UnsupportedContent || event.RawText != "" || event.Text != "" {
				t.Fatalf("unsupported audio was treated as text: %+v", event)
			}
		})
	}
}

func TestRichTextPreservesOrderAndMention(t *testing.T) {
	const body = `{"richText":[{"text":" 比较"},{"text":"甲和","type":"text"},{"text":"乙\n给出结论。 "}]}`
	for _, mentioned := range []bool{true, false} {
		event := handleContentCallback(t, contentCallback(t, "2", "richText", body, mentioned))
		if event.Text != "比较甲和乙\n给出结论。" || event.RawText != " 比较甲和乙\n给出结论。 " || event.UnsupportedContent || event.MentionedBot != mentioned || event.GroupCoverage != imgateway.CoverageMentionsOnly || event.ExternalChatID != "conversation" {
			t.Fatalf("rich text event=%+v", event)
		}
	}
}

// 混合消息只保留已识别片段和不支持标记，绝不触发富文本里出现的文本命令。
func TestRichTextKeepsUnsupportedMediaOutOfCommandsAndPayload(t *testing.T) {
	const body = `{"richText":[{"text":"/sky-setup "},{"type":"picture","downloadCode":"picture-secret"},{"text":"token 1"}]}`
	event := handleContentCallback(t, contentCallback(t, "2", "richText", body, true))
	if !event.UnsupportedContent || event.Text != "" || event.RawText != "/sky-setup token 1" || !event.MentionedBot {
		t.Fatalf("mixed rich text event=%+v", event)
	}
	if strings.Contains(string(event.Payload), "picture-secret") || strings.Contains(string(event.Payload), "downloadCode") {
		t.Fatal("picture download credential in normalized payload")
	}
}

func TestRichTextRejectsEmptyAndUnknownParts(t *testing.T) {
	for _, body := range []string{
		`{"richText":[]}`, `{"richText":[{"text":null}]}`, `{"richText":[null]}`, `{"richText":[7]}`,
		`{"richText":[{"text":"caption","pictureDownloadCode":"token"}]}`,
		`{"richText":[{"text":"caption","type":"unknown"}]}`,
		`{"richText":{"text":"wrong shape"}}`,
	} {
		t.Run(body, func(t *testing.T) {
			event := handleContentCallback(t, contentCallback(t, "1", "richText", body, false))
			if !event.UnsupportedContent || event.Text != "" {
				t.Fatalf("unexpected text for unsupported shape: %+v", event)
			}
		})
	}
}

func contentCallback(t *testing.T, chat, messageType, content string, mentioned bool) streamMessage {
	t.Helper()
	var message botMessage
	if err := json.Unmarshal([]byte(sampleCallback(chat).Data), &message); err != nil {
		t.Fatal(err)
	}
	message.MessageType, message.Content, message.IsInAtList = messageType, json.RawMessage(content), mentioned
	message.Text.Content = ""
	raw, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return streamMessage{Data: string(raw)}
}

func handleContentCallback(t *testing.T, callback streamMessage) imgateway.InboundEvent {
	t.Helper()
	var event imgateway.InboundEvent
	a, err := New(contentCallbackConfig(&event))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.handleCallback(t.Context(), callback); err != nil {
		t.Fatal(err)
	}
	if !event.Valid() {
		t.Fatal("expected a valid event in the normal inbound handler")
	}
	return event
}

func contentCallbackConfig(event *imgateway.InboundEvent) imgateway.AdapterConfig {
	cfg := config(&receiptStore{})
	cfg.HandleInbound = func(_ context.Context, incoming imgateway.InboundEvent) error {
		*event = incoming
		return nil
	}
	return cfg
}
