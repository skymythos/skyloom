package dingtalk

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func TestDirectSendAndFailureLists(t *testing.T) {
	const markdown = "## 结果\n\n请参阅 [会话](https://example.com/a?work=1&view=2)。"
	for _, tc := range []struct {
		name, response string
		success        bool
	}{{"success", `{"processQueryKey":"receipt"}`, true}, {"invalid", `{"processQueryKey":"receipt","invalidStaffIdList":["staff"]}`, false}, {"throttled", `{"processQueryKey":"receipt","flowControlledStaffIdList":["staff"]}`, false}} {
		t.Run(tc.name, func(t *testing.T) {
			store := &receiptStore{}
			a, err := New(config(store))
			if err != nil {
				t.Fatal(err)
			}
			a.mu.Lock()
			a.ready = true
			a.mu.Unlock()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1.0/oauth2/accessToken" {
					_, _ = w.Write([]byte(`{"accessToken":"token"}`))
					return
				}
				var body struct {
					UserIDs []string `json:"userIds"`
					Robot   string   `json:"robotCode"`
					Key     string   `json:"msgKey"`
					Param   string   `json:"msgParam"`
				}
				if r.URL.Path != "/v1.0/robot/oToMessages/batchSend" || r.Header.Get("x-acs-dingtalk-access-token") != "token" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body.UserIDs) != 1 || body.UserIDs[0] != "staff" || body.Robot != "robot" || body.Key != "sampleMarkdown" {
					t.Error("invalid direct send")
				}
				assertMarkdownParam(t, body.Param, markdown)
				_, _ = w.Write([]byte(tc.response))
			}))
			defer server.Close()
			target, _ := url.Parse(server.URL)
			a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
				r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
				return http.DefaultTransport.RoundTrip(r)
			})
			r := imgateway.Reply{ID: "reply", Provider: "dingtalk", TenantID: "app", ChatID: "staff", ChatType: imgateway.ChatTypeDirect, Text: markdown, ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1}
			err = a.SendBotReply(context.Background(), r)
			var cp delivery
			_ = json.Unmarshal(store.raw, &cp)
			if (err == nil) != tc.success || cp.Pending == tc.success {
				t.Fatalf("err=%v checkpoint=%+v", err, cp)
			}
			if tc.success && store.reply.DeliveryReceiptID != "receipt" {
				t.Fatal("missing receipt")
			}
		})
	}
}
