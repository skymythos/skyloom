package connevent

import (
	"bytes"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// officialGitHubSignature 是 GitHub 官方文档的校验示例：secret 为
// "It's a Secret to Everybody"、payload 为 "Hello, World!" 时的 HMAC-SHA256。
const officialGitHubSignature = "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"

// TestGitHubVerify 覆盖官方测试向量与全部拒绝路径：缺头、前缀错误、十六进制非法、
// 长度错误、密钥不同。任何失败都必须是 ErrSignature，入口据此统一回答 401。
func TestGitHubVerify(t *testing.T) {
	provider := githubProvider{}
	body := []byte("Hello, World!")
	valid := http.Header{}
	valid.Set(githubSignatureHeader, officialGitHubSignature)
	if err := provider.Verify("It's a Secret to Everybody", valid, body); err != nil {
		t.Fatalf("official vector failed: %v", err)
	}
	shortDigest := hex.EncodeToString(bytes.Repeat([]byte{1}, 31))
	for _, tc := range []struct {
		name   string
		secret string
		header string
	}{
		{"missing header", "secret", ""},
		{"sha1 prefix", "secret", "sha1=" + strings.Repeat("a", 64)},
		{"no prefix", "secret", strings.Repeat("a", 64)},
		{"invalid hex", "secret", "sha256=not-hex"},
		{"short digest", "secret", "sha256=" + shortDigest},
		{"wrong secret", "It's a Secret to Somebody", officialGitHubSignature},
		{"empty secret", "", officialGitHubSignature},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.header != "" {
				headers.Set(githubSignatureHeader, tc.header)
			}
			err := provider.Verify(tc.secret, headers, body)
			if !errors.Is(err, ErrSignature) {
				t.Fatalf("Verify() = %v, want ErrSignature", err)
			}
		})
	}
	if err := provider.Verify("secret", nil, body); !errors.Is(err, ErrSignature) {
		t.Fatalf("nil headers = %v", err)
	}
}

// TestGitHubNormalize 断言各受支持事件的 type、subject、occurredAt 与扁平 data。
// data 的具体键名是触发器参数映射的公开契约，必须与 Catalog 保持一致。
func TestGitHubNormalize(t *testing.T) {
	provider := githubProvider{}
	cases := []struct {
		event    string
		delivery string
		wantType string
		wantTime string
		wantData map[string]any
	}{
		{
			event: "push", delivery: "delivery-push", wantType: "github.push", wantTime: "2026-10-01T08:00:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "octocat", "ref": "refs/heads/main", "branch": "main",
				"before": "1111111111111111111111111111111111111111", "after": "2222222222222222222222222222222222222222",
				"commit_count": 2, "head_commit_message": "two", "pusher": "octocat",
				"compare_url": "https://github.com/acme/widgets/compare/1111...2222",
			},
		},
		{
			event: "pull_request", delivery: "delivery-pr", wantType: "github.pull_request.opened", wantTime: "2026-10-02T09:00:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "alice", "action": "opened", "number": 7,
				"title": "Add widget", "url": "https://github.com/acme/widgets/pull/7", "state": "open",
				"base_branch": "main", "head_branch": "feat/widget", "head_sha": "head-sha", "author": "alice",
				"draft": false, "labels": "enhancement, docs", "labels_json": `["enhancement","docs"]`, "body": "Please review",
			},
		},
		{
			event: "issues", delivery: "delivery-issue", wantType: "github.issues.opened", wantTime: "2026-10-03T10:00:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "bob", "action": "opened", "number": 12,
				"title": "Widget is broken", "url": "https://github.com/acme/widgets/issues/12",
				"state": "open", "author": "bob", "labels": "bug", "labels_json": `["bug"]`, "body": "Steps to reproduce",
			},
		},
		{
			event: "issue_comment", delivery: "delivery-comment", wantType: "github.issue_comment.created", wantTime: "2026-10-04T11:00:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "carol", "action": "created", "number": 12,
				"issue_title": "Widget is broken", "comment_body": "Fixed by #13",
				"comment_url": "https://github.com/acme/widgets/issues/12#issuecomment-1", "author": "carol",
			},
		},
		{
			event: "workflow_run", delivery: "delivery-run", wantType: "github.workflow_run.completed", wantTime: "2026-10-05T12:00:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "octocat", "action": "completed", "workflow_name": "CI",
				"status": "completed", "conclusion": "success", "run_url": "https://github.com/acme/widgets/actions/runs/1",
				"head_branch": "main", "head_sha": "abc123", "event": "push",
			},
		},
		{
			event: "release", delivery: "delivery-release", wantType: "github.release.published", wantTime: "2026-10-06T13:00:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "alice", "action": "published", "tag_name": "v1.2.3",
				"name": "Widgets 1.2.3", "url": "https://github.com/acme/widgets/releases/tag/v1.2.3",
				"draft": false, "prerelease": false, "author": "alice", "body": "Release notes",
			},
		},
		{
			event: "pull_request_review", delivery: "delivery-review", wantType: "github.pull_request_review.submitted", wantTime: "2026-10-07T14:00:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "dave", "action": "submitted", "number": 7,
				"title": "Add widget", "url": "https://github.com/acme/widgets/pull/7", "state": "approved",
				"review_body": "LGTM", "review_url": "https://github.com/acme/widgets/pull/7#pullrequestreview-1",
				"author": "dave",
			},
		},
		{
			event: "check_run", delivery: "delivery-check", wantType: "github.check_run.completed", wantTime: "2026-10-08T14:30:00Z",
			wantData: map[string]any{
				"repository": "acme/widgets", "sender": "octocat", "action": "completed", "check_name": "build",
				"status": "completed", "conclusion": "success", "url": "https://github.com/acme/widgets/runs/9",
				"head_sha": "abc123", "branch": "main",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.event, func(t *testing.T) {
			body := []byte(githubFixtures[tc.event])
			normalized, err := provider.Normalize(githubHeaders(tc.event, tc.delivery, body), body)
			if err != nil {
				t.Fatal(err)
			}
			if normalized.ID != tc.delivery || normalized.Type != tc.wantType || normalized.Subject != "acme/widgets" {
				t.Fatalf("normalized = %#v", normalized)
			}
			if normalized.OccurredAt.Format(time.RFC3339) != tc.wantTime {
				t.Fatalf("occurredAt = %s, want %s", normalized.OccurredAt, tc.wantTime)
			}
			for key, want := range tc.wantData {
				if got := normalized.Data[key]; got != want {
					t.Fatalf("data[%q] = %#v, want %#v", key, got, want)
				}
			}
			if len(normalized.Data) != len(tc.wantData) {
				t.Fatalf("data has %d fields, want %d: %#v", len(normalized.Data), len(tc.wantData), normalized.Data)
			}
		})
	}
}

// TestGitHubNormalizeFallsBackToServerTime 断言 payload 没有任何可用时间字段时，
// OccurredAt 使用服务器时间而不是零值（Accept 不会补 OccurredAt）。
func TestGitHubNormalizeFallsBackToServerTime(t *testing.T) {
	fixed := time.Date(2026, 10, 9, 0, 0, 0, 0, time.UTC)
	original := serverNow
	serverNow = func() time.Time { return fixed }
	t.Cleanup(func() { serverNow = original })
	body := []byte(`{"action":"opened","repository":{"full_name":"acme/widgets"},"sender":{"login":"eve"}}`)
	normalized, err := (githubProvider{}).Normalize(githubHeaders("issues", "delivery-fallback", body), body)
	if err != nil {
		t.Fatal(err)
	}
	if !normalized.OccurredAt.Equal(fixed) || normalized.Type != "github.issues.opened" {
		t.Fatalf("normalized = %#v", normalized)
	}
}

// TestGitHubNormalizeTruncatesLongText 断言正文与标题按字节上限截断，且截断落在
// UTF-8 字符边界上；过长 payload 不能把 256KiB 的事件上限撑爆。
func TestGitHubNormalizeTruncatesLongText(t *testing.T) {
	body := []byte(`{
	  "action": "opened",
	  "pull_request": {"number": 1, "title": "` + strings.Repeat("t", 2000) + `", "body": "` + strings.Repeat("a", 20000) + `"},
	  "repository": {"full_name": "acme/widgets"},
	  "sender": {"login": "alice"}
	}`)
	normalized, err := (githubProvider{}).Normalize(githubHeaders("pull_request", "delivery-long", body), body)
	if err != nil {
		t.Fatal(err)
	}
	if got := normalized.Data["title"]; got != strings.Repeat("t", maxTextBytes) {
		t.Fatalf("title length = %d, want %d", len(got.(string)), maxTextBytes)
	}
	if got := normalized.Data["body"]; got != strings.Repeat("a", maxBodyBytes) {
		t.Fatalf("body length = %d, want %d", len(got.(string)), maxBodyBytes)
	}
	multibyte := []byte(`{"action":"created","issue":{"number":1,"title":"t"},"comment":{"body":"` + strings.Repeat("世", 4000) + `"},"repository":{"full_name":"acme/widgets"}}`)
	normalized, err = (githubProvider{}).Normalize(githubHeaders("issue_comment", "delivery-text", multibyte), multibyte)
	if err != nil {
		t.Fatal(err)
	}
	comment := normalized.Data["comment_body"].(string)
	if len(comment) != maxBodyBytes-maxBodyBytes%3 || !utf8.ValidString(comment) {
		t.Fatalf("comment length = %d, valid = %v", len(comment), utf8.ValidString(comment))
	}
}

// TestGitHubNormalizeRejectsInvalid 覆盖 payload 层面的拒绝：非法 JSON、缺投递头、
// 缺事件头、超长事件类型与超长 subject。它们都必须是 ErrInvalid（入口映射 400）。
func TestGitHubNormalizeRejectsInvalid(t *testing.T) {
	provider := githubProvider{}
	headers := githubHeaders("push", "delivery", []byte(`{}`))
	for _, tc := range []struct {
		name    string
		headers http.Header
		body    string
	}{
		{"invalid json", headers, `{`},
		{"missing delivery", func() http.Header { h := http.Header{}; h.Set(githubEventHeader, "push"); return h }(), `{}`},
		{"missing event", func() http.Header { h := http.Header{}; h.Set(githubDeliveryHeader, "d"); return h }(), `{}`},
		{"long event", githubHeaders(strings.Repeat("a", 120), "d", []byte(`{}`)), `{}`},
		{"long subject", githubHeaders("push", "d", []byte(`{}`)), `{"repository":{"full_name":"` + strings.Repeat("a", 201) + `"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := provider.Normalize(tc.headers, []byte(tc.body))
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("Normalize() = %v, want ErrInvalid", err)
			}
		})
	}
	if _, err := provider.Normalize(nil, []byte(`{}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil headers = %v", err)
	}
	oversize := Normalized{ID: "d", Type: "github.push", OccurredAt: time.Now().UTC(), Data: map[string]any{"body": strings.Repeat("x", MaxEventBytes)}}
	if err := oversize.validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("oversized event = %v", err)
	}
}

// TestNormalizedDataIsFlat 断言所有事件的 data 只含 string/number/bool 叶子：
// eventInputs 只沿 map 下钻，数组或嵌套对象会让触发器的参数映射失效。
func TestNormalizedDataIsFlat(t *testing.T) {
	provider := githubProvider{}
	for event, payload := range githubFixtures {
		body := []byte(payload)
		normalized, err := provider.Normalize(githubHeaders(event, "delivery-"+event, body), body)
		if err != nil {
			t.Fatalf("%s: %v", event, err)
		}
		for key, value := range normalized.Data {
			switch value.(type) {
			case string, int, bool:
			default:
				t.Fatalf("%s: data[%q] has non-leaf type %T", event, key, value)
			}
		}
	}
}
