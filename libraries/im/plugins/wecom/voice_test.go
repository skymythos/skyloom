package wecom

import (
	"fmt"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	"github.com/gorilla/websocket"
)

func TestVoiceTranscriptPreservesSenderAndCannotBecomeTextCommand(t *testing.T) {
	s := newTestServer(t)
	events := make(chan imgateway.InboundEvent, 2)
	sink := &setupSink{actions: make(chan imgateway.RoleSetupAction, 1)}
	cfg := testConfig(events, &testStore{})
	cfg.RoleSetup = sink
	_, conn, _ := startTestAdapter(t, s, cfg)
	for _, tc := range []struct {
		kind, fields, text, raw string
		unsupported             bool
	}{
		{"voice", `"voice":{"content":"  请比较会议方案  "}`, "语音转写：\n请比较会议方案", "  请比较会议方案  ", false},
		{"voice", `"voice":{"content":"/sky-setup token 1"}`, "语音转写：\n/sky-setup token 1", "/sky-setup token 1", false},
		{"voice", `"voice":{"content":" "}`, "", "", true},
		{"mixed", `"text":{"content":"不能把图文消息解析成纯文本"}`, "", "", true},
	} {
		payload := fmt.Sprintf(`{"cmd":"aibot_msg_callback","headers":{"req_id":"voice"},"body":{"msgid":"m1","aibotid":"bot","chatid":"g1","chattype":"group","from":{"userid":"alice"},"msgtype":%q,%s}}`, tc.kind, tc.fields)
		if err := conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
			t.Fatal(err)
		}
		select {
		case event := <-events:
			if event.Text != tc.text || event.RawText != tc.raw || event.UnsupportedContent != tc.unsupported || event.RoleIngress() != cfg.RoleIngress || event.SenderUserID != "alice" || event.ExternalChatID != "g1" || !event.MentionedBot || event.GroupCoverage != imgateway.CoverageMentionsOnly {
				t.Fatalf("unexpected %s event: %+v", tc.kind, event)
			}
		case action := <-sink.actions:
			t.Fatalf("voice message triggered a text command: %+v", action)
		case <-time.After(time.Second):
			t.Fatalf("missing %s event", tc.kind)
		}
	}
}
