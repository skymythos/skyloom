package operation

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestAuthorizationInvocationUsesCurrentPrincipalAndReplaysSameAction(t *testing.T) {
	calls := 0
	invoker, principals := fixtureInvoker(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		principal, ok := iam.PrincipalFromContext(r.Context())
		if !ok || principal.SubjectID != "a" || r.Method != http.MethodPost || r.URL.Path != "/api/v1/enterprise-connector/content-grant-begin" || r.Header.Get("Idempotency-Key") == "" {
			t.Fatalf("unbound authorization invocation: %s %s principal=%#v", r.Method, r.URL.Path, principal)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":"ok","data":{"url":"https://accounts.feishu.cn/authorize?state=one","expiresAt":"2026-11-10T12:10:00Z","privateText":"private-body"}}`))
	}))
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	invoker.catalog = catalog
	body := json.RawMessage(`{"organizationId":"org","provider":"feishu","workspaceId":"workspace","returnTo":"/w/workspace/connectors?type=enterprise&connector=enterprise%3Afeishu"}`)
	first, err := invoker.Invoke(t.Context(), "a", "authorize-turn", "enterpriseContentGrantBegin", nil, body)
	if err != nil || resultStatus(t, first) != "completed" || !strings.Contains(string(first), `"authorization":{"expiresAt":`) || strings.Contains(string(first), "private-body") {
		t.Fatalf("authorization result = %s, %v", first, err)
	}
	replayed, err := invoker.Invoke(t.Context(), "a", "authorize-turn", "enterpriseContentGrantBegin", nil, body)
	if err != nil || resultStatus(t, replayed) != "completed" || !strings.Contains(string(replayed), `"replayed":true`) || !strings.Contains(string(replayed), "state=one") || calls != 1 {
		t.Fatalf("replayed authorization = %s, %v, calls=%d", replayed, err, calls)
	}
	delete(principals.values, "a")
	revoked, err := invoker.Invoke(t.Context(), "a", "authorize-turn", "enterpriseContentGrantBegin", nil, body)
	if err != nil || resultStatus(t, revoked) != "forbidden" || strings.Contains(string(revoked), "state=one") || calls != 1 {
		t.Fatalf("revoked authorization = %s, %v, calls=%d", revoked, err, calls)
	}
}

func TestAuthorizationRedirectReceiptPreservesOnlyBrowserAction(t *testing.T) {
	for _, tc := range []struct {
		name, operation, status, payload string
		wantAction                       bool
	}{
		{"new authorization", "enterpriseContentGrantBegin", "completed", `{"url":"https://accounts.feishu.cn/open-apis/authen/v1/authorize?state=one","expiresAt":"2026-11-10T12:10:00Z","accessToken":"private-token","members":["private-member"]}`, true},
		{"other mutation", "write", "completed", `{"url":"https://example.test/authorize","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"rejected", "enterpriseContentGrantBegin", "rejected", `{"url":"https://example.test/authorize","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"unknown", "enterpriseContentGrantBegin", "unknown", `{"url":"https://example.test/authorize","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"no expiry", "enterpriseContentGrantBegin", "completed", `{"url":"https://example.test/authorize"}`, false},
		{"invalid expiry", "enterpriseContentGrantBegin", "completed", `{"url":"https://example.test/authorize","expiresAt":"later"}`, false},
		{"non HTTPS", "enterpriseContentGrantBegin", "completed", `{"url":"http://example.test/authorize","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"relative", "enterpriseContentGrantBegin", "completed", `{"url":"//example.test/authorize","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"userinfo", "enterpriseContentGrantBegin", "completed", `{"url":"https://secret@example.test/authorize","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"token URL", "enterpriseContentGrantBegin", "completed", `{"url":"https://example.test/authorize?access_token=private-token","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"redacted URL", "enterpriseContentGrantBegin", "completed", `{"url":"[REDACTED]","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"fragment", "enterpriseContentGrantBegin", "completed", `{"url":"https://example.test/authorize#private-fragment","expiresAt":"2026-11-10T12:10:00Z"}`, false},
		{"invalid URL", "enterpriseContentGrantBegin", "completed", `{"url":"https://%","expiresAt":"2026-11-10T12:10:00Z"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var data any
			if err := json.Unmarshal([]byte(`{"code":"ok","data":`+tc.payload+`}`), &data); err != nil {
				t.Fatal(err)
			}
			result := mutationReceipt(filterSecrets(data, nil), "command", tc.operation, tc.status, http.StatusOK)
			present := result.Authorization != nil
			if present != tc.wantAction {
				t.Fatalf("authorization action = %#v", result)
			}
			if present && (result.Authorization.URL == "" || result.Authorization.ExpiresAt != "2026-11-10T12:10:00Z") {
				t.Fatalf("unexpected authorization fields: %#v", result.Authorization)
			}
			raw, _ := json.Marshal(result)
			if strings.Contains(string(raw), "private-") || result.Receipt.OperationID != tc.operation || !result.ResultOmitted {
				t.Fatalf("receipt lost isolation: %s", raw)
			}
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("unmarshal receipt JSON: %v", err)
			}
			if _, ok := decoded["authorization"]; ok != tc.wantAction {
				t.Fatalf("wire authorization presence mismatch: %s", raw)
			}
		})
	}
}
