package connevent

import "testing"

// TestIsVerificationEvent 只把不进入事件队列的配置验证投递识别为验证事件。
func TestIsVerificationEvent(t *testing.T) {
	for eventType, want := range map[string]bool{
		"github.ping":                true,
		"github.push":                false,
		"github.pull_request.opened": false,
		"linear.issue.create":        false,
		"jira.issue_created":         false,
		"":                           false,
	} {
		if got := IsVerificationEvent(eventType); got != want {
			t.Fatalf("IsVerificationEvent(%q) = %v, want %v", eventType, got, want)
		}
	}
}

// TestHasPayloadObject 拒绝空 body、null、数组和空对象；只有非空 JSON 对象能作为
// “配置已验证”的证据。
func TestHasPayloadObject(t *testing.T) {
	for body, want := range map[string]bool{
		``:                       false,
		`null`:                   false,
		`[]`:                     false,
		`{}`:                     false,
		`{ }`:                    false,
		`{"zen":"kept"}`:         true,
		`{"hook_id":42}`:         true,
		`{"repository":{"x":1}}`: true,
	} {
		if got := HasPayloadObject([]byte(body)); got != want {
			t.Fatalf("HasPayloadObject(%q) = %v, want %v", body, got, want)
		}
	}
}
