package cliproxy

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func jsonResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}, "Set-Cookie": []string{"private"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestProxyKeepsNativeContractAndInjectsOnlyCurrentUserToken(t *testing.T) {
	calls := 0
	c := NewClient(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if r.URL.String() != "https://open.feishu.cn/open-apis/docx/v1/documents?user_id_type=open_id" || r.Header.Get("Authorization") != "Bearer current-uat" || r.Header.Get("Cookie") != "" || r.Header.Get("DPoP") != "" || string(body) != `{"title":"report"}` {
			t.Errorf("request contract violated %s", r.URL)
		}
		return jsonResponse(`{"code":0,"data":{"document":{"document_id":"doc-a"}}}`), nil
	}))
	r, _ := http.NewRequest("POST", "http://internal/open-apis/docx/v1/documents?user_id_type=open_id", strings.NewReader(`{"title":"report"}`))
	r.Header.Set("Authorization", "Bearer broker-lease")
	r.Header.Set("Cookie", "other-user")
	r.Header.Set("DPoP", "untrusted")
	r.Header.Set("Content-Type", "application/json")
	result, err := c.Do(t.Context(), Access{Provider: "feishu", Token: "current-uat"}, r)
	if err != nil || calls != 1 || result.Status != 200 || !strings.Contains(string(result.Body), "doc-a") || result.Header.Get("Set-Cookie") != "" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestProxyRejectsCredentialEndpointsRedirectAndOversizedPayload(t *testing.T) {
	calls := 0
	c := NewClient(roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": []string{"https://outside.test"}}, Body: io.NopCloser(strings.NewReader(""))}, nil
	}))
	for _, path := range []string{"/open-apis/auth/v3/tenant_access_token/internal", "/open-apis/authen/v2/oauth/token", "/other", "/open-apis/a/../auth/token"} {
		r, _ := http.NewRequest("GET", "http://internal"+path, nil)
		if _, err := c.Do(t.Context(), Access{Provider: "lark", Token: "uat"}, r); !errors.Is(err, ErrForbidden) {
			t.Errorf("accepted %s: %v", path, err)
		}
	}
	if calls != 0 {
		t.Fatal("denied call reached upstream")
	}
	r, _ := http.NewRequest("GET", "http://internal/open-apis/im/v1/chats", nil)
	if _, err := c.Do(t.Context(), Access{Provider: "lark", Token: "uat"}, r); !errors.Is(err, ErrForbidden) {
		t.Fatalf("redirect err=%v", err)
	}
	r, _ = http.NewRequest("POST", "http://internal/open-apis/im/v1/messages", strings.NewReader(strings.Repeat("x", MaxBody+1)))
	if _, err := c.Do(t.Context(), Access{Provider: "lark", Token: "uat"}, r); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("oversize err=%v", err)
	}
}

func TestSharedGroupNeverReturnsOtherGroupOrPrivateDocument(t *testing.T) {
	for _, tc := range []struct {
		name, path, method, body string
		allowed                  bool
	}{
		{"own message", "/open-apis/im/v1/messages/om-a", "GET", `{"code":0,"data":{"items":[{"chat_id":"oc-a","body":{"content":"hello"}}]}}`, true},
		{"other group", "/open-apis/im/v1/messages/om-b", "GET", `{"code":0,"data":{"items":[{"chat_id":"oc-b"}]}}`, false},
		{"unproved ID", "/open-apis/search/v2/message", "POST", `{"code":0,"data":{"items":[{"message_id":"om-b"}]}}`, false},
		{"private doc", "/open-apis/docx/v1/documents/doc-a", "GET", `{"code":0,"data":{}}`, false},
		{"write", "/open-apis/im/v1/messages", "POST", `{"code":0}`, false},
		{"original history", "/open-apis/im/v1/messages?container_id_type=chat&container_id=oc-a", "GET", `{"code":0,"data":{"items":[]}}`, true},
		{"other history", "/open-apis/im/v1/messages?container_id_type=chat&container_id=oc-b", "GET", `{"code":0,"data":{"items":[]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := NewClient(roundTripFunc(func(*http.Request) (*http.Response, error) { return jsonResponse(tc.body), nil }))
			r, _ := http.NewRequest(tc.method, "http://internal"+tc.path, nil)
			_, err := c.Do(t.Context(), Access{Provider: "lark", Token: "uat", Shared: true, GroupChatID: "oc-a"}, r)
			if (err == nil) != tc.allowed {
				t.Fatalf("allowed=%v err=%v", tc.allowed, err)
			}
		})
	}
}

func TestSharedUserInfoStripsPersonalProfileFields(t *testing.T) {
	c := NewClient(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return jsonResponse(`{"code":0,"data":{"open_id":"ou_a","tenant_key":"tenant-a","name":"Private Name","email":"private@example.test","mobile":"private-phone","avatar_url":"private-avatar"}}`), nil
	}))
	r, _ := http.NewRequest("GET", "http://internal/open-apis/authen/v1/user_info", nil)
	response, err := c.Do(t.Context(), Access{Provider: "lark", Token: "uat", Shared: true, GroupChatID: "oc_a"}, r)
	if err != nil || !strings.Contains(string(response.Body), "ou_a") || strings.Contains(string(response.Body), "private") || strings.Contains(string(response.Body), "Private") {
		t.Fatalf("profile response leaked: %s %v", response.Body, err)
	}
}

func TestSharedSearchVerifiesEveryMessageBeforeReturningIDs(t *testing.T) {
	for _, tc := range []struct {
		name, chat, id string
		allowed        bool
	}{
		{"original group", "oc_a", "om_a", true},
		{"other group", "oc_b", "om_a", false},
		{"missing proof", "oc_a", "om_other", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := NewClient(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if strings.HasSuffix(r.URL.Path, "/search") {
					return jsonResponse(`{"code":0,"data":{"items":[{"meta_data":{"message_id":"om_a"}}],"has_more":false}}`), nil
				}
				return jsonResponse(`{"code":0,"data":{"items":[{"message_id":"` + tc.id + `","chat_id":"` + tc.chat + `"}]}}`), nil
			}))
			r, _ := http.NewRequest("POST", "http://internal/open-apis/im/v1/messages/search", strings.NewReader(`{"query":"weekly","filter":{"chat_ids":["oc_a"]}}`))
			response, err := c.Do(t.Context(), Access{Provider: "lark", Token: "uat", Shared: true, GroupChatID: "oc_a"}, r)
			if (err == nil) != tc.allowed || calls != 2 {
				t.Fatalf("allowed=%v calls=%d error=%v response=%s", tc.allowed, calls, err, response.Body)
			}
		})
	}
	called := false
	c := NewClient(roundTripFunc(func(*http.Request) (*http.Response, error) { called = true; return jsonResponse(`{}`), nil }))
	r, _ := http.NewRequest("POST", "http://internal/open-apis/im/v1/messages/search", strings.NewReader(`{"query":"private"}`))
	if _, err := c.Do(t.Context(), Access{Provider: "lark", Token: "uat", Shared: true, GroupChatID: "oc_a"}, r); err == nil || called {
		t.Fatal("unscoped search reached provider")
	}
}
