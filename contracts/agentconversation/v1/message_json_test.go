package agentconversationv1

import (
	"encoding/json"
	"testing"

	chatcontentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
)

func TestMessageJSONDistinguishesLegacyAndExplicitEmptyContent(t *testing.T) {
	for _, test := range []struct {
		name    string
		content []chatcontentv1.Part
		want    string
	}{
		{"legacy", nil, ""},
		{"cleared", []chatcontentv1.Part{}, "[]"},
		{"parts", []chatcontentv1.Part{{Type: "text", Text: "正文"}}, `[{"type":"text","text":"正文"}]`},
	} {
		t.Run(test.name, func(t *testing.T) {
			encoded, err := json.Marshal(Message{ID: "message", Content: test.content})
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err = json.Unmarshal(encoded, &fields); err != nil || string(fields["content"]) != test.want {
				t.Fatalf("content semantics lost: %s %v", encoded, err)
			}
			var restored Message
			if err = json.Unmarshal(encoded, &restored); err != nil || (restored.Content == nil) != (test.content == nil) {
				t.Fatalf("content roundtrip lost presence: %+v %v", restored, err)
			}
		})
	}
}

func TestDirectDispatchReceiptJSONKeepsExplicitEmptyContent(t *testing.T) {
	for _, parts := range [][]chatcontentv1.Part{nil, {}} {
		encoded, err := json.Marshal(DirectDispatchReceipt{Content: parts})
		if err != nil {
			t.Fatal(err)
		}
		var restored DirectDispatchReceipt
		if err = json.Unmarshal(encoded, &restored); err != nil || (restored.Content == nil) != (parts == nil) {
			t.Fatalf("frozen content presence lost in RPC replay: %s %v", encoded, err)
		}
	}
}
