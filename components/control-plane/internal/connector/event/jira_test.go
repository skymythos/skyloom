package connevent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

// jiraTestSecret 是单测使用的派生密钥；真实入口的密钥由部署根密钥派生。
const jiraTestSecret = "jira-secret-for-tests"

// jiraFixture 是一份 Jira admin webhook 投递样例及期望的归一化结果。
type jiraFixture struct {
	occurred time.Time
	payload  jiraPayload
	wantData map[string]any
}

// jiraIssueFixture 构造 Issue 相关事件共用 payload；self 指向 REST API 地址。
func jiraIssueFixture(event string, occurred time.Time) jiraPayload {
	issue := jiraIssue{Key: "PRJ-7", Self: "https://acme.atlassian.net/rest/api/3/issue/10007"}
	issue.Fields.Summary = "Fix login"
	issue.Fields.Project = jiraProject{Key: "PRJ", Name: "Platform"}
	issue.Fields.Status.Name = "In Progress"
	return jiraPayload{
		Timestamp:    occurred.UnixMilli(),
		WebhookEvent: event,
		User:         jiraUser{DisplayName: "Alice"},
		Issue:        issue,
	}
}

// jiraFixtures 是首期支持事件的真实形状 payload，键是期望的归一化事件类型。
var jiraFixtures = map[string]jiraFixture{
	"jira.issue_created": {
		occurred: time.Date(2026, 10, 10, 8, 0, 0, 0, time.UTC),
		payload:  jiraIssueFixture("jira:issue_created", time.Date(2026, 10, 10, 8, 0, 0, 0, time.UTC)),
		wantData: map[string]any{
			"webhook_event": "jira:issue_created", "issue_key": "PRJ-7", "issue_summary": "Fix login",
			"issue_status": "In Progress", "issue_url": "https://acme.atlassian.net/browse/PRJ-7",
			"project_key": "PRJ", "project_name": "Platform", "user": "Alice",
		},
	},
	"jira.issue_updated": {
		occurred: time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC),
		payload:  jiraIssueFixture("jira:issue_updated", time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC)),
		wantData: map[string]any{"issue_key": "PRJ-7", "project_key": "PRJ"},
	},
	"jira.comment_created": {
		occurred: time.Date(2026, 10, 10, 10, 0, 0, 0, time.UTC),
		payload: func() jiraPayload {
			payload := jiraIssueFixture("comment_created", time.Date(2026, 10, 10, 10, 0, 0, 0, time.UTC))
			payload.Comment = jiraComment{ID: "100", Body: "Looks good", Author: jiraUser{DisplayName: "Bob"}}
			return payload
		}(),
		wantData: map[string]any{"issue_key": "PRJ-7", "comment_body": "Looks good"},
	},
	"jira.attachment_created": {
		occurred: time.Date(2026, 10, 10, 11, 0, 0, 0, time.UTC),
		payload: func() jiraPayload {
			payload := jiraIssueFixture("attachment_created", time.Date(2026, 10, 10, 11, 0, 0, 0, time.UTC))
			payload.Attachment = jiraAttachment{ID: "200", Filename: "spec.pdf", Self: "https://acme.atlassian.net/rest/api/3/attachment/200"}
			return payload
		}(),
		wantData: map[string]any{
			"issue_key": "PRJ-7", "attachment_name": "spec.pdf",
			"attachment_url": "https://acme.atlassian.net/rest/api/3/attachment/200",
		},
	},
	"jira.issuelink_created": {
		occurred: time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC),
		payload:  jiraIssueFixture("issuelink_created", time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC)),
		wantData: map[string]any{"issue_key": "PRJ-7", "project_key": "PRJ"},
	},
	"jira.worklog_created": {
		occurred: time.Date(2026, 10, 10, 13, 0, 0, 0, time.UTC),
		payload:  jiraIssueFixture("worklog_created", time.Date(2026, 10, 10, 13, 0, 0, 0, time.UTC)),
		wantData: map[string]any{"issue_key": "PRJ-7", "project_key": "PRJ"},
	},
}

// jiraHeaders 构造一次已签名的 Jira admin webhook 投递头（sha256=<hex> 形态）。
func jiraHeaders(delivery, secret string, body []byte) http.Header {
	headers := http.Header{}
	headers.Set(jiraDeliveryHeader, delivery)
	headers.Set(jiraSignatureHeader, jiraSignatureValue(secret, body))
	return headers
}

// jiraSignatureValue 返回 Jira WebSub 形态的签名头值：sha256=<hex>。
func jiraSignatureValue(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// TestJiraVerify 覆盖 Jira admin webhook 验签：官方 WebSub 的 sha256=<hex> 形态、
// 兼容的裸 hex 形态通过；sha1、错误签名、缺头、非法 hex、空密钥一律拒绝。
func TestJiraVerify(t *testing.T) {
	body := []byte(`{"webhookEvent":"jira:issue_created"}`)
	digest := strings.TrimPrefix(jiraSignatureValue(jiraTestSecret, body), "sha256=")
	for _, tc := range []struct {
		name    string
		secret  string
		header  string
		wantErr bool
	}{
		{"websub sha256", jiraTestSecret, "sha256=" + digest, false},
		{"bare hex", jiraTestSecret, digest, false},
		{"wrong secret", "other-secret", "sha256=" + digest, true},
		{"sha1 rejected", jiraTestSecret, "sha1=" + strings.Repeat("a", 40), true},
		{"invalid hex", jiraTestSecret, "sha256=not-hex", true},
		{"short digest", jiraTestSecret, "sha256=" + strings.Repeat("a", 62), true},
		{"missing header", jiraTestSecret, "", true},
		{"empty secret", "", "sha256=" + digest, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.header != "" {
				headers.Set(jiraSignatureHeader, tc.header)
			}
			err := (jiraProvider{}).Verify(tc.secret, headers, body)
			if tc.wantErr && !errors.Is(err, ErrSignature) {
				t.Fatalf("Verify() = %v, want ErrSignature", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("Verify() = %v", err)
			}
		})
	}
	if err := (jiraProvider{}).Verify(jiraTestSecret, nil, body); !errors.Is(err, ErrSignature) {
		t.Fatalf("nil headers = %v", err)
	}
}

// TestJiraNormalize 断言各事件类型的 type/subject/occurredAt 与扁平 data。
func TestJiraNormalize(t *testing.T) {
	for wantType, fixture := range jiraFixtures {
		t.Run(wantType, func(t *testing.T) {
			body := mustJSON(t, fixture.payload)
			normalized, err := (jiraProvider{}).Normalize(jiraHeaders("delivery-"+wantType, jiraTestSecret, body), body)
			if err != nil {
				t.Fatalf("Normalize() error = %v", err)
			}
			if normalized.Type != wantType || normalized.ID != "delivery-"+wantType || normalized.Subject != "PRJ" {
				t.Fatalf("normalized = %#v", normalized)
			}
			if !normalized.OccurredAt.Equal(fixture.occurred) {
				t.Fatalf("occurredAt = %v, want %v", normalized.OccurredAt, fixture.occurred)
			}
			assertFlatData(t, normalized.Data)
			for key, want := range fixture.wantData {
				if normalized.Data[key] != want {
					t.Fatalf("data[%q] = %#v, want %#v", key, normalized.Data[key], want)
				}
			}
		})
	}
}

// TestJiraNormalizeFallbacks 覆盖缺投递头/时间与顶层 project 的回退：ID 用 body
// hash、OccurredAt 回退服务器时间、subject 回退 payload.project.key。
func TestJiraNormalizeFallbacks(t *testing.T) {
	now := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	fixServerNow(t, now)
	payload := jiraIssueFixture("jira:issue_created", now)
	payload.Timestamp = 0
	payload.Issue = jiraIssue{}
	payload.Project = jiraProject{Key: "OPS", Name: "Operations"}
	body := mustJSON(t, payload)
	normalized, err := (jiraProvider{}).Normalize(http.Header{}, body)
	if err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if len(normalized.ID) != 64 || normalized.Subject != "OPS" || !normalized.OccurredAt.Equal(now) {
		t.Fatalf("fallback = %#v", normalized)
	}
}

// TestJiraNormalizeRejectsInvalidPayloads 覆盖入口应映射为 400 的拒绝路径。
func TestJiraNormalizeRejectsInvalidPayloads(t *testing.T) {
	for _, body := range []string{
		"not-json",
		`{}`,
		`{"webhookEvent":"issue created"}`,
	} {
		if _, err := (jiraProvider{}).Normalize(http.Header{}, []byte(body)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Normalize(%q) error = %v", body, err)
		}
	}
	if _, err := (jiraProvider{}).Normalize(nil, []byte("{}")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil headers = %v", err)
	}
}

// TestJiraCatalogMatchesNormalize 断言 Jira 目录与归一化结果一致，并覆盖首期
// 支持的事件子集（issue/comment/attachment/issuelink/worklog）。
func TestJiraCatalogMatchesNormalize(t *testing.T) {
	catalog := providerCatalog(t, jiraName)
	wantEvents := 0
	for _, family := range jiraEventFamilies {
		wantEvents += len(family.events)
	}
	if len(catalog.Events) != wantEvents {
		t.Fatalf("jira catalog events = %d, want %d", len(catalog.Events), wantEvents)
	}
	fields := catalogFieldIndex(t, catalog)
	for wantType, fixture := range jiraFixtures {
		body := mustJSON(t, fixture.payload)
		normalized, err := (jiraProvider{}).Normalize(jiraHeaders("delivery", jiraTestSecret, body), body)
		if err != nil {
			t.Fatalf("%s: %v", wantType, err)
		}
		assertDataDescribed(t, fields, normalized)
	}
}
