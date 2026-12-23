package agentshttp

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type concurrencyStore struct {
	agentsservice.Store
	err error
}

func (s concurrencyStore) GetConcurrency(_ context.Context, workspace string) (agentsservice.ConcurrencySettings, error) {
	return agentsservice.ConcurrencySettings{WorkspaceID: workspace, WorkspaceLimit: 4, AutomationLimit: 8}, s.err
}
func (s concurrencyStore) SaveConcurrency(_ context.Context, v agentsservice.ConcurrencySettings) (agentsservice.ConcurrencySettings, error) {
	v.Revision++
	return v, s.err
}

func TestConcurrencyBoundary(t *testing.T) {
	member := iam.Principal{SubjectID: "member", WorkspaceIDs: []string{"w"}}
	ops := iam.Principal{SubjectID: "ops", PlatformRole: iam.PlatformRoleOperations}
	valid := `{"workspaceId":"w","workspaceLimit":4,"automationLimit":8,"revision":0}`
	for _, tc := range []struct {
		name, method, path, body string
		p                        iam.Principal
		err                      error
		status                   int
	}{
		{"member reads", "GET", "concurrency-get?workspaceId=w", "", member, nil, 200},
		{"cross workspace", "GET", "concurrency-get?workspaceId=other", "", member, nil, 403},
		{"platform reads", "GET", "concurrency-get", "", ops, nil, 200},
		{"member cannot read platform", "GET", "concurrency-get", "", member, nil, 403},
		{"member cannot save", "POST", "concurrency-save", valid, member, nil, 403},
		{"operations saves", "POST", "concurrency-save", valid, ops, nil, 200},
		{"workspace inherits platform", "POST", "concurrency-save", `{"workspaceId":"w","workspaceLimit":0,"revision":0}`, ops, nil, 200},
		{"platform minimum", "POST", "concurrency-save", `{"workspaceId":"","workspaceLimit":1,"automationLimit":1,"revision":0}`, ops, nil, 200},
		{"platform maximum", "POST", "concurrency-save", `{"workspaceId":"","workspaceLimit":1000,"automationLimit":1000,"revision":0}`, ops, nil, 200},
		{"missing guard", "POST", "concurrency-save", `{"workspaceId":"w","workspaceLimit":4,"automationLimit":8}`, ops, nil, 400},
		{"null guard", "POST", "concurrency-save", `{"workspaceId":"w","workspaceLimit":4,"revision":null}`, ops, nil, 400},
		{"missing workspace limit", "POST", "concurrency-save", `{"workspaceId":"w","revision":0}`, ops, nil, 400},
		{"missing platform ceiling", "POST", "concurrency-save", `{"workspaceId":"","workspaceLimit":4,"revision":0}`, ops, nil, 400},
		{"zero platform default", "POST", "concurrency-save", `{"workspaceId":"","workspaceLimit":0,"automationLimit":8,"revision":0}`, ops, nil, 400},
		{"zero platform ceiling", "POST", "concurrency-save", `{"workspaceId":"","workspaceLimit":1,"automationLimit":0,"revision":0}`, ops, nil, 400},
		{"platform ceiling too large", "POST", "concurrency-save", `{"workspaceId":"","workspaceLimit":1,"automationLimit":1001,"revision":0}`, ops, nil, 400},
		{"blank workspace", "POST", "concurrency-save", `{"workspaceId":" ","workspaceLimit":4,"revision":0}`, ops, nil, 400},
		{"exceeds platform ceiling", "POST", "concurrency-save", strings.Replace(valid, `"workspaceLimit":4`, `"workspaceLimit":9`, 1), ops, nil, 400},
		{"malformed body", "POST", "concurrency-save", `{`, ops, nil, 400},
		{"unknown query field", "GET", "concurrency-get?unexpected=w", "", ops, nil, 400},
		{"invalid limit", "POST", "concurrency-save", strings.Replace(valid, `"workspaceLimit":4`, `"workspaceLimit":-1`, 1), ops, nil, 400},
		{"stale revision", "POST", "concurrency-save", valid, ops, agentsservice.ErrConflict, 409},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := Handler{Service: &agentsservice.Service{Store: concurrencyStore{err: tc.err}}}
			r := httptest.NewRequest(tc.method, "/api/v1/cowork/"+tc.path, strings.NewReader(tc.body))
			r = r.WithContext(iam.WithPrincipal(r.Context(), tc.p))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
