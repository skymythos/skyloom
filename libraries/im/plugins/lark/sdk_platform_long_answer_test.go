package lark

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
	lark "github.com/larksuite/oapi-sdk-go/v3"
)

func TestPlatformLongAnswerKeepsFrozenRouteAndFullText(t *testing.T) {
	for _, threaded := range []bool{false, true} {
		name := "main"
		if threaded {
			name = "thread"
		}
		t.Run(name, func(t *testing.T) {
			answer := strings.Repeat("完整中文内容", 5000)
			var sends, uploads int
			var uuids []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/open-apis/auth/v3/tenant_access_token/internal":
					_, _ = io.WriteString(w, `{"code":0,"tenant_access_token":"test-token","expire":7200}`)
				case "/open-apis/im/v1/files":
					uploads++
					if err := r.ParseMultipartForm(1 << 20); err != nil {
						t.Error(err)
						return
					}
					defer r.MultipartForm.RemoveAll()
					file, _, err := r.FormFile("file")
					if err != nil {
						t.Error(err)
						return
					}
					defer file.Close()
					content, _ := io.ReadAll(file)
					if string(content) != answer {
						t.Error("full answer was truncated")
					}
					_, _ = io.WriteString(w, `{"code":0,"data":{"file_key":"file-test"}}`)
				case "/open-apis/im/v1/messages", "/open-apis/im/v1/messages/frozen-root/reply":
					sends++
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Error(err)
						return
					}
					if body["msg_type"] != "file" {
						t.Errorf("type=%v", body)
					}
					if threaded {
						if r.URL.Path != "/open-apis/im/v1/messages/frozen-root/reply" || body["reply_in_thread"] != true {
							t.Error("lost frozen thread")
						}
					} else if r.URL.Path != "/open-apis/im/v1/messages" || body["receive_id"] != "chat" || r.URL.Query().Get("receive_id_type") != "chat_id" {
						t.Error("off mode created thread")
					}
					id, _ := body["uuid"].(string)
					uuids = append(uuids, id)
					_, _ = io.WriteString(w, `{"code":0,"data":{"message_id":"file-message"}}`)
				default:
					t.Errorf("unexpected API %s", r.URL.Path)
					w.WriteHeader(404)
				}
			}))
			defer server.Close()
			adapter := &SDKAdapter{longAnswers: larkLongAnswerSender{client: lark.NewClient("platform-file-"+name, "test-secret", lark.WithOpenBaseUrl(server.URL))}}
			reply := imgateway.Reply{ID: "answer", ChatID: "chat", ReplyTo: "frozen-root", Threaded: threaded, Text: answer, Streaming: true}
			if err := adapter.sendPlatformLongAnswer(t.Context(), reply); err != nil {
				t.Fatal(err)
			}
			if sends != 0 || uploads != 0 {
				t.Fatal("streaming answer uploaded partial file")
			}
			reply.Streaming = false
			for range 2 {
				if err := adapter.sendPlatformLongAnswer(t.Context(), reply); err != nil {
					t.Fatal(err)
				}
			}
			if sends != 2 || uploads != 2 || uuids[0] == "" || uuids[0] != uuids[1] {
				t.Fatalf("unstable recovery: %d %d %v", sends, uploads, uuids)
			}
		})
	}
}

// 主聊天的终态进度卡仍使用 Outbox 的投递生命周期发送完整文件；不能虚构一个
// 平台 Bot Reply 去写入其租约检查点。该回答介于卡片预览和平台卡片上限之间，
// 因此覆盖此前容易遗漏的 12001~24000 字节范围。
func TestOfficialAdapterDeliversMainChatOutboxLongAnswerWithoutBotReply(t *testing.T) {
	answer := strings.Repeat("x", cardAnswerPreviewBytes+1)
	var interactive, uploads int
	var fileUUIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/auth/v3/tenant_access_token/internal":
			_, _ = io.WriteString(w, `{"code":0,"tenant_access_token":"test-token","expire":7200}`)
		case "/open-apis/im/v1/files":
			uploads++
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
				return
			}
			file, _, err := r.FormFile("file")
			if err != nil {
				t.Error(err)
				return
			}
			defer file.Close()
			content, _ := io.ReadAll(file)
			if string(content) != answer {
				t.Error("main-chat file was truncated")
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"file_key":"file-test"}}`)
		case "/open-apis/im/v1/messages/message-1":
			if r.Method != http.MethodPatch {
				t.Errorf("progress retry method=%s", r.Method)
			}
			_, _ = io.WriteString(w, `{"code":0}`)
		case "/open-apis/im/v1/messages":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			if r.URL.Query().Get("receive_id_type") != "chat_id" || body["receive_id"] != "chat" {
				t.Errorf("main-chat target=%q body=%v", r.URL.RawQuery, body)
			}
			switch body["msg_type"] {
			case "interactive":
				interactive++
			case "file":
				if body["content"] != `{"file_key":"file-test"}` {
					t.Errorf("file content=%v", body["content"])
				}
				uuid, _ := body["uuid"].(string)
				fileUUIDs = append(fileUUIDs, uuid)
			default:
				t.Errorf("message type=%v", body["msg_type"])
			}
			_, _ = io.WriteString(w, `{"code":0,"data":{"message_id":"message-1"}}`)
		default:
			t.Errorf("unexpected API %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	adapter, err := NewOfficialSDKAdapter(SDKConfig{
		Provider: "feishu", TenantID: "tenant", AppID: "outbox-main", AppSecret: "test-secret", Domain: server.URL,
		Cards:             &progressCardStoreStub{},
		HandleInbound:     func(context.Context, imgateway.InboundEvent) error { return nil },
		AuthorizeDelivery: func(context.Context, imgateway.Outbox) error { return nil },
		ThreadPolicy:      func(context.Context, string, string, string, string) (bool, error) { return false, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	payload := imgateway.OutboxPayload{Provider: "feishu", TenantID: "tenant", ExternalChatID: "chat", ExternalThreadID: "frozen-root", TurnID: "turn", Card: &imgateway.ProgressCard{TurnStatus: "succeeded", Answer: answer}}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	outbox := imgateway.Outbox{ID: "progress:feishu:tenant:turn", Kind: imgateway.OutboxKindProgress, Payload: raw}
	for range 2 {
		if err := adapter.SendOutbox(t.Context(), outbox); err != nil {
			t.Fatal(err)
		}
	}
	if interactive != 1 || uploads != 2 || len(fileUUIDs) != 2 || fileUUIDs[0] == "" || fileUUIDs[0] != fileUUIDs[1] {
		t.Fatalf("interactive=%d uploads=%d file UUIDs=%v", interactive, uploads, fileUUIDs)
	}
}

func TestPlatformCardEscapedContentStaysWithinWireLimit(t *testing.T) {
	for _, text := range []string{strings.Repeat("<\"&\\", 5000), strings.Repeat("中\n", 10000)} {
		card, err := renderPlatformReplyCard(text, false)
		if err != nil {
			t.Fatalf("render long code: %v", err)
		}
		if len(card) > 30*1024 {
			t.Fatalf("card exceeds API byte limit: %d", len(card))
		}
		var body struct {
			Body struct {
				Elements []struct {
					Content string `json:"content"`
				} `json:"elements"`
			} `json:"body"`
		}
		if err := json.Unmarshal([]byte(card), &body); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(body.Body.Elements[0].Content, platformCardTruncatedNotice) {
			t.Fatal("missing full-file notice")
		}
	}
}
