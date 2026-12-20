package generated

import (
	"encoding/json"
	"testing"
)

// 正式正文经过生成模型后仍须保留阅读顺序、UI 身份和未知格式，
// 否则调用方做一次 JSON 往返就会丢失未来格式的内容。
func TestChatMessageContentGeneratedRoundTrip(t *testing.T) {
	const input = `{"messageId":"m","seq":1,"revision":2,"senderId":"u","source":"agent","deleted":false,"text":"beforeafter","digest":"d","contentRevision":2,"content":[{"type":"text","text":"before"},{"type":"ui","id":"card","format":"future.ui/2","candidate":{"value":1},"revision":3},{"type":"text","text":"after"}]}`
	var event GroupChatEvent
	if err := json.Unmarshal([]byte(input), &event); err != nil {
		t.Fatal(err)
	}
	if event.Content == nil || len(*event.Content) != 3 || event.ContentRevision == nil || *event.ContentRevision != 2 {
		t.Fatalf("content lost: %+v", event)
	}
	first, err := (*event.Content)[0].AsChatMessageContentPart0()
	if err != nil || first.Text != "before" {
		t.Fatalf("first part: %+v, %v", first, err)
	}
	card, err := (*event.Content)[1].AsChatMessageContentPart1()
	if err != nil || card.Id != "card" || card.Format != "future.ui/2" || card.Revision == nil || *card.Revision != 3 {
		t.Fatalf("UI part: %+v, %v", card, err)
	}
	last, err := (*event.Content)[2].AsChatMessageContentPart0()
	if err != nil || last.Text != "after" {
		t.Fatalf("last part: %+v, %v", last, err)
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip GroupChatEvent
	if err := json.Unmarshal(encoded, &roundTrip); err != nil || roundTrip.Content == nil || len(*roundTrip.Content) != 3 {
		t.Fatalf("round trip: %s, %v", encoded, err)
	}
	card, err = (*roundTrip.Content)[1].AsChatMessageContentPart1()
	candidate, ok := card.Candidate.(map[string]any)
	if err != nil || card.Format != "future.ui/2" || !ok || candidate["value"] != float64(1) {
		t.Fatalf("round-trip UI part: %+v, %v", card, err)
	}
}

// 主会话生成模型要在 HTTP 快照中保留显式空数组，而旧消息仍可省略正文。
func TestChatMessageGeneratedEmptyContent(t *testing.T) {
	for _, test := range []struct {
		name    string
		content string
	}{
		{name: "missing"},
		{name: "empty", content: `,"content":[]`},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := `{"id":"m","conversationId":"c","role":"assistant","text":"old","createdAt":"2026-01-01T00:00:00Z"` + test.content + `}`
			var message RoleAgentDispatchMessage
			if err := json.Unmarshal([]byte(input), &message); err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(message)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatal(err)
			}
			content, present := wire["content"]
			if present != (test.name == "empty") || present && string(content) != "[]" {
				t.Fatalf("content changed: %s", encoded)
			}
		})
	}
}

func TestChatMessageGeneratedUIOnly(t *testing.T) {
	const input = `{"id":"m","conversationId":"c","role":"assistant","text":"","createdAt":"2026-01-01T00:00:00Z","content":[{"type":"ui","id":"card","format":"fusion.ui/1","candidate":{}}]}`
	var message RoleAgentDispatchMessage
	if err := json.Unmarshal([]byte(input), &message); err != nil {
		t.Fatal(err)
	}
	if message.Text != "" || message.Content == nil || len(*message.Content) != 1 {
		t.Fatalf("UI-only message changed: %+v", message)
	}
	encoded, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire["text"]) != `""` {
		t.Fatalf("empty fallback text changed: %s", encoded)
	}
}

// 旧请求缺失 content 或显式 null 使用文本，显式 [] 必须留作清空。
func TestSidecarGeneratedContentNullAndEmpty(t *testing.T) {
	const input = `{"workspaceId":"w","parentConversationId":"c","parentMessageId":"m","text":"question","messages":[{"role":"assistant","text":"","content":[]},{"role":"assistant","text":"old","content":null},{"role":"user","text":"hello"}]}`
	var request ChatSidecarSendRequest
	if err := json.Unmarshal([]byte(input), &request); err != nil {
		t.Fatal(err)
	}
	if request.Messages == nil || len(*request.Messages) != 3 {
		t.Fatalf("messages lost: %+v", request.Messages)
	}
	messages := *request.Messages
	if messages[0].Content == nil || len(*messages[0].Content) != 0 || messages[1].Content != nil || messages[2].Content != nil {
		t.Fatalf("empty, null, missing were not distinguished: %+v", messages)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Messages []map[string]json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil {
		t.Fatal(err)
	}
	if string(wire.Messages[0]["content"]) != "[]" || wire.Messages[1]["content"] != nil || wire.Messages[2]["content"] != nil {
		t.Fatalf("empty/null/missing serialization: %s", encoded)
	}
}
