package agentsservice

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	custom "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/custom"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
	customconnectortest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/customconnectortest"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

type nativeOAuthExchange struct{ refreshes int }

func (*nativeOAuthExchange) Exchange(context.Context, custom.Connector, string, string, string, string) (custom.TokenGrant, error) {
	return custom.TokenGrant{AccessToken: "expired-access", RefreshToken: "rotating-refresh", Scopes: []string{"chat:write"}, ExpiresAt: new(time.Now().Add(-time.Hour))}, nil
}
func (e *nativeOAuthExchange) Refresh(context.Context, custom.Connector, string, string, string) (custom.TokenGrant, error) {
	e.refreshes++
	return custom.TokenGrant{AccessToken: "fresh-user-access", RefreshToken: "next-refresh", Scopes: []string{"chat:write"}, ExpiresAt: new(time.Now().Add(time.Hour))}, nil
}

func TestOAuthNativeNotificationUsesExecutorRefreshAndRevocation(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"result": "conclusion"})
	admin := principal(iam.WorkspaceAdmin)
	admin.SubjectID = "admin"
	admin.Roles = []iam.Role{iam.RoleSystemAdmin}
	owner := principal(iam.WorkspaceMember)
	exchange := &nativeOAuthExchange{}
	source, err := custom.New(custom.Config{Repository: customconnectortest.NewMemoryRepository(), Cipher: q.Connections.Cipher, Exchanger: exchange, PublicBaseURL: "https://console.example"})
	if err != nil {
		t.Fatal(err)
	}
	secret := "client-secret"
	if _, err = source.Save(t.Context(), admin, custom.SaveRequest{Connector: custom.Connector{ID: "native-app", WorkspaceID: "w", Name: "Native app", EnvironmentName: "NATIVE_TOKEN", AuthorizationURL: "https://slack.com/oauth/v2/authorize", TokenURL: "https://slack.com/api/oauth.v2.access", ClientID: "client", Scopes: []string{"chat:write"}, NotificationOrigins: []string{"https://slack.com"}, Exposed: true}, ClientSecret: &secret}); err != nil {
		t.Fatal(err)
	}
	q.Connections.OAuth = source
	authorize := func(p iam.Principal) {
		t.Helper()
		redirect, err := source.Begin(t.Context(), p, custom.BeginRequest{WorkspaceID: "w", ConnectorID: "native-app", ReturnTo: "/w/w/connectors"})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(redirect.URL)
		if _, err = source.Finish(t.Context(), custom.OAuthCallback{State: u.Query().Get("state"), Code: "authorization-code"}); err != nil {
			t.Fatal(err)
		}
	}
	authorize(admin)
	c, err := q.Connections.Resolve(t.Context(), admin, "w", binding.ConnectionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.URL = "https://slack.com/api/chat.postMessage"
	c.AuthType = "oauth2"
	c.OAuthConnectorID = "native-app"
	c.MessageFormat = "slack_api"
	c.ReceiverID = "C1"
	c.MessageTemplate = "{{status}} {{data.result}}"
	c, err = q.Connections.Save(t.Context(), admin, notifications.SaveRequest{Connection: c, ExpectedRevision: c.Revision})
	if err != nil {
		t.Fatal(err)
	}
	binding.ConnectionRevision = c.Revision
	def := definition()
	def.Notifications = []automation.Notification{binding.Notification}
	if _, err = q.Service.notificationSnapshots(t.Context(), owner, def); err != nil {
		t.Fatal("configuration unexpectedly required personal authorization", err)
	}
	if err = q.Service.authorizeNotifications(t.Context(), owner, "w", []automation.NotificationSnapshot{binding}); !errors.Is(err, ErrForbidden) {
		t.Fatal("administrator authorization was borrowed", err)
	}
	authorize(owner)
	if _, err = q.Service.notificationSnapshots(t.Context(), owner, def); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Accept(t.Context(), notificationFixtureEvent("oauth-native", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	var stored string
	if err = q.Store.Pool.QueryRow(t.Context(), `SELECT body::text FROM cowork_event_deliveries`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "sensitive") || strings.Contains(stored, "access") || strings.Contains(stored, "refresh") {
		t.Fatal("native queue retained non-exported data or OAuth secrets")
	}
	calls := 0
	q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if r.Header.Get("Authorization") != "Bearer fresh-user-access" || body["channel"] != "C1" || body["text"] != "succeeded done" {
			t.Fatal("wrong executor credential or native payload")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":true}`))}, nil
	})}
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if exchange.refreshes != 1 {
		t.Fatal("expired OAuth credential was not refreshed once")
	}
	if _, err = q.Accept(t.Context(), notificationFixtureEvent("oauth-revoked", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	statuses, err := source.Status(t.Context(), owner, "w")
	if err != nil || len(statuses) != 1 {
		t.Fatal(err)
	}
	if _, err = source.Revoke(t.Context(), owner, "w", "native-app", statuses[0].Revision); err != nil {
		t.Fatal(err)
	}
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil {
		t.Fatal(err)
	}
	dead, delivered := 0, 0
	for _, row := range rows {
		if row["status"] == "dead" && row["lastError"] == "authentication_failed" {
			dead++
		}
		if row["status"] == "delivered" {
			delivered++
		}
	}
	if calls != 1 || dead != 1 || delivered != 1 {
		t.Fatal("revocation did not stop native delivery")
	}
}

func TestNotificationDefinitionConflictStopsDelivery(t *testing.T) {
	result := connectionFailure(fmt.Errorf("application definition changed: %w", notifications.ErrConflict))
	if result.status != "dead" || result.reason != "connection_unavailable" {
		t.Fatal("obsolete application definition was retried", result)
	}
}

func TestLarkWebhookUsesNativeTemplateAndProviderSignature(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"result": "conclusion"})
	admin := principal(iam.WorkspaceAdmin)
	c, err := q.Connections.Resolve(t.Context(), admin, "w", binding.ConnectionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.MessageFormat = "lark_webhook"
	c.AuthType = "lark_signature"
	c.MessageTemplate = "结果：{{data.result}}"
	secret := "provider-signing-secret"
	c, err = q.Connections.Save(t.Context(), admin, notifications.SaveRequest{Connection: c, ExpectedRevision: c.Revision, Secret: &secret})
	if err != nil {
		t.Fatal(err)
	}
	binding.ConnectionRevision = c.Revision
	if _, err = q.Accept(t.Context(), notificationFixtureEvent("lark-native", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		timestamp, ok := body["timestamp"].(string)
		if !ok {
			t.Fatal("missing Lark timestamp")
		}
		mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
		if body["sign"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) || r.Header.Get("X-Cowork-Signature") != "" || body["msg_type"] != "text" || body["content"].(map[string]any)["text"] != "结果：done" {
			t.Fatal("invalid native Lark signature or message")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0}`))}, nil
	})}
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || rows[0]["status"] != "delivered" {
		t.Fatal(err)
	}
}
