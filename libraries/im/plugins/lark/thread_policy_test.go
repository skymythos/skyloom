package lark

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
	channeltypes "github.com/larksuite/oapi-sdk-go/v3/channel/types"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

func TestNormalizeGroupQuoteDoesNotCreateTopic(t *testing.T) {
	for _, tc := range []struct {
		name, root, topic, want string
	}{{"ordinary", "", "", "om_message"}, {"quoted", "om_quoted", "", "om_message"}, {"explicit-topic", "om_root", "omt_topic", "om_root"}, {"topic-root", "", "omt_topic", "om_message"}} {
		t.Run(tc.name, func(t *testing.T) {
			raw := &larkim.P2MessageReceiveV1{Event: &larkim.P2MessageReceiveV1Data{Message: &larkim.EventMessage{RootId: stringPointer(tc.root), ThreadId: stringPointer(tc.topic)}}}
			event, err := normalizeSDKMessage("feishu", "tenant", &channeltypes.NormalizedMessage{EventID: "event", MessageID: "om_message", ChatID: "oc_group", ChatType: "group", UserID: "ou_user", Content: "你好", RawEvent: raw})
			if err != nil || event.ExternalThreadID != tc.want {
				t.Fatalf("quote became a topic: root=%q want=%q err=%v", event.ExternalThreadID, tc.want, err)
			}
			if event.ReplyInThread != (tc.topic != "") {
				t.Fatalf("explicit provider topic not preserved: %+v", event)
			}
		})
	}
}

func TestOfficialCardSendOnlyCreatesTopicWhenExplicit(t *testing.T) {
	for _, requested := range []bool{false, true} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
				_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"fixture","expire":7200}`))
				return
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if requested {
				if r.URL.Path != "/open-apis/im/v1/messages/om_root/reply" || body["reply_in_thread"] != true {
					t.Errorf("explicit topic lost: path=%s body=%v", r.URL.Path, body)
				}
			} else if r.URL.Path != "/open-apis/im/v1/messages" || body["receive_id"] != "oc_group" || body["reply_in_thread"] != nil {
				t.Errorf("ordinary answer created a topic: path=%s body=%v", r.URL.Path, body)
			}
			_, _ = w.Write([]byte(`{"code":0,"data":{"message_id":"om_result"}}`))
		}))
		client := lark.NewClient("fixture-app", "fixture-secret", lark.WithOpenBaseUrl(server.URL))
		_, err := (larkPlatformCardKit{client: client}).Send(t.Context(), imgateway.Reply{ChatID: "oc_group", ReplyTo: "om_root", Threaded: requested}, "card", "stable-uuid")
		server.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestTopicCommandOnlyAppliesToOneMentionedGroupMessage(t *testing.T) {
	for _, tc := range []struct {
		name, chat, text string
		mentioned, want  bool
	}{{"requested", "group", "/topic 审查登录模块", true, true}, {"next-message", "group", "继续工作", true, false}, {"unmentioned", "group", "/topic 群讨论", false, false}, {"quoted", "group", "> /topic 审查模块", true, false}, {"direct", "p2p", "/topic 你好", true, false}} {
		t.Run(tc.name, func(t *testing.T) {
			event, err := normalizeSDKMessage("feishu", "tenant", &channeltypes.NormalizedMessage{EventID: "e", MessageID: "om_m", ChatID: "oc_g", ChatType: tc.chat, UserID: "ou_u", Content: tc.text, MentionedBot: tc.mentioned})
			if err != nil || event.ReplyInThread != tc.want || event.ExternalThreadID != "om_m" {
				t.Fatalf("event=%+v err=%v", event, err)
			}
			if tc.want && event.Text != "审查登录模块" || !tc.want && event.Text != tc.text {
				t.Fatalf("command changed unrelated text: %q", event.Text)
			}
		})
	}
}

func TestMissingThreadPolicyKeepsRepliesInMainChat(t *testing.T) {
	adapter, transport, payload := sdkDeliveryFixture(t)
	adapter.config.ThreadPolicy = nil
	payload.Text = "结果"
	if err := adapter.SendOutbox(t.Context(), sdkOutbox(t, OutboxKindAssistantReply, payload)); err != nil || transport.sent == nil || transport.sent.ReplyMessageID != "" {
		t.Fatalf("default reply creates topic: sent=%#v err=%v", transport.sent, err)
	}
}
