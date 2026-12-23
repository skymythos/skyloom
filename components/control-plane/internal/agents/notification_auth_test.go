package agentsservice

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
)

func TestNotificationAuthenticationAndBusinessResultReachTheQueue(t *testing.T) {
	for _, auth := range []string{"bearer", "header", "basic", "none"} {
		t.Run(auth, func(t *testing.T) {
			q := eventQueueFixture(t)
			binding := installNotificationConnection(t, q, nil)
			c, err := q.Connections.Resolve(t.Context(), principal(iam.WorkspaceAdmin), "w", binding.ConnectionID, 0)
			if err != nil {
				t.Fatal(err)
			}
			c.AuthType, c.ResponseType = auth, "slack"
			c.URL = "https://hooks.example/private-token?token=query-token"
			secret := "token-or-password"
			if auth == "header" {
				c.HeaderName = "X-Api-Key"
			}
			if auth == "basic" {
				c.Username = "sender"
			}
			if auth == "none" {
				secret = ""
			}
			c, err = q.Connections.Save(t.Context(), principal(iam.WorkspaceAdmin), notifications.SaveRequest{Connection: c, ExpectedRevision: 1, Secret: &secret})
			if err != nil {
				t.Fatal(err)
			}
			binding.ConnectionRevision = c.Revision
			if _, err = q.Accept(t.Context(), notificationFixtureEvent(auth, binding)); err != nil {
				t.Fatal(err)
			}
			routeAll(t, q)
			var target string
			if err = q.Store.Pool.QueryRow(t.Context(), `SELECT target_url FROM cowork_event_deliveries`).Scan(&target); err != nil || target != "" {
				t.Fatal("queue retained a credential URL", err)
			}
			calls := 0
			q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != "https://hooks.example/private-token?token=query-token" || r.Header.Get("X-Cowork-Signature") != "" {
					t.Fatal("destination or authentication changed")
				}
				switch auth {
				case "bearer":
					if r.Header.Get("Authorization") != "Bearer "+secret {
						t.Fatal("missing bearer credential")
					}
				case "header":
					if r.Header.Get("X-Api-Key") != secret {
						t.Fatal("missing API key")
					}
				case "basic":
					user, password, ok := r.BasicAuth()
					if !ok || user != "sender" || password != secret {
						t.Fatal("invalid basic credential")
					}
				case "none":
					if r.Header.Get("Authorization") != "" {
						t.Fatal("URL mode attached an unrelated credential")
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error":"invalid_auth"}`))}, nil
			})}
			if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
				t.Fatal(ok, err)
			}
			rows, err := q.Deliveries(t.Context(), "w")
			if err != nil || len(rows) != 1 || rows[0]["status"] != "dead" || rows[0]["lastError"] != "authentication_failed" || calls != 1 {
				t.Fatal("business rejection was not recorded", err)
			}
			raw, _ := json.Marshal(rows)
			if strings.Contains(string(raw), "private-token") || strings.Contains(string(raw), secret) && secret != "" {
				t.Fatal("delivery history leaked credentials")
			}
		})
	}
}

func TestLegacyURLMigrationPreservesPendingNotifications(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, nil)
	if _, err := q.Accept(t.Context(), notificationFixtureEvent("legacy-url", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	address := "https://hooks.example/legacy-private-token?key=legacy-key"
	// 复原旧版存储合同：地址在元数据和队列中，密文只包含签名密钥。
	legacySecret, err := q.Connections.Cipher.Wrap(t.Context(), []byte(strings.Repeat("s", 32)), []byte("notification:workspace:w:"+binding.ConnectionID+":1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Pool.Exec(t.Context(), `UPDATE notification_connection_revisions SET body=jsonb_set(body,'{url}',to_jsonb($2::text)),ciphertext=$3 WHERE id=$1`, binding.ConnectionID, address, legacySecret); err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Pool.Exec(t.Context(), `UPDATE cowork_event_deliveries SET target_url=$1`, address); err != nil {
		t.Fatal(err)
	}
	if err = q.Store.migrateEvents(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = (notifications.PostgresStore{Pool: q.Store.Pool}).ProtectURLs(t.Context(), q.Connections.Cipher); err != nil {
		t.Fatal(err)
	}
	var target, metadata string
	if err = q.Store.Pool.QueryRow(t.Context(), `SELECT d.target_url,r.body::text FROM cowork_event_deliveries d JOIN notification_connection_revisions r ON r.id=d.sink_id`).Scan(&target, &metadata); err != nil || target != "" || strings.Contains(metadata, "legacy-private-token") || strings.Contains(metadata, "legacy-key") {
		t.Fatal("migration left a plaintext credential URL", err)
	}
	q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != address || r.Header.Get("X-Cowork-Signature") == "" {
			t.Fatal("migration changed the queued destination or removed authentication")
		}
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})}
	if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 1 || rows[0]["status"] != "delivered" {
		t.Fatal("migration lost a pending notification", err)
	}
}
