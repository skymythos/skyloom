package agentsservice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// postgresConnectorIngress 返回基于隔离 Postgres 库的真实事件队列入口。
func postgresConnectorIngress(t *testing.T) (ConnectorEventIngress, *EventQueue) {
	t.Helper()
	queue := eventQueueFixture(t)
	return ConnectorEventIngress{
		Queue:      queue,
		Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}},
		RootSecret: connectorRootSecret,
		Settings:   enabledConnectorWebhookSettings{},
	}, queue
}

// signedConnectorRequest 构造一次带指定 delivery id 的已签名 GitHub 投递。
func signedConnectorRequest(t *testing.T, workspace, connectorID, delivery string, body []byte) *http.Request {
	t.Helper()
	secret, err := GlobalConnectorEventSecret(connectorRootSecret, connectorID, "github")
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/hooks/connectors/"+connectorID, strings.NewReader(string(body)))
	request.Header.Set("X-GitHub-Event", "pull_request")
	request.Header.Set("X-GitHub-Delivery", delivery)
	request.Header.Set("X-Hub-Signature-256", githubStyleSignature(secret, body))
	return request
}

// withConnectorIngress 用真实入口处理一次请求。
func withConnectorIngress(t *testing.T, ingress ConnectorEventIngress, workspace, connectorID, delivery string, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	ingress.ServeHTTP(recorder, signedConnectorRequest(t, workspace, connectorID, delivery, body))
	return recorder
}

// connectorEventRows 返回某个 Connector 来源在 cowork_events 中的行数。
func connectorEventRows(t *testing.T, queue *EventQueue, workspace string) int {
	t.Helper()
	var count int
	if err := queue.Store.Pool.QueryRow(t.Context(), `SELECT count(*) FROM cowork_events WHERE workspace_id=$1 AND source=$2`, workspace, "connector:github:github-com").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// TestPostgresConnectorEventIngressAcceptsAndIsIdempotent 覆盖正确签名 202 且事件落库、
// 同一 delivery 重投幂等、同 ID 不同 body 409；幂等由 cowork_events 的
// PK(workspace,source,id)+digest 保证，入口只做错误映射。
func TestPostgresConnectorEventIngressAcceptsAndIsIdempotent(t *testing.T) {
	ingress, queue := postgresConnectorIngress(t)
	body := []byte(connectorPullRequestBody)
	if code := withConnectorIngress(t, ingress, "w", "github-com", "delivery-pg-1", body).Code; code != http.StatusAccepted {
		t.Fatalf("valid delivery = %d", code)
	}
	if rows := connectorEventRows(t, queue, GlobalConnectorEventScope); rows != 1 {
		t.Fatalf("cowork_events rows = %d, want 1", rows)
	}
	var raw []byte
	if err := queue.Store.Pool.QueryRow(t.Context(), `SELECT body FROM cowork_events WHERE workspace_id='__connector_global__' AND source='connector:github:github-com' AND id='delivery-pg-1'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var stored automation.Event
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.WorkspaceID != GlobalConnectorEventScope || stored.Source != "connector:github:github-com" || stored.Type != "github.pull_request.opened" || stored.Subject != "acme/widgets" || stored.Data["number"] != float64(7) {
		t.Fatalf("stored event = %#v", stored)
	}
	firstReceived := stored.ReceivedAt
	if code := withConnectorIngress(t, ingress, "w", "github-com", "delivery-pg-1", body).Code; code != http.StatusAccepted {
		t.Fatalf("duplicate delivery = %d", code)
	}
	if rows := connectorEventRows(t, queue, GlobalConnectorEventScope); rows != 1 {
		t.Fatalf("duplicate created rows = %d", rows)
	}
	receipt, err := queue.Receipt(t.Context(), GlobalConnectorEventScope, "connector:github:github-com", "delivery-pg-1")
	if err != nil || receipt.Status != "accepted" || !receipt.Event.ReceivedAt.Equal(firstReceived) {
		t.Fatalf("receipt = %#v, %v", receipt, err)
	}
	other := []byte(strings.Replace(connectorPullRequestBody, "Add widget", "Changed widget", 1))
	if code := withConnectorIngress(t, ingress, "w", "github-com", "delivery-pg-1", other).Code; code != http.StatusConflict {
		t.Fatalf("same id different body = %d", code)
	}
	if rows := connectorEventRows(t, queue, GlobalConnectorEventScope); rows != 1 {
		t.Fatalf("conflict changed rows to %d", rows)
	}
}

// 旧工作区路径和密钥都不能访问全局入口。
func TestPostgresConnectorEventIngressRejectsWorkspaceCredentials(t *testing.T) {
	ingress, queue := postgresConnectorIngress(t)
	body := []byte(connectorPullRequestBody)
	request := signedConnectorRequest(t, "w", "github-com", "delivery-old", body)
	request.URL.Path = "/hooks/connectors/w/github-com"
	recorder := httptest.NewRecorder()
	ingress.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("old path = %d", recorder.Code)
	}
	request = signedConnectorRequest(t, "w", "github-com", "delivery-old", body)
	request.Header = signWorkspaceConnectorBody(t, "w", "github-com", "github", body)
	recorder = httptest.NewRecorder()
	ingress.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("old secret = %d", recorder.Code)
	}
	if rows := connectorEventRows(t, queue, GlobalConnectorEventScope); rows != 0 {
		t.Fatalf("old credentials stored %d rows", rows)
	}
}

// TestPostgresConnectorEventIngressRejectsDisabledConnector 覆盖禁用 Connector：
// 入口 401 且不落库（鉴权失败发生在入队之前）。
func TestPostgresConnectorEventIngressRejectsDisabledConnector(t *testing.T) {
	queue := eventQueueFixture(t)
	ingress := ConnectorEventIngress{
		Queue:      queue,
		Connectors: fakeConnectorEventLookup{providers: map[string]string{"github-com": "github"}, disabled: map[string]bool{"github-com": true}},
		RootSecret: connectorRootSecret,
		Settings:   enabledConnectorWebhookSettings{},
	}
	body := []byte(connectorPullRequestBody)
	if code := withConnectorIngress(t, ingress, "w", "github-com", "delivery-pg-disabled", body).Code; code != http.StatusUnauthorized {
		t.Fatalf("disabled connector = %d", code)
	}
	if rows := connectorEventRows(t, queue, GlobalConnectorEventScope); rows != 0 {
		t.Fatalf("disabled connector stored %d rows", rows)
	}
}
