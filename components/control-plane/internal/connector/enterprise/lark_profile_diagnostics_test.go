package enterpriseconnector_test

import (
	"bytes"
	"encoding/json"
	enterpriseconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/enterprise"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLarkLoginProfileDiagnosticsDoNotExposeCredentialsOrProfile(t *testing.T) {
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	cases := []struct {
		name              string
		profile           string
		scope             string
		email, enterprise bool
		namePresent       bool
	}{
		{"enterprise_email", `"enterprise_email":"private-work@example.test","name":"Private Member"`, "contact:user.email:readonly", false, true, true},
		{"contact_email", `"email":"private-contact@example.test","name":"Private Member"`, "contact:user.email:readonly", true, false, true},
		{"missing_email", `"email":" ","enterprise_email":"","name":"Private Member"`, "contact:user.email:readonly", false, false, true},
		{"missing_name", `"email":"private-contact@example.test","name":" "`, "contact:user.email:readonly", true, false, false},
		{"scope_not_granted", `"email":"private-contact@example.test","name":"Private Member"`, "", true, false, true},
	}
	for _, provider := range []string{"feishu", "lark"} {
		for _, tc := range cases {
			t.Run(provider+"/"+tc.name, func(t *testing.T) {
				output.Reset()
				server := newLarkProfileDiagnosticServer(tc.profile, tc.scope)
				defer server.Close()
				adapter, err := enterpriseconnector.NewLarkAdapter(enterpriseconnector.LarkConfig{ProviderID: provider, AppID: "private-app", AppSecret: "private-secret", APIBaseURL: server.URL, RedirectURL: "https://fusion.test/callback"})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := adapter.ExchangeLogin(t.Context(), "private-code", "private-verifier", "private-nonce"); err != nil {
					t.Fatal(err)
				}
				assertLarkProfileDiagnostics(t, output.String(), provider, map[string]bool{
					"email_present": tc.email, "enterprise_email_present": tc.enterprise,
					"name_present": tc.namePresent, "email_scope_granted": tc.scope != "", "base_scope_granted": true,
				})
			})
		}
	}
}

func newLarkProfileDiagnosticServer(profile, scope string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/open-apis/authen/v2/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "access_token": "private-token", "scope": "contact:user.base:readonly " + scope})
		case "/open-apis/authen/v1/user_info":
			_, _ = io.WriteString(w, `{"code":0,"data":{"open_id":"private-subject","tenant_key":"private-tenant",`+profile+`}}`)
		default:
			http.NotFound(w, r)
		}
	}))
}

func assertLarkProfileDiagnostics(t *testing.T, output, provider string, want map[string]bool) {
	t.Helper()
	for _, sensitive := range []string{"private-work@", "private-contact@", "Private Member", "private-app", "private-secret", "private-code", "private-verifier", "private-nonce", "private-token", "private-subject", "private-tenant"} {
		if strings.Contains(output, sensitive) {
			t.Fatal("OAuth diagnostics exposed a credential or profile value")
		}
	}
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) != 2 {
		t.Fatalf("diagnostic event count = %d, want 2", len(lines))
	}
	found := map[string]bool{}
	for _, line := range lines {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatal(err)
		}
		if event["provider"] != provider {
			t.Fatalf("diagnostic provider = %v", event["provider"])
		}
		for key, value := range event {
			if flag, ok := value.(bool); ok {
				found[key] = flag
			}
		}
	}
	for key, expected := range want {
		if value, ok := found[key]; !ok || value != expected {
			t.Fatalf("diagnostic %s = %v (present %v), want %v", key, value, ok, expected)
		}
	}
}
