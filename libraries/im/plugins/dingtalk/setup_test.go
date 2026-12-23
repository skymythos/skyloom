package dingtalk

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

// 非原生选择器必须发送完整选项命令，不能悄悄丢弃 Setup。
func TestSetupReplyIncludesTextChoices(t *testing.T) {
	store := &receiptStore{}
	a, err := New(config(store))
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.ready = true
	a.mu.Unlock()
	var content string
	a.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/v1.0/oauth2/accessToken" {
			return response(`{"accessToken":"token"}`), nil
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["msgKey"] != "sampleText" {
			t.Error("setup must use the plain text template")
		}
		var param map[string]string
		if err := json.Unmarshal([]byte(body["msgParam"]), &param); err != nil {
			t.Error(err)
		}
		content = param["content"]
		return response(`{"processQueryKey":"receipt"}`), nil
	})
	r := imgateway.Reply{ID: "reply", Provider: "dingtalk", TenantID: "app", ChatID: "group", ChatType: imgateway.ChatTypeGroup, ConnectionID: "conn", ManagedAgentID: "role", ExternalScope: "app", ExternalBotID: "robot", BindingGeneration: 1, Setup: &imgateway.RoleSetupCard{Title: "选择", Prompt: "请选择", Token: "token1", Options: []imgateway.RoleSetupOption{{Value: "1", Label: "工作一"}, {Value: "2", Label: "工作二"}}}}
	if err := a.SendBotReply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "/sky-setup token1 1") || !strings.Contains(content, "/sky-setup token1 2") || !strings.Contains(content, "工作二") {
		t.Fatalf("missing choices: %s", content)
	}
}
