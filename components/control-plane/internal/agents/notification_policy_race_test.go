package agentsservice

import (
	"context"
	"errors"
	"net/http"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	notifications "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notificationconnection"
)

type notificationDecryptHook struct {
	notifications.Cipher
	afterDecrypt func()
}

func TestInvalidNativeTemplateCannotBeRetriedAsEventJSON(t *testing.T) {
	q := eventQueueFixture(t)
	binding := installNotificationConnection(t, q, map[string]string{"result": "conclusion"})
	admin := principal(iam.WorkspaceAdmin)
	c, err := q.Connections.Resolve(t.Context(), admin, "w", binding.ConnectionID, 0)
	if err != nil {
		t.Fatal(err)
	}
	c.MessageFormat, c.MessageTemplate = "slack_webhook", "{{data.missing}}"
	c, err = q.Connections.Save(t.Context(), admin, notifications.SaveRequest{Connection: c, ExpectedRevision: c.Revision})
	if err != nil {
		t.Fatal(err)
	}
	binding.ConnectionRevision = c.Revision
	if _, err = q.Accept(t.Context(), notificationFixtureEvent("invalid-template", binding)); err != nil {
		t.Fatal(err)
	}
	routeAll(t, q)
	rows, err := q.Deliveries(t.Context(), "w")
	if err != nil || len(rows) != 1 || rows[0]["lastError"] != "message_template_invalid" {
		t.Fatal("template failure was not recorded", err)
	}
	if err = q.RetryDelivery(t.Context(), "w", rows[0]["id"].(string)); !errors.Is(err, ErrConflict) {
		t.Fatal("retry allowed placeholder JSON to leave the queue", err)
	}
}

func (c *notificationDecryptHook) Unwrap(ctx context.Context, version, value string, aad []byte) ([]byte, error) {
	raw, err := c.Cipher.Unwrap(ctx, version, value, aad)
	if c.afterDecrypt != nil {
		hook := c.afterDecrypt
		c.afterDecrypt = nil
		hook()
	}
	return raw, err
}

// 凭据解析可以等待密钥服务或 OAuth provider，期间收窄的通知政策必须在发送前生效。
func TestNotificationRechecksPolicyAfterCredentialResolution(t *testing.T) {
	for _, change := range []string{"disable", "export", "identity"} {
		t.Run(change, func(t *testing.T) {
			q := eventQueueFixture(t)
			binding := installNotificationConnection(t, q, map[string]string{"result": "conclusion"})
			if _, err := q.Accept(t.Context(), notificationFixtureEvent("policy-race", binding)); err != nil {
				t.Fatal(err)
			}
			routeAll(t, q)
			q.Connections.Cipher = &notificationDecryptHook{Cipher: q.Connections.Cipher, afterDecrypt: func() {
				if change == "identity" {
					q.Principal = func(context.Context, string) (iam.Principal, error) {
						return iam.Principal{}, iam.ErrAuthenticationFailed
					}
					return
				}
				admin := principal(iam.WorkspaceAdmin)
				c, err := q.Connections.Resolve(t.Context(), admin, "w", binding.ConnectionID, 0)
				if err != nil {
					t.Fatal(err)
				}
				if change == "disable" {
					c.Enabled = false
				} else {
					c.AllowedFields = []string{"status"}
				}
				if _, err = q.Connections.Save(t.Context(), admin, notifications.SaveRequest{Connection: c, ExpectedRevision: c.Revision}); err != nil {
					t.Fatal(err)
				}
			}}
			q.DeliveryClient = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				t.Error("notification was transmitted after policy was revoked")
				return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
			})}
			if ok, err := q.DeliverOne(t.Context()); !ok || err != nil {
				t.Fatal(ok, err)
			}
			rows, err := q.Deliveries(t.Context(), "w")
			if err != nil || rows[0]["status"] != "dead" {
				t.Fatal("revoked notification remained deliverable", err)
			}
		})
	}
}
