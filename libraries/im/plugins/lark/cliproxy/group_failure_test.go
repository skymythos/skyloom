package cliproxy

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// 搜索先拿到的 ID 也属于敏感结果；供应商证明缺失或失败时不能先返回部分命中。
func TestSharedSearchFailsClosedWhenMembershipProofIsIncomplete(t *testing.T) {
	validSearch := `{"code":0,"data":{"items":[{"meta_data":{"message_id":"om_private"}}]}}`
	for _, tc := range []struct {
		name, search, details string
		lookupFails, allowed  bool
		calls                 int
	}{
		{name: "invalid search JSON", search: `{`, calls: 1},
		{name: "missing search code", search: `{"data":{"items":[]}}`, calls: 1},
		{name: "missing search items", search: `{"code":0,"data":{}}`, calls: 1},
		{name: "invalid message ID", search: `{"code":0,"data":{"items":[{"meta_data":{"message_id":"other"}}]}}`, calls: 1},
		{name: "duplicate search IDs", search: `{"code":0,"data":{"items":[{"meta_data":{"message_id":"om_private"}},{"meta_data":{"message_id":"om_private"}}]}}`, calls: 1},
		{name: "empty results", search: `{"code":0,"data":{"items":[]}}`, allowed: true, calls: 1},
		{name: "upstream search denied", search: `{"code":99991672,"msg":"scope missing"}`, allowed: true, calls: 1},
		{name: "invalid proof JSON", search: validSearch, details: `{`, calls: 2},
		{name: "proof permission denied", search: validSearch, details: `{"code":99991672,"msg":"scope missing"}`, calls: 2},
		{name: "incomplete proof", search: validSearch, details: `{"code":0,"data":{"items":[]}}`, calls: 2},
		{name: "different message ID", search: validSearch, details: `{"code":0,"data":{"items":[{"message_id":"om_other","chat_id":"oc_a"}]}}`, calls: 2},
		{name: "proof transport failure", search: validSearch, lookupFails: true, calls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := NewClient(roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if strings.HasSuffix(r.URL.Path, "/search") {
					return jsonResponse(tc.search), nil
				}
				if tc.lookupFails {
					return nil, errors.New("proof unavailable")
				}
				return jsonResponse(tc.details), nil
			}))
			r, _ := http.NewRequest("POST", "http://internal/open-apis/im/v1/messages/search", strings.NewReader(`{"filter":{"chat_ids":["oc_a"]}}`))
			result, err := client.Do(t.Context(), Access{Provider: "lark", Token: "uat", Shared: true, GroupChatID: "oc_a"}, r)
			if (err == nil) != tc.allowed || calls != tc.calls {
				t.Fatalf("allowed=%v calls=%d err=%v", tc.allowed, calls, err)
			}
			if !tc.allowed && len(result.Body) != 0 {
				t.Fatal("unproved message IDs escaped in response")
			}
		})
	}
}

func TestSharedProfileRejectsIncompleteIdentityWithoutReturningFields(t *testing.T) {
	for _, body := range []string{`{`, `{"data":{"email":"private"}}`, `{"code":1,"data":{"open_id":"ou_a","tenant_key":"tenant-a","email":"private"}}`, `{"code":0,"data":{"open_id":"ou_a","email":"private"}}`} {
		client := NewClient(roundTripFunc(func(*http.Request) (*http.Response, error) { return jsonResponse(body), nil }))
		r, _ := http.NewRequest("GET", "http://internal/open-apis/authen/v1/user_info", nil)
		result, err := client.Do(t.Context(), Access{Provider: "lark", Token: "uat", Shared: true, GroupChatID: "oc_a"}, r)
		if !errors.Is(err, ErrForbidden) || len(result.Body) != 0 {
			t.Fatalf("incomplete identity was returned: %s %v", result.Body, err)
		}
	}
}
