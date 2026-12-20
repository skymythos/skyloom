package lark

import (
	"encoding/json"
	"errors"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	oapi "github.com/larksuite/oapi-sdk-go/v3"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOriginalMessageResourceAccessAndSupplierLinkAreVerified(t *testing.T) {
	for _, tc := range []struct {
		name, chat, key, link string
		deleted               bool
		want                  error
	}{
		{name: "original", chat: "chat", key: "file-key", link: "https://applink.larksuite.com/client/message/open?message_id=om-original"},
		{name: "withdrawn", chat: "chat", key: "file-key", deleted: true, want: ErrResourceAccess},
		{name: "other-group", chat: "other", key: "file-key", want: ErrResourceAccess},
		{name: "edited-resource", chat: "chat", key: "other", want: ErrResourceAccess},
		{name: "malicious-link", chat: "chat", key: "file-key", link: "https://evil.example/file", want: ErrResourceAccess},
		{name: "wrong-region", chat: "chat", key: "file-key", link: "https://applink.feishu.cn/client/message/open?message_id=om-original", want: ErrResourceAccess},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(r.URL.Path, "tenant_access_token") {
					_, _ = w.Write([]byte(`{"code":0,"tenant_access_token":"tenant-token","expire":7200}`))
					return
				}
				if r.URL.Path != "/open-apis/im/v1/messages/om-original" || r.Header.Get("Authorization") != "Bearer tenant-token" {
					t.Error("wrong source or credential", r.URL)
				}
				content, _ := json.Marshal(map[string]string{"file_key": tc.key})
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]any{"items": []any{map[string]any{"message_id": "om-original", "chat_id": tc.chat, "deleted": tc.deleted, "body": map[string]string{"content": string(content)}, "message_app_link": tc.link}}}})
			}))
			defer server.Close()
			client := oapi.NewClient("source-"+tc.name, "secret", oapi.WithOpenBaseUrl(server.URL))
			link, err := messageResourceSource(t.Context(), client, larkDomain, "chat", gc.Attachment{MessageID: "om-original", ResourceKey: "file-key", Kind: "file"})
			if !errors.Is(err, tc.want) || tc.want == nil && link != tc.link {
				t.Fatal(link, err)
			}
		})
	}
}
