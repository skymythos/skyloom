package agentshttp

import (
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func serveWaits(p iam.Principal, method, path, body, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	r = r.WithContext(iam.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	Handler{Service: &agentsservice.Service{}}.ServeHTTP(w, r)
	return w
}

func TestWaitRoutesListAndResolve(t *testing.T) {
	approve := `{"workspaceId":"w","waitId":"run:B","decision":"approve"}`
	for _, tc := range []struct {
		name, method, path, body, key string
		principal                     iam.Principal
		resolveErr                    error
		status                        int
		contains                      string
	}{
		{"list", "GET", "/api/v1/cowork/wait-list?workspaceId=w", "", "", workspaceMember(), nil, 200, `"data":[]`},
		{"list other workspace", "GET", "/api/v1/cowork/wait-list?workspaceId=other", "", "", workspaceMember(), nil, 403, "cowork.forbidden"},
		{"resolve needs a key", "POST", "/api/v1/cowork/wait-resolve", approve, "", workspaceMember(), nil, 400, "cowork.invalid"},
		{"resolve unknown field", "POST", "/api/v1/cowork/wait-resolve", `{"workspaceId":"w","waitId":"run:B","decision":"approve","x":1}`, "k", workspaceMember(), nil, 400, "cowork.invalid"},
		{"resolve other workspace", "POST", "/api/v1/cowork/wait-resolve", `{"workspaceId":"other","waitId":"run:B","decision":"approve"}`, "k", workspaceMember(), nil, 403, "cowork.forbidden"},
		{"resolve unknown decision", "POST", "/api/v1/cowork/wait-resolve", `{"workspaceId":"w","waitId":"run:B","decision":"maybe"}`, "k", workspaceMember(), nil, 404, "cowork.not_found"},
		{"resolve", "POST", "/api/v1/cowork/wait-resolve", approve, "k", workspaceMember(), nil, 404, "cowork.not_found"},
		{"other routes reach the handler", "GET", "/api/v1/cowork/unknown?workspaceId=w", "", "", workspaceMember(), nil, 404, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := serveWaits(tc.principal, tc.method, tc.path, tc.body, tc.key)
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.contains) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
