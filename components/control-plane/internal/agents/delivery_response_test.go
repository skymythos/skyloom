package agentsservice

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestDeliveryResponseProtocolsRejectBusinessFailures(t *testing.T) {
	for _, tc := range []struct {
		name, protocol, body, status, reason string
		code                                 int
	}{
		{"http acceptance", "http", "", "delivered", "", 204},
		{"http authentication", "http", "secret echoed", "dead", "authentication_failed", 401},
		{"http permission", "http", "secret echoed", "dead", "permission_denied", 403},
		{"http rate limit", "http", "", "pending", "rate_limited", 429},
		{"http server", "http", "", "pending", "destination_rejected", 503},
		{"slack webhook", "slack", "ok", "delivered", "", 200},
		{"slack api", "slack", `{"ok":true}`, "delivered", "", 200},
		{"slack invalid auth", "slack", `{"ok":false,"error":"invalid_auth"}`, "dead", "authentication_failed", 200},
		{"slack scopes", "slack", `{"ok":false,"error":"missing_scope"}`, "dead", "permission_denied", 200},
		{"slack rate limit", "slack", `{"ok":false,"error":"ratelimited"}`, "pending", "rate_limited", 200},
		{"slack transient", "slack", `{"ok":false,"error":"service_unavailable"}`, "pending", "destination_unavailable", 200},
		{"slack unknown", "slack", `{"ok":false,"error":"secret echoed"}`, "dead", "destination_rejected", 200},
		{"slack missing result", "slack", `{}`, "pending", "invalid_response", 200},
		{"slack wrong result type", "slack", `{"ok":"true"}`, "pending", "invalid_response", 200},
		{"lark success", "lark", `{"code":0}`, "delivered", "", 200},
		{"lark signature", "lark", `{"code":19021,"msg":"secret echoed"}`, "dead", "authentication_failed", 200},
		{"lark ip allowlist", "lark", `{"code":19022}`, "dead", "permission_denied", 200},
		{"lark rate limit", "lark", `{"code":11232}`, "pending", "rate_limited", 200},
		{"lark rejected", "lark", `{"code":999}`, "dead", "destination_rejected", 200},
		{"lark missing result", "lark", `{}`, "pending", "invalid_response", 200},
		{"lark null result", "lark", `{"code":null}`, "pending", "invalid_response", 200},
		{"malformed", "lark", `{"code":0}garbage`, "pending", "invalid_response", 200},
		{"oversized", "slack", strings.Repeat(" ", 64<<10) + `{"ok":true}`, "pending", "invalid_response", 200},
		{"dingtalk success", "dingtalk", `{"errcode":0}`, "delivered", "", 200},
		{"dingtalk rate limit", "dingtalk", `{"errcode":130101}`, "pending", "rate_limited", 200},
		{"dingtalk auth failed", "dingtalk", `{"errcode":310000}`, "dead", "authentication_failed", 200},
		{"wecom success", "wecom", `{"errcode":0}`, "delivered", "", 200},
		{"wecom rate limit", "wecom", `{"errcode":45009}`, "pending", "rate_limited", 200},
		{"wecom auth failed", "wecom", `{"errcode":93000}`, "dead", "authentication_failed", 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := EventQueue{DeliveryClient: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			req, err := http.NewRequestWithContext(t.Context(), "POST", "https://hooks.example", nil)
			if err != nil {
				t.Fatal(err)
			}
			result := q.transmitDelivery(EventSink{ResponseType: tc.protocol}, req)
			if result != (deliveryResult{status: tc.status, code: tc.code, reason: tc.reason}) {
				t.Fatal(result)
			}
		})
	}
}

type brokenResponse struct{}

func (brokenResponse) Read([]byte) (int, error) { return 0, errors.New("truncated") }
func (brokenResponse) Close() error             { return nil }

func TestIncompleteSuccessResponseIsNotDelivered(t *testing.T) {
	result := responseResult("slack", &http.Response{StatusCode: 200, Body: brokenResponse{}})
	if result.status != "pending" || result.reason != "invalid_response" {
		t.Fatal(result)
	}
}
