package taskruntime

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func chatBodyRequest(text string) *http.Request {
	request := httptest.NewRequest(http.MethodPost, "/api/v1/chat/send", strings.NewReader(`{"workspaceId":"workspace-a","text":"`+text+`"}`))
	request.Header.Set("Content-Type", "application/json")
	return request
}

func TestChatBodyAllowsAuthoringDraftBeyondDefaultLimit(t *testing.T) {
	text := strings.Repeat("a", 2<<20)
	var target struct {
		WorkspaceID string `json:"workspaceId"`
		Text        string `json:"text"`
	}
	if !chatBody(httptest.NewRecorder(), chatBodyRequest(text), &target) {
		t.Fatal("编写草稿请求体应超过默认 1 MiB 上限")
	}
	if target.Text != text {
		t.Fatalf("decoded %d bytes", len(target.Text))
	}
	if body(httptest.NewRecorder(), chatBodyRequest(text), &target) {
		t.Fatal("普通请求体仍须保持默认上限")
	}
}
