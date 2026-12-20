package connevent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

// githubTestSecret 是单测使用的派生密钥；真实入口的密钥由部署根密钥派生。
const githubTestSecret = "connector-secret-for-tests"

// githubFixtures 是各受支持事件的真实形状 payload（只保留归一化用到的字段）。
// 键是 X-GitHub-Event 的值。
var githubFixtures = map[string]string{
	"push": `{
  "ref": "refs/heads/main",
  "before": "1111111111111111111111111111111111111111",
  "after": "2222222222222222222222222222222222222222",
  "compare": "https://github.com/acme/widgets/compare/1111...2222",
  "commits": [{"message": "one"}, {"message": "two"}],
  "head_commit": {"message": "two", "timestamp": "2026-10-01T08:00:00Z"},
  "pusher": {"name": "octocat"},
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "octocat"}
}`,
	"pull_request": `{
  "action": "opened",
  "number": 7,
  "pull_request": {
    "number": 7,
    "title": "Add widget",
    "html_url": "https://github.com/acme/widgets/pull/7",
    "state": "open",
    "draft": false,
    "body": "Please review",
    "user": {"login": "alice"},
    "base": {"ref": "main", "sha": "base-sha"},
    "head": {"ref": "feat/widget", "sha": "head-sha"},
    "labels": [{"name": "enhancement"}, {"name": "docs"}],
    "updated_at": "2026-10-02T09:00:00Z"
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "alice"}
}`,
	"issues": `{
  "action": "opened",
  "issue": {
    "number": 12,
    "title": "Widget is broken",
    "html_url": "https://github.com/acme/widgets/issues/12",
    "state": "open",
    "body": "Steps to reproduce",
    "user": {"login": "bob"},
    "labels": [{"name": "bug"}],
    "updated_at": "2026-10-03T10:00:00Z"
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "bob"}
}`,
	"issue_comment": `{
  "action": "created",
  "issue": {"number": 12, "title": "Widget is broken", "updated_at": "2026-10-03T10:00:00Z"},
  "comment": {
    "body": "Fixed by #13",
    "html_url": "https://github.com/acme/widgets/issues/12#issuecomment-1",
    "user": {"login": "carol"},
    "updated_at": "2026-10-04T11:00:00Z"
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "carol"}
}`,
	"workflow_run": `{
  "action": "completed",
  "workflow_run": {
    "name": "CI",
    "status": "completed",
    "conclusion": "success",
    "html_url": "https://github.com/acme/widgets/actions/runs/1",
    "head_branch": "main",
    "head_sha": "abc123",
    "event": "push",
    "updated_at": "2026-10-05T12:00:00Z"
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "octocat"}
}`,
	"release": `{
  "action": "published",
  "release": {
    "tag_name": "v1.2.3",
    "name": "Widgets 1.2.3",
    "html_url": "https://github.com/acme/widgets/releases/tag/v1.2.3",
    "body": "Release notes",
    "draft": false,
    "prerelease": false,
    "author": {"login": "alice"},
    "published_at": "2026-10-06T13:00:00Z",
    "created_at": "2026-10-06T12:00:00Z"
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "alice"}
}`,
	"pull_request_review": `{
  "action": "submitted",
  "review": {
    "state": "approved",
    "body": "LGTM",
    "html_url": "https://github.com/acme/widgets/pull/7#pullrequestreview-1",
    "user": {"login": "dave"},
    "submitted_at": "2026-10-07T14:00:00Z"
  },
  "pull_request": {
    "number": 7,
    "title": "Add widget",
    "html_url": "https://github.com/acme/widgets/pull/7"
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "dave"}
}`,
	"check_run": `{
  "action": "completed",
  "check_run": {
    "name": "build",
    "status": "completed",
    "conclusion": "success",
    "html_url": "https://github.com/acme/widgets/runs/9",
    "head_sha": "abc123",
    "started_at": "2026-10-08T14:00:00Z",
    "completed_at": "2026-10-08T14:30:00Z",
    "check_suite": {"head_branch": "main"}
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "octocat"}
}`,
}

// githubHeaders 构造一次已签名的 GitHub 投递头。
func githubHeaders(event, delivery string, body []byte) http.Header {
	headers := http.Header{}
	headers.Set(githubEventHeader, event)
	headers.Set(githubDeliveryHeader, delivery)
	headers.Set(githubSignatureHeader, githubSignature(githubTestSecret, body))
	return headers
}

// githubSignature 返回 GitHub 格式的签名头值：sha256=<hex>。
func githubSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return githubSignaturePrefix + hex.EncodeToString(mac.Sum(nil))
}
