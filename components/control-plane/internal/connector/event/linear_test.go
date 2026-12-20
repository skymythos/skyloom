package connevent

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// linearTestSecret 是单测使用的派生密钥；真实入口的密钥由部署根密钥派生。
const linearTestSecret = "linear-secret-for-tests"

// linearFixture 是一份 Linear 投递样例及期望的归一化结果。
type linearFixture struct {
	resource string
	action   string
	subject  string
	payload  linearPayload
	wantData map[string]any
}

// linearFixtures 是各受支持 Linear 资源的真实形状 payload（只保留归一化用到的字段），
// 键是期望的归一化事件类型。
var linearFixtures = map[string]linearFixture{
	"linear.issue.create": {
		resource: "Issue", action: "create", subject: "ENG",
		payload: linearPayload{
			Action: "create", Type: "Issue", CreatedAt: "2026-10-10T08:00:00.000Z", URL: "https://linear.app/acme/issue/ENG-1",
			Actor: linearPerson{Name: "Alice"},
			Data: linearData{
				Identifier: "ENG-1", Title: "Fix login", URL: "https://linear.app/acme/issue/ENG-1", Description: "Body",
				State: &linearState{Name: "In Progress"}, Team: &linearTeam{Key: "ENG"}, Assignee: &linearPerson{Name: "Bob"},
			},
		},
		wantData: map[string]any{
			"action": "create", "resource": "issue", "actor": "Alice", "url": "https://linear.app/acme/issue/ENG-1",
			"issue_identifier": "ENG-1", "issue_title": "Fix login", "issue_url": "https://linear.app/acme/issue/ENG-1",
			"issue_state": "In Progress", "team": "ENG", "assignee": "Bob", "issue_description": "Body",
		},
	},
	"linear.comment.create": {
		resource: "Comment", action: "create", subject: "ENG",
		payload: linearPayload{
			Action: "create", Type: "Comment", CreatedAt: "2026-10-10T09:00:00.000Z", URL: "https://linear.app/acme/issue/ENG-1#comment",
			Actor: linearPerson{Name: "Carol"},
			Data: linearData{
				Body: "Looks good", Issue: &linearIssueRef{Identifier: "ENG-1", Title: "Fix login", URL: "https://linear.app/acme/issue/ENG-1", Team: &linearTeam{Key: "ENG"}},
			},
		},
		wantData: map[string]any{
			"action": "create", "resource": "comment", "actor": "Carol", "url": "https://linear.app/acme/issue/ENG-1#comment",
			"issue_identifier": "ENG-1", "issue_title": "Fix login", "issue_url": "https://linear.app/acme/issue/ENG-1", "comment_body": "Looks good",
		},
	},
	"linear.project.update": {
		resource: "Project", action: "update",
		payload: linearPayload{
			Action: "update", Type: "Project", CreatedAt: "2026-10-10T10:00:00.000Z", URL: "https://linear.app/acme/project/roadmap",
			Actor: linearPerson{Name: "Dave"},
			Data:  linearData{Name: "Roadmap", State: &linearState{Name: "started"}, URL: "https://linear.app/acme/project/roadmap", Description: "Plan"},
		},
		wantData: map[string]any{
			"action": "update", "resource": "project", "actor": "Dave", "url": "https://linear.app/acme/project/roadmap",
			"project_name": "Roadmap", "project_state": "started", "project_url": "https://linear.app/acme/project/roadmap", "project_description": "Plan",
		},
	},
	"linear.cycle.remove": {
		resource: "Cycle", action: "remove",
		payload: linearPayload{Action: "remove", Type: "Cycle", CreatedAt: "2026-10-10T11:00:00.000Z", Actor: linearPerson{Name: "Alice"}, Data: linearData{Name: "Sprint 4", Number: 4}},
		wantData: map[string]any{
			"action": "remove", "resource": "cycle", "actor": "Alice", "cycle_name": "Sprint 4", "cycle_number": 4,
		},
	},
	"linear.document.update": {
		resource: "Document", action: "update",
		payload: linearPayload{Action: "update", Type: "Document", CreatedAt: "2026-10-10T12:00:00.000Z", Actor: linearPerson{Name: "Bob"}, Data: linearData{Title: "Spec", URL: "https://linear.app/acme/document/spec"}},
		wantData: map[string]any{
			"action": "update", "resource": "document", "actor": "Bob", "document_title": "Spec", "document_url": "https://linear.app/acme/document/spec",
		},
	},
	"linear.issuelabel.create": {
		resource: "IssueLabel", action: "create",
		payload: linearPayload{Action: "create", Type: "IssueLabel", CreatedAt: "2026-10-10T13:00:00.000Z", Actor: linearPerson{Name: "Carol"}, Data: linearData{Name: "Bug"}},
		wantData: map[string]any{
			"action": "create", "resource": "issuelabel", "actor": "Carol", "label_name": "Bug",
		},
	},
}

// linearHeaders 构造一次已签名且时间戳在窗口内的 Linear 投递头。
func linearHeaders(event, delivery string, occurred time.Time, secret string, body []byte) http.Header {
	headers := http.Header{}
	headers.Set(linearEventHeader, event)
	headers.Set(linearDeliveryHeader, delivery)
	headers.Set(linearTimestampHeader, fmt.Sprintf("%d", occurred.UnixMilli()))
	headers.Set(linearSignatureHeader, linearSignature(secret, body))
	return headers
}

// linearSignature 返回 Linear 格式的签名头值：HMAC-SHA256(raw body) 的裸 hex。
func linearSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

// fixServerNow 把包级 serverNow 固定到指定时间，测试结束后恢复。
func fixServerNow(t *testing.T, now time.Time) {
	t.Helper()
	previous := serverNow
	serverNow = func() time.Time { return now }
	t.Cleanup(func() { serverNow = previous })
}

// TestLinearVerify 覆盖 Linear 验签与 ±60s 重放窗口：有效签名通过，错误签名、
// 缺头、非法 hex、时间戳缺失/越界一律返回 ErrSignature。
func TestLinearVerify(t *testing.T) {
	now := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	fixServerNow(t, now)
	provider := linearProvider{}
	body := []byte(`{"action":"create","type":"Issue"}`)
	valid := linearHeaders("Issue", "delivery-1", now.Add(-30*time.Second), linearTestSecret, body)
	if err := provider.Verify(linearTestSecret, valid, body); err != nil {
		t.Fatalf("valid delivery failed: %v", err)
	}
	for name, headers := range map[string]http.Header{
		"stale timestamp":   linearHeaders("Issue", "delivery-2", now.Add(-linearTimestampWindow-time.Second), linearTestSecret, body),
		"future timestamp":  linearHeaders("Issue", "delivery-3", now.Add(linearTimestampWindow+time.Second), linearTestSecret, body),
		"missing signature": {},
		"missing timestamp": withoutHeader(valid, linearTimestampHeader),
		"invalid hex":       withHeader(valid, linearSignatureHeader, "not-hex"),
		"short digest":      withHeader(valid, linearSignatureHeader, strings.Repeat("a", 62)),
		"wrong secret":      valid,
	} {
		t.Run(name, func(t *testing.T) {
			secret := linearTestSecret
			if name == "wrong secret" {
				secret = "other-secret"
			}
			if err := provider.Verify(secret, headers, body); !errors.Is(err, ErrSignature) {
				t.Fatalf("Verify() = %v, want ErrSignature", err)
			}
		})
	}
	if err := provider.Verify("", valid, body); !errors.Is(err, ErrSignature) {
		t.Fatalf("empty secret = %v", err)
	}
	if err := provider.Verify(linearTestSecret, nil, body); !errors.Is(err, ErrSignature) {
		t.Fatalf("nil headers = %v", err)
	}
}

// TestLinearNormalize 断言各资源的 type、subject、occurredAt 与扁平 data；data 键名
// 是触发器参数映射的公开契约，必须与 Catalog 保持一致。
func TestLinearNormalize(t *testing.T) {
	now := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	fixServerNow(t, now)
	for wantType, fixture := range linearFixtures {
		t.Run(wantType, func(t *testing.T) {
			body := mustJSON(t, fixture.payload)
			headers := linearHeaders(fixture.resource, "delivery-"+wantType, now, linearTestSecret, body)
			normalized, err := (linearProvider{}).Normalize(headers, body)
			if err != nil {
				t.Fatalf("Normalize() error = %v", err)
			}
			if normalized.Type != wantType || normalized.ID != "delivery-"+wantType || normalized.Subject != fixture.subject {
				t.Fatalf("normalized = %#v", normalized)
			}
			if !normalized.OccurredAt.Equal(mustParseTime(t, fixture.payload.CreatedAt)) {
				t.Fatalf("occurredAt = %v", normalized.OccurredAt)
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

// TestLinearNormalizeFallbacks 覆盖缺少投递头/时间的回退：ID 用 body hash、
// OccurredAt 回退 webhookTimestamp 再回退服务器时间、resource 回退 Linear-Event。
func TestLinearNormalizeFallbacks(t *testing.T) {
	now := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	fixServerNow(t, now)
	payload := linearFixtures["linear.issue.create"].payload
	payload.CreatedAt = ""
	payload.WebhookTimestamp = now.Add(-2 * time.Hour).UnixMilli()
	payload.Type = ""
	body := mustJSON(t, payload)
	headers := http.Header{}
	headers.Set(linearEventHeader, "Issue")
	normalized, err := (linearProvider{}).Normalize(headers, body)
	if err != nil {
		t.Fatalf("Normalize() error = %v", err)
	}
	if normalized.Type != "linear.issue.create" || len(normalized.ID) != 64 {
		t.Fatalf("fallback = %#v", normalized)
	}
	if !normalized.OccurredAt.Equal(time.UnixMilli(payload.WebhookTimestamp).UTC()) {
		t.Fatalf("occurredAt = %v", normalized.OccurredAt)
	}
	payload.WebhookTimestamp = 0
	body = mustJSON(t, payload)
	normalized, err = (linearProvider{}).Normalize(headers, body)
	if err != nil || !normalized.OccurredAt.Equal(now) {
		t.Fatalf("server time fallback = %#v, %v", normalized, err)
	}
}

// TestLinearNormalizeRejectsInvalidPayloads 覆盖入口应映射为 400 的拒绝路径。
func TestLinearNormalizeRejectsInvalidPayloads(t *testing.T) {
	now := time.Now().UTC()
	fixServerNow(t, now)
	headers := linearHeaders("Issue", "delivery-1", now, linearTestSecret, []byte("{}"))
	for _, body := range []string{
		"not-json",
		`{"type":"Issue"}`,
		`{"action":"create","type":"Issue Extra"}`,
	} {
		if _, err := (linearProvider{}).Normalize(headers, []byte(body)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Normalize(%q) error = %v", body, err)
		}
	}
	if _, err := (linearProvider{}).Normalize(http.Header{}, []byte(`{"action":"create"}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing resource/header error = %v", err)
	}
	if _, err := (linearProvider{}).Normalize(nil, []byte("{}")); !errors.Is(err, ErrInvalid) {
		t.Fatalf("nil headers = %v", err)
	}
}

// TestLinearCatalogMatchesNormalize 断言 Linear 目录与归一化结果一致：fixture 的
// type 可选、data 的每个键都在目录字段里，且目录覆盖 6 个资源 × 3 个 action。
func TestLinearCatalogMatchesNormalize(t *testing.T) {
	catalog := providerCatalog(t, linearName)
	if len(catalog.Events) != len(linearEventFamilies)*len(linearEventActions) {
		t.Fatalf("linear catalog events = %d", len(catalog.Events))
	}
	fields := catalogFieldIndex(t, catalog)
	now := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	fixServerNow(t, now)
	for wantType, fixture := range linearFixtures {
		body := mustJSON(t, fixture.payload)
		normalized, err := (linearProvider{}).Normalize(linearHeaders(fixture.resource, "delivery", now, linearTestSecret, body), body)
		if err != nil {
			t.Fatalf("%s: %v", wantType, err)
		}
		names, ok := fields[normalized.Type]
		if !ok {
			t.Fatalf("%s: normalized type %q is not in the catalog", wantType, normalized.Type)
		}
		for key := range normalized.Data {
			if !names[key] {
				t.Fatalf("%s: data field %q is not described by the catalog", wantType, key)
			}
		}
	}
}

// withoutHeader/withHeader 复制请求头，避免用例之间互相污染。
func withoutHeader(source http.Header, name string) http.Header {
	headers := source.Clone()
	headers.Del(name)
	return headers
}

func withHeader(source http.Header, name, value string) http.Header {
	headers := source.Clone()
	headers.Set(name, value)
	return headers
}
