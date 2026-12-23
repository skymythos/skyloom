package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

const (
	connectorRootSecret = "connector-root-secret-for-tests!!"
	connectorWorkspace  = "w"
	connectorID         = "github-com"
)

const connectorPullRequestBody = `{
  "action": "opened",
  "pull_request": {
    "number": 7,
    "title": "Add widget",
    "html_url": "https://github.com/acme/widgets/pull/7",
    "state": "open",
    "user": {"login": "alice"},
    "base": {"ref": "main", "sha": "base-sha"},
    "head": {"ref": "feat/widget", "sha": "head-sha"},
    "updated_at": "2026-10-02T09:00:00Z"
  },
  "repository": {"full_name": "acme/widgets"},
  "sender": {"login": "alice"}
}`

// fakeConnectorEventLookup 是 Connector 目录端口的内存实现。
type fakeConnectorEventLookup struct {
	providers map[string]string
	disabled  map[string]bool
	err       error
}

func (f fakeConnectorEventLookup) ResolveEventConnector(_ context.Context, connectorID string) (string, bool, error) {
	if f.err != nil {
		return "", false, f.err
	}
	provider, ok := f.providers[connectorID]
	if !ok {
		return "", false, nil
	}
	return provider, !f.disabled[connectorID], nil
}

type enabledConnectorWebhookSettings struct{}

func (enabledConnectorWebhookSettings) WebhookSettings(_ context.Context, connectorID string) (ConnectorWebhookSettings, error) {
	return ConnectorWebhookSettings{ConnectorID: connectorID, Enabled: true}, nil
}

type disabledConnectorWebhookSettings struct{}

func (disabledConnectorWebhookSettings) WebhookSettings(_ context.Context, connectorID string) (ConnectorWebhookSettings, error) {
	return ConnectorWebhookSettings{ConnectorID: connectorID}, nil
}

// fakeEventAcceptor 记录入队事件；err 非空时模拟队列错误。
type fakeEventAcceptor struct {
	events []automation.Event
	err    error
}

func (f *fakeEventAcceptor) Accept(_ context.Context, event automation.Event) (automation.EventReceipt, error) {
	if f.err != nil {
		return automation.EventReceipt{}, f.err
	}
	f.events = append(f.events, event)
	return automation.EventReceipt{Event: event, Status: "accepted", Routes: []automation.EventRoute{}}, nil
}

func newConnectorIngressFixture() (ConnectorEventIngress, *fakeEventAcceptor) {
	acceptor := &fakeEventAcceptor{}
	ingress := ConnectorEventIngress{
		Queue: acceptor,
		Connectors: fakeConnectorEventLookup{providers: map[string]string{
			"github-com": "github",
			"gitlab-com": "gitlab",
		}},
		RootSecret: connectorRootSecret,
		Settings:   enabledConnectorWebhookSettings{},
	}
	return ingress, acceptor
}

// signConnectorBody 按入口的派生规则签名一次 GitHub 投递。
func signConnectorBody(t *testing.T, workspace, connectorID, provider string, body []byte) http.Header {
	t.Helper()
	secret, err := GlobalConnectorEventSecret(connectorRootSecret, connectorID, provider)
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Set("X-GitHub-Event", "pull_request")
	headers.Set("X-GitHub-Delivery", "delivery-1")
	headers.Set("X-Hub-Signature-256", githubStyleSignature(secret, body))
	return headers
}

func signWorkspaceConnectorBody(t *testing.T, workspace, connectorID, provider string, body []byte) http.Header {
	t.Helper()
	mac := hmac.New(sha256.New, []byte(connectorRootSecret))
	mac.Write([]byte("connector/" + workspace + ":" + connectorID + ":" + provider))
	secret := hex.EncodeToString(mac.Sum(nil))
	headers := signConnectorBody(t, workspace, connectorID, provider, body)
	headers.Set("X-Hub-Signature-256", githubStyleSignature(secret, body))
	return headers
}

func TestConnectorEventIngressRejectsDisabledWebhook(t *testing.T) {
	ingress, acceptor := newConnectorIngressFixture()
	ingress.Settings = disabledConnectorWebhookSettings{}
	body := []byte(connectorPullRequestBody)
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", signConnectorBody(t, connectorWorkspace, connectorID, "github", body), body).Code; code != http.StatusUnauthorized {
		t.Fatalf("disabled webhook = %d", code)
	}
	if len(acceptor.events) != 0 {
		t.Fatal("disabled webhook accepted event")
	}
}

// githubStyleSignature 返回 sha256=<hex> 形式的 HMAC-SHA256 签名。
func githubStyleSignature(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func postConnectorEvent(ingress ConnectorEventIngress, path string, headers http.Header, body []byte) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader(string(body)))
	for name, values := range headers {
		for _, value := range values {
			request.Header.Add(name, value)
		}
	}
	recorder := httptest.NewRecorder()
	ingress.ServeHTTP(recorder, request)
	return recorder
}

// TestConnectorEventIngressMethodAndPathGuards 覆盖方法与前缀形状：非 POST 是 405，
// 任何不合法路径都是 401（入口不区分路径非法与未知 Connector）。
func TestConnectorEventIngressMethodAndPathGuards(t *testing.T) {
	ingress, _ := newConnectorIngressFixture()
	request := httptest.NewRequest(http.MethodGet, "/hooks/connectors/github-com", nil)
	recorder := httptest.NewRecorder()
	ingress.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d", recorder.Code)
	}
	for _, path := range []string{
		"/hooks/connectors/",
		"/hooks/connectors/w/github-com",
		"/hooks/connectors/w/github-com/extra",
		"/hooks/connectors/w/../github-com",
		"/hooks/connectors/w@bad/github-com",
		"/hooks/connectors/w/" + strings.Repeat("x", 101),
	} {
		headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", []byte(connectorPullRequestBody))
		if code := postConnectorEvent(ingress, path, headers, []byte(connectorPullRequestBody)).Code; code != http.StatusUnauthorized {
			t.Fatalf("%s = %d", path, code)
		}
	}
}

// TestConnectorEventIngressRejectsUnavailableTargets 覆盖未知/禁用 Connector、
// 没有事件适配器的 provider、缺少目录端口与目录查询失败：一律 401 且不入队。
func TestConnectorEventIngressRejectsUnavailableTargets(t *testing.T) {
	for name, lookup := range map[string]ConnectorEventLookup{
		"unknown connector":        fakeConnectorEventLookup{providers: map[string]string{}},
		"disabled connector":       fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}, disabled: map[string]bool{"github-com": true}},
		"provider without adapter": fakeConnectorEventLookup{providers: map[string]string{"github-com": "gitlab"}},
		"lookup failure":           fakeConnectorEventLookup{err: errors.New("database down")},
	} {
		t.Run(name, func(t *testing.T) {
			acceptor := &fakeEventAcceptor{}
			ingress := ConnectorEventIngress{Queue: acceptor, Connectors: lookup, RootSecret: connectorRootSecret, Settings: enabledConnectorWebhookSettings{}}
			headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", []byte(connectorPullRequestBody))
			if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, []byte(connectorPullRequestBody)).Code; code != http.StatusUnauthorized {
				t.Fatalf("status = %d", code)
			}
			if len(acceptor.events) != 0 {
				t.Fatalf("accepted %d events", len(acceptor.events))
			}
		})
	}
	ingress := ConnectorEventIngress{Queue: &fakeEventAcceptor{}, RootSecret: connectorRootSecret, Settings: enabledConnectorWebhookSettings{}}
	headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", []byte(connectorPullRequestBody))
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, []byte(connectorPullRequestBody)).Code; code != http.StatusUnauthorized {
		t.Fatalf("nil lookup = %d", code)
	}
}

// TestConnectorEventIngressRejectsInvalidSignature 覆盖缺签名、用其它工作区密钥签名
// 以及用 flow webhook 域密钥签名：密钥必须在 (workspace, connector, provider) 上隔离。
func TestConnectorEventIngressRejectsInvalidSignature(t *testing.T) {
	ingress, acceptor := newConnectorIngressFixture()
	body := []byte(connectorPullRequestBody)
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", http.Header{}, body).Code; code != http.StatusUnauthorized {
		t.Fatalf("missing signature = %d", code)
	}
	other := signWorkspaceConnectorBody(t, "w2", connectorID, "github", body)
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", other, body).Code; code != http.StatusUnauthorized {
		t.Fatalf("foreign workspace signature = %d", code)
	}
	// flow webhook 的派生消息是 workspace + ":" + "flow/" + definitionID。
	mac := hmac.New(sha256.New, []byte(connectorRootSecret))
	mac.Write([]byte(connectorWorkspace + ":flow/" + connectorID))
	flowHeaders := http.Header{}
	flowHeaders.Set("X-GitHub-Event", "pull_request")
	flowHeaders.Set("X-GitHub-Delivery", "delivery-1")
	flowHeaders.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", flowHeaders, body).Code; code != http.StatusUnauthorized {
		t.Fatalf("flow domain signature = %d", code)
	}
	if len(acceptor.events) != 0 {
		t.Fatalf("accepted %d events", len(acceptor.events))
	}
}

// TestConnectorEventIngressBodyLimit 断言 5MiB 上限之后的 body 返回 413；
// 原始 GitHub payload 可以超过事件队列的 256KiB，但不能无界读入内存。
func TestConnectorEventIngressBodyLimit(t *testing.T) {
	ingress, acceptor := newConnectorIngressFixture()
	body := []byte(strings.Repeat("a", maxConnectorEventIngressBody+1))
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", http.Header{}, body).Code; code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d", code)
	}
	if len(acceptor.events) != 0 {
		t.Fatal("oversized body was accepted")
	}
}

// TestConnectorEventIngressRejectsInvalidPayload 断言验签通过但 payload 非法或缺
// provider 事件头时返回 400，而不是 500 或 401。
func TestConnectorEventIngressRejectsInvalidPayload(t *testing.T) {
	ingress, _ := newConnectorIngressFixture()
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", signConnectorBody(t, connectorWorkspace, connectorID, "github", []byte(`{`)), []byte(`{`)).Code; code != http.StatusBadRequest {
		t.Fatalf("invalid JSON = %d", code)
	}
	secret, err := GlobalConnectorEventSecret(connectorRootSecret, connectorID, "github")
	if err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	headers.Set("X-GitHub-Delivery", "delivery-1")
	headers.Set("X-Hub-Signature-256", githubStyleSignature(secret, []byte(connectorPullRequestBody)))
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, []byte(connectorPullRequestBody)).Code; code != http.StatusBadRequest {
		t.Fatalf("missing event header = %d", code)
	}
}

// TestConnectorEventIngressWithoutRootSecret 断言根密钥未配置或过短时入口不可用（401），
// 与 flow webhook 的“根密钥缺失即入口不可用”语义一致。
func TestConnectorEventIngressWithoutRootSecret(t *testing.T) {
	body := []byte(connectorPullRequestBody)
	for _, root := range []string{"", strings.Repeat("r", 31)} {
		acceptor := &fakeEventAcceptor{}
		ingress := ConnectorEventIngress{Queue: acceptor, Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}}, RootSecret: root, Settings: enabledConnectorWebhookSettings{}}
		headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", body)
		if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, body).Code; code != http.StatusUnauthorized {
			t.Fatalf("root %q = %d", root, code)
		}
		if len(acceptor.events) != 0 {
			t.Fatal("event accepted without a root secret")
		}
	}
}

// TestConnectorEventIngressAcceptsNormalizedEvent 覆盖成功路径：202 且入队事件带
// Connector 来源、归一化类型、subject 与扁平 data。
func TestConnectorEventIngressAcceptsNormalizedEvent(t *testing.T) {
	ingress, acceptor := newConnectorIngressFixture()
	body := []byte(connectorPullRequestBody)
	recorder := postConnectorEvent(ingress, "/hooks/connectors/github-com", signConnectorBody(t, connectorWorkspace, connectorID, "github", body), body)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil || response["eventId"] != "delivery-1" {
		t.Fatalf("response = %s, err = %v", recorder.Body.String(), err)
	}
	if len(acceptor.events) != 1 {
		t.Fatalf("accepted %d events", len(acceptor.events))
	}
	event := acceptor.events[0]
	if event.WorkspaceID != GlobalConnectorEventScope || event.Source != "connector:github:github-com" || event.Type != "github.pull_request.opened" || event.Subject != "acme/widgets" || event.DeliveryDigest != ConnectorEventSecretFingerprint(string(body)) {
		t.Fatalf("event = %#v", event)
	}
	raw, _ := json.Marshal(event.Data)
	if !strings.Contains(string(raw), `"number":7`) || !strings.Contains(string(raw), `"head_branch":"feat/widget"`) {
		t.Fatalf("data = %s", raw)
	}
}

// TestConnectorEventIngressMapsQueueErrors 断言事件队列的稳定错误映射为 409/400，
// 未知错误按 500 处理；同名事件重投由队列的幂等语义决定，而不是入口。
func TestConnectorEventIngressMapsQueueErrors(t *testing.T) {
	body := []byte(connectorPullRequestBody)
	headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", body)
	for name, tc := range map[string]struct {
		err  error
		code int
	}{
		"conflict":    {ErrConflict, http.StatusConflict},
		"invalid":     {ErrInvalid, http.StatusBadRequest},
		"infra error": {errors.New("pool closed"), http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			ingress := ConnectorEventIngress{
				Queue:      &fakeEventAcceptor{err: tc.err},
				Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
				RootSecret: connectorRootSecret,
				Settings:   enabledConnectorWebhookSettings{},
			}
			if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, body).Code; code != tc.code {
				t.Fatalf("status = %d, want %d", code, tc.code)
			}
		})
	}
}

func TestConnectorEventSourcesUseOnlyCurrentProviders(t *testing.T) {
	for _, source := range []string{"connector:github:github-com", "connector:linear:linear-com", "connector:jira:jira-com", "manual:member", "release"} {
		if !supportedEventSource(source) {
			t.Fatalf("current source rejected: %s", source)
		}
	}
	q := &EventQueue{}
	for _, source := range []string{"connector:lark:platform-bot-test", "connector:unknown:site", "connector:github"} {
		if supportedEventSource(source) {
			t.Fatalf("unsupported source admitted: %s", source)
		}
		if _, err := q.Accept(t.Context(), automation.Event{Source: source}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("unsupported source: %v", err)
		}
	}
}

type connectorVerificationRecord struct {
	workspace, connector, provider, fingerprint string
}

// fakeConnectorEventEvidence 记录入口写入的配置验证标记，不依赖 Postgres。
type fakeConnectorEventEvidence struct {
	records []connectorVerificationRecord
	err     error
}

func (f *fakeConnectorEventEvidence) RecordConnectorEventVerification(_ context.Context, workspaceID, connectorID, provider, secretFingerprint string) error {
	if f.err != nil {
		return f.err
	}
	f.records = append(f.records, connectorVerificationRecord{workspaceID, connectorID, provider, secretFingerprint})
	return nil
}

// TestConnectorEventIngressRecordsVerificationEvidence 断言一次成功验签且有内容的
// 投递会记录当前派生密钥指纹；指纹由入口计算，与 provider/connector/workspace 绑定。
func TestConnectorEventIngressRecordsVerificationEvidence(t *testing.T) {
	acceptor := &fakeEventAcceptor{}
	evidence := &fakeConnectorEventEvidence{}
	ingress := ConnectorEventIngress{
		Queue:      acceptor,
		Evidence:   evidence,
		Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
		RootSecret: connectorRootSecret,
		Settings:   enabledConnectorWebhookSettings{},
	}
	body := []byte(connectorPullRequestBody)
	recorder := postConnectorEvent(ingress, "/hooks/connectors/github-com", signConnectorBody(t, connectorWorkspace, connectorID, "github", body), body)
	if recorder.Code != http.StatusAccepted || len(acceptor.events) != 1 {
		t.Fatalf("status = %d, events = %d", recorder.Code, len(acceptor.events))
	}
	secret, err := GlobalConnectorEventSecret(connectorRootSecret, connectorID, "github")
	if err != nil {
		t.Fatal(err)
	}
	want := connectorVerificationRecord{GlobalConnectorEventScope, connectorID, "github", ConnectorEventSecretFingerprint(secret)}
	if len(evidence.records) != 1 || evidence.records[0] != want {
		t.Fatalf("evidence = %#v, want %#v", evidence.records, want)
	}
}

// TestConnectorEventIngressPingVerifiesWithoutEnqueue 断言 GitHub ping 的真实 payload
// 可以记录验证标记并返回 202，但不会进入事件队列。
func TestConnectorEventIngressPingVerifiesWithoutEnqueue(t *testing.T) {
	acceptor := &fakeEventAcceptor{}
	evidence := &fakeConnectorEventEvidence{}
	ingress := ConnectorEventIngress{
		Queue:      acceptor,
		Evidence:   evidence,
		Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
		RootSecret: connectorRootSecret,
		Settings:   enabledConnectorWebhookSettings{},
	}
	body := []byte(`{"zen":"Keep it logically awesome.","hook_id":42}`)
	headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", body)
	headers.Set("X-GitHub-Event", "ping")
	recorder := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, body)
	if recorder.Code != http.StatusAccepted {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if len(acceptor.events) != 0 {
		t.Fatalf("ping was enqueued: %#v", acceptor.events)
	}
	if len(evidence.records) != 1 || evidence.records[0].provider != "github" {
		t.Fatalf("evidence = %#v", evidence.records)
	}
	if !strings.Contains(recorder.Body.String(), `"status":"verified"`) {
		t.Fatalf("body = %s", recorder.Body.String())
	}
}

// TestConnectorEventIngressRejectsMeaninglessPayloads 断言空 body、{} 与 null 即使
// 签名正确也不会被记录为“配置已验证”，也不会入队。
func TestConnectorEventIngressRejectsMeaninglessPayloads(t *testing.T) {
	for _, body := range [][]byte{nil, []byte(`{}`), []byte(`null`), []byte(`{ }`)} {
		acceptor := &fakeEventAcceptor{}
		evidence := &fakeConnectorEventEvidence{}
		ingress := ConnectorEventIngress{
			Queue:      acceptor,
			Evidence:   evidence,
			Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
			RootSecret: connectorRootSecret,
			Settings:   enabledConnectorWebhookSettings{},
		}
		headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", body)
		if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, body).Code; code != http.StatusBadRequest {
			t.Fatalf("body %q = %d, want 400", body, code)
		}
		if len(acceptor.events) != 0 || len(evidence.records) != 0 {
			t.Fatalf("body %q recorded evidence=%d events=%d", body, len(evidence.records), len(acceptor.events))
		}
	}
}

// TestConnectorEventIngressDoesNotRecordFailedSignature 断言验签失败不写验证标记。
func TestConnectorEventIngressDoesNotRecordFailedSignature(t *testing.T) {
	evidence := &fakeConnectorEventEvidence{}
	ingress := ConnectorEventIngress{
		Queue:      &fakeEventAcceptor{},
		Evidence:   evidence,
		Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
		RootSecret: connectorRootSecret,
		Settings:   enabledConnectorWebhookSettings{},
	}
	body := []byte(connectorPullRequestBody)
	headers := signWorkspaceConnectorBody(t, "other-workspace", connectorID, "github", body)
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, body).Code; code != http.StatusUnauthorized {
		t.Fatalf("status = %d", code)
	}
	if len(evidence.records) != 0 {
		t.Fatalf("failed signature recorded evidence: %#v", evidence.records)
	}
}

// 验证回执必须以持久化成功为前提；缺失端口或写入故障都让 provider 重试。
func TestConnectorEventIngressPingRequiresPersistedEvidence(t *testing.T) {
	for name, evidence := range map[string]ConnectorEventEvidence{
		"missing dependency": nil,
		"write failure":      &fakeConnectorEventEvidence{err: errors.New("verification unavailable")},
	} {
		t.Run(name, func(t *testing.T) {
			acceptor := &fakeEventAcceptor{}
			ingress := ConnectorEventIngress{Queue: acceptor, Evidence: evidence,
				Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
				RootSecret: connectorRootSecret, Settings: enabledConnectorWebhookSettings{}}
			body := []byte(`{"zen":"Keep it logically awesome.","hook_id":42}`)
			headers := signConnectorBody(t, connectorWorkspace, connectorID, "github", body)
			headers.Set("X-GitHub-Event", "ping")
			recorder := postConnectorEvent(ingress, "/hooks/connectors/github-com", headers, body)
			if recorder.Code != http.StatusServiceUnavailable || strings.Contains(recorder.Body.String(), "verified") {
				t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
			}
			if len(acceptor.events) != 0 {
				t.Fatalf("failed ping was enqueued: %#v", acceptor.events)
			}
		})
	}
}

// TestConnectorEventIngressEvidenceFailureDoesNotDropEvent 断言证据表写入失败不阻断
// 已验签事件入队；就绪查询仍保持 fail-closed，下一次投递可以重试记录。
func TestConnectorEventIngressEvidenceFailureDoesNotDropEvent(t *testing.T) {
	acceptor := &fakeEventAcceptor{}
	ingress := ConnectorEventIngress{
		Queue:      acceptor,
		Evidence:   &fakeConnectorEventEvidence{err: errors.New("verification table unavailable")},
		Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
		RootSecret: connectorRootSecret,
		Settings:   enabledConnectorWebhookSettings{},
	}
	body := []byte(connectorPullRequestBody)
	if code := postConnectorEvent(ingress, "/hooks/connectors/github-com", signConnectorBody(t, connectorWorkspace, connectorID, "github", body), body).Code; code != http.StatusAccepted {
		t.Fatalf("status = %d", code)
	}
	if len(acceptor.events) != 1 {
		t.Fatalf("events = %d", len(acceptor.events))
	}
}
