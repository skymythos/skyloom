package cliproxy

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func jsonResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestBoundChatAllowsDocAndBitableReadWrite(t *testing.T) {
	c := NewClient(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("Authorization") != "Bearer tat-1" {
			t.Fatalf("unexpected auth header: %s", r.Header.Get("Authorization"))
		}
		return jsonResp(http.StatusOK, `{"code":0,"data":{}}`), nil
	}))
	access := Access{Provider: "feishu", Token: "tat-1", BoundChatID: "oc_group_a"}
	for _, tc := range []struct{ method, url, body string }{
		{http.MethodGet, "https://open.feishu.cn/open-apis/docx/v1/documents/doc1/raw_content", ""},
		{http.MethodPost, "https://open.feishu.cn/open-apis/bitable/v1/apps/app1/tables/tbl1/records", `{"fields":{}}`},
		{http.MethodPost, "https://open.feishu.cn/open-apis/drive/v1/files/upload_all", "x"},
	} {
		req, err := http.NewRequestWithContext(t.Context(), tc.method, tc.url, bytes.NewBufferString(tc.body))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.Do(t.Context(), access, req)
		if err != nil || resp.Status != http.StatusOK {
			t.Fatalf("%s %s failed: resp=%+v err=%v", tc.method, tc.url, resp, err)
		}
	}
}

func TestBoundChatFencesIMOperations(t *testing.T) {
	c := NewClient(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/open-apis/im/v1/messages/om_a":
			return jsonResp(http.StatusOK, `{"code":0,"data":{"items":[{"message_id":"om_a","chat_id":"oc_group_a"}]}}`), nil
		case r.Method == http.MethodGet && r.URL.Path == "/open-apis/im/v1/messages/om_b":
			return jsonResp(http.StatusOK, `{"code":0,"data":{"items":[{"message_id":"om_b","chat_id":"oc_group_b"}]}}`), nil
		case r.Method == http.MethodGet && r.URL.Path == "/open-apis/im/v1/threads/omt_b/messages":
			return jsonResp(http.StatusOK, `{"code":0,"data":{"items":[{"message_id":"om_b","chat_id":"oc_group_b"}]}}`), nil
		default:
			return jsonResp(http.StatusOK, `{"code":0,"data":{}}`), nil
		}
	}))
	access := Access{Provider: "feishu", Token: "tat-1", BoundChatID: "oc_group_a"}
	cases := []struct {
		name    string
		method  string
		url     string
		body    string
		allowed bool
	}{
		{"send to bound chat", http.MethodPost, "https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=chat_id", `{"receive_id":"oc_group_a","msg_type":"text","content":"{}"}`, true},
		{"send to other chat", http.MethodPost, "https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=chat_id", `{"receive_id":"oc_group_b","msg_type":"text","content":"{}"}`, false},
		{"send direct open_id", http.MethodPost, "https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=open_id", `{"receive_id":"ou_123","msg_type":"text","content":"{}"}`, false},
		{"history bound chat", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/messages?container_id_type=chat&container_id=oc_group_a", "", true},
		{"history other chat", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/messages?container_id_type=chat&container_id=oc_group_b", "", false},
		{"list all chats blocked", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/chats", "", false},
		{"get bound chat", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/chats/oc_group_a", "", true},
		{"get other chat", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/chats/oc_group_b", "", false},
		{"reply message in bound chat", http.MethodPost, "https://open.feishu.cn/open-apis/im/v1/messages/om_a/reply", `{"content":"{}","msg_type":"text"}`, true},
		{"reply message in other chat", http.MethodPost, "https://open.feishu.cn/open-apis/im/v1/messages/om_b/reply", `{"content":"{}","msg_type":"text"}`, false},
		{"get thread from other chat", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/threads/omt_b/messages", "", false},
		{"batch message blocked", http.MethodPost, "https://open.feishu.cn/open-apis/im/v1/batch_messages", `{}`, false},
		{"get message in bound chat", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/messages/om_a", "", true},
		{"get message in other chat", http.MethodGet, "https://open.feishu.cn/open-apis/im/v1/messages/om_b", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), tc.method, tc.url, bytes.NewBufferString(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Do(t.Context(), access, req)
			if tc.allowed && err != nil {
				t.Fatalf("expected allowed, got %v", err)
			}
			if !tc.allowed && !errors.Is(err, ErrForbidden) {
				t.Fatalf("expected ErrForbidden, got %v", err)
			}
		})
	}
}
