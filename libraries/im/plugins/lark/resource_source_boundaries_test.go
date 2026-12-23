package lark

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	oapi "github.com/larksuite/oapi-sdk-go/v3"
)

func TestResourceSourceFailsClosedForUnavailableOrIncompleteProviderMessage(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want error
	}{
		{"denied", `{"code":99991672}`, ErrResourceAccess},
		{"missing-data", `{"code":0}`, ErrResourceAccess},
		{"no-message", `{"code":0,"data":{"items":[null,{"message_id":"other"}]}}`, ErrResourceAccess},
		{"missing-body", `{"code":0,"data":{"items":[{"message_id":"om","chat_id":"chat","deleted":false}]}}`, ErrResourceAccess},
		{"invalid-content", `{"code":0,"data":{"items":[{"message_id":"om","chat_id":"chat","deleted":false,"body":{"content":"invalid"}}]}}`, ErrResourceAccess},
		{"no-link", `{"code":0,"data":{"items":[{"message_id":"om","chat_id":"chat","deleted":false,"body":{"content":"{\"file_key\":\"file\"}"}}]}}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(r.URL.Path, "tenant_access_token") {
					_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"token","expire":7200}`))
					return
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()
			client := oapi.NewClient("source-boundary-"+tc.name, "secret", oapi.WithOpenBaseUrl(server.URL))
			link, err := messageResourceSource(t.Context(), client, larkDomain, "chat", gc.Attachment{MessageID: "om", ResourceKey: "file"})
			if !errors.Is(err, tc.want) || link != "" {
				t.Fatal(link, err)
			}
		})
	}
	client := oapi.NewClient("unavailable", "secret")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := messageResourceSource(ctx, client, larkDomain, "chat", gc.Attachment{MessageID: "om"}); err == nil || err.Error() != "lark.source_check_unavailable" {
		t.Fatal(err)
	}
}

func TestResourceSourceAcceptsNestedPostImagesAndOnlyOfficialMessageLinks(t *testing.T) {
	var post any
	if err := json.Unmarshal([]byte(`{"zh_cn":{"content":[[{"tag":"img","image_key":"image"},{"file_key":"file"}]]}}`), &post); err != nil {
		t.Fatal(err)
	}
	if !containsResource(post, "image") || !containsResource(post, "file") || containsResource(post, "missing") {
		t.Fatal("nested post resources lost")
	}
	for _, link := range []string{"http://applink.larksuite.com/client/message/open", "https://user@applink.larksuite.com/client/message/open", "https://applink.larksuite.com/client/message/open#fragment", "https://applink.larksuite.com:443/client/message/open", "https://applink.larksuite.com/client/file/open", "%"} {
		if _, err := validatedMessageLink(larkDomain, link); !errors.Is(err, ErrResourceAccess) {
			t.Fatal("untrusted source accepted", link, err)
		}
	}
	for _, domain := range []string{larkDomain, feishuDomain} {
		host := "applink.larksuite.com"
		if domain == feishuDomain {
			host = "applink.feishu.cn"
		}
		link := "https://" + host + "/client/message/link/open?message_id=om"
		if got, err := validatedMessageLink(domain, link); err != nil || got != link {
			t.Fatal(got, err)
		}
	}
	for _, config := range []SDKConfig{{}, {AppID: "app", AppSecret: "secret", Domain: "https://untrusted.example"}} {
		if _, err := MessageResourceSource(t.Context(), config, "chat", gc.Attachment{}); !errors.Is(err, ErrResourceAccess) {
			t.Fatal("untrusted installation accepted", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := MessageResourceSource(ctx, SDKConfig{AppID: "app", AppSecret: "secret", Domain: larkDomain}, "chat", gc.Attachment{MessageID: "om"}); err == nil {
		t.Fatal("canceled source read continued")
	}
}
