package dingtalk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 使用 HTTP wire 核对凭据、目标、模板以及失败时不保存回执。
func TestGroupSendHTTPWire(t *testing.T) {
	markdown := "发布 · 报告 v2\n\n## 结论\n**通过**\n\n" + strings.Repeat("a", 4400)
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "send-fails"}[fail], func(t *testing.T) {
			requests := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				var body map[string]string
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("invalid JSON")
				}
				switch r.URL.Path {
				case "/v1.0/oauth2/accessToken":
					if body["appKey"] != "app" || body["appSecret"] != "secret" {
						t.Error("wrong credentials")
					}
					_, _ = w.Write([]byte(`{"accessToken":"token"}`))
				case "/v1.0/robot/groupMessages/send":
					if r.Header.Get("x-acs-dingtalk-access-token") != "token" || body["openConversationId"] != "group" || body["robotCode"] != "robot" || body["msgKey"] != "sampleMarkdown" {
						t.Error("wrong send request")
					}
					assertMarkdownParam(t, body["msgParam"], markdown)
					if fail {
						w.WriteHeader(http.StatusInternalServerError)
						return
					}
					_, _ = w.Write([]byte(`{"processQueryKey":"receipt"}`))
				default:
					t.Errorf("unexpected endpoint %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer server.Close()
			store := &receiptStore{}
			a, err := New(config(store))
			if err != nil {
				t.Fatal(err)
			}
			a.mu.Lock()
			a.ready = true
			a.mu.Unlock()
			target, _ := url.Parse(server.URL)
			a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
				return http.DefaultTransport.RoundTrip(r)
			})
			r := imgateway.Reply{ID: "reply", Provider: "dingtalk", TenantID: "app", ChatID: "group", ChatType: imgateway.ChatTypeGroup, Text: markdown, ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1}
			err = a.SendBotReply(context.Background(), r)
			var checkpoint delivery
			if json.Unmarshal(store.raw, &checkpoint) != nil || (err != nil) != fail || checkpoint.Pending != fail || requests != 2 {
				t.Fatalf("err=%v checkpoint=%s requests=%d", err, store.raw, requests)
			}
			if fail && (store.reply.DeliveryReceiptID != "" || store.reply.ExternalMessageID != "") {
				t.Fatal("failed delivery saved a receipt")
			}
			r.Delivery = append([]byte(nil), store.raw...)
			err = a.SendBotReply(t.Context(), r)
			if (err != nil) != fail || (fail && !errors.Is(err, imgateway.ErrUnavailable)) || requests != 2 {
				t.Fatalf("replay: err=%v requests=%d", err, requests)
			}
			if !fail && (store.reply.DeliveryReceiptID != "receipt" || store.reply.ExternalMessageID != "") {
				t.Fatal("successful delivery did not retain its receipt")
			}
		})
	}
}

func assertMarkdownParam(t *testing.T, raw, wantText string) {
	t.Helper()
	var params map[string]string
	if err := json.Unmarshal([]byte(raw), &params); err != nil {
		t.Errorf("invalid Markdown template parameters: %v", err)
		return
	}
	if len(params) != 2 || params["title"] != "SkyMythos" || params["text"] != wantText {
		t.Error("Markdown title or full text was not preserved")
	}
}
