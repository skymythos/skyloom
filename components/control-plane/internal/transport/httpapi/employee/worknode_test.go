package employee

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	domain "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestEmployeeWorkNodeDefinitionHTTP(t *testing.T) {
	calls := 0
	resolve := func(_ context.Context, p iam.Principal, ws, id string) (WorkNodeDefinition, error) {
		calls++
		if p.SubjectID != "owner" || ws != "ws" || id != "employee" {
			return WorkNodeDefinition{}, domain.ErrNotFound
		}
		return WorkNodeDefinition{EmployeeID: id, DisplayName: "Reviewer", Spec: stageregistry.Spec{Title: "Reviewer", Prompt: "Review", Model: "shared"}}, nil
	}
	h := New(Config{Service: &directoryFixture{}, WorkNodeDefinition: resolve})
	cases := []struct {
		name, method, query string
		auth                bool
		status              int
	}{
		{"valid", http.MethodGet, "?workspaceId=ws&employeeId=employee", true, 200},
		{"auth", http.MethodGet, "?workspaceId=ws&employeeId=employee", false, 401},
		{"method", http.MethodPost, "?workspaceId=ws&employeeId=employee", true, 405},
		{"workspace missing", http.MethodGet, "?employeeId=employee", true, 400},
		{"employee missing", http.MethodGet, "?workspaceId=ws", true, 400},
		{"owner injected", http.MethodGet, "?workspaceId=ws&employeeId=employee&ownerUserId=another", true, 400},
		{"foreign", http.MethodGet, "?workspaceId=ws&employeeId=foreign", true, 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "/api/v1/employee/worknode-definition"+tc.query, nil)
			if tc.auth {
				r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "owner"}))
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status = %d, body=%s", w.Code, w.Body.String())
			}
			if tc.status == 200 && (strings.Contains(w.Body.String(), `"roleVersion"`) || w.Header().Get("Cache-Control") != "no-store") {
				t.Fatalf("private definition = %s", w.Body.String())
			}
		})
	}
	if calls != 2 {
		t.Fatalf("invalid requests reached resolver: calls=%d", calls)
	}
}

func TestEmployeeWorkNodeDefinitionUnwiredHTTP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/v1/employee/worknode-definition?workspaceId=ws&employeeId=employee", nil)
	r = r.WithContext(iam.WithPrincipal(r.Context(), iam.Principal{SubjectID: "owner"}))
	w := httptest.NewRecorder()
	New(Config{Service: &directoryFixture{}}).ServeHTTP(w, r)
	if w.Code != 503 {
		t.Fatalf("unwired status = %d", w.Code)
	}
}
