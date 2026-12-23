package rolememoryhttp

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store/memstore"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
)

type authority struct {
	denied bool
	scope  rolememory.Scope
}

func (a *authority) AuthorizeRoleMemory(context.Context, identity.Principal, rolememory.Action, rolememory.Scope) error {
	if a.denied {
		return rolememory.ErrForbidden
	}
	return nil
}
func (a *authority) ResolveMemorySelection(_ context.Context, p identity.Principal, q rolememory.Selection) (rolememory.Scope, error) {
	if q.AgentID != "agent" || q.Kind != rolememory.KindBusiness || q.ConversationID != "conversation" {
		return rolememory.Scope{}, rolememory.ErrForbidden
	}
	scope := a.scope
	scope.Audience.ID = p.SubjectID
	return scope, nil
}
func (*authority) ResolveContribution(context.Context, identity.Principal, string, string) (rolememory.ContributionSource, error) {
	return rolememory.ContributionSource{}, rolememory.ErrNotFound
}
func (*authority) ResolveActivePrincipal(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, rolememory.ErrForbidden
}
func (*authority) Distill(context.Context, personalmemory.DistillationRequest) ([]personalmemory.CandidateDraft, error) {
	return nil, rolememory.ErrUnavailable
}
func (*authority) WorkflowLearningPaused(context.Context, identity.Principal) (bool, error) {
	return false, nil
}
func TestRoleMemoryHTTPKeepsServerScopeAndRejectsForgedAuthority(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &authority{scope: rolememory.Scope{AgentID: "agent", Kind: rolememory.KindBusiness, WorkspaceID: "workspace", ProjectID: "server-project", Audience: rolememory.Audience{Kind: rolememory.AudienceUser}}}
	backend, _ := recordstest.New(recordstest.Config{Root: root})
	nativeBackend, err := projectmemory.NewStoreBackend(memstore.New(), func(_ context.Context, _ string, op func() error) error { return op() })
	if err != nil {
		t.Fatal(err)
	}
	store, err := rolememory.Open(rolememory.Config{Backend: nativeBackend, Records: backend, Authorizer: a})
	if err != nil {
		t.Fatal(err)
	}
	contributions, err := rolememory.NewContributions(rolememory.ContributionConfig{Store: store, Sources: a, Principals: a, Distiller: a, Learning: a})
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(store, contributions, a)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, user string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if user != "" {
			r = r.WithContext(identity.WithPrincipal(r.Context(), identity.Principal{SubjectID: user, Status: identity.UserActive}))
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	body := `{"agentId":"agent","kind":"business","workspaceId":"workspace","conversationId":"conversation","entryId":"entry","title":"工程约定","content":"改动需要验证。","expectedRevision":0,"idempotencyKey":"create"}`
	if w := request("PUT", "/api/v1/role-memory/entries", body, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, forged := range []string{`"ownerId":"bob"`, `"projectId":"other"`, `"audience":{"kind":"group","id":"public"}`, `"origin":"model"`} {
		w := request("PUT", "/api/v1/role-memory/entries", strings.TrimSuffix(body, "}")+","+forged+"}", "alice")
		if w.Code != 400 {
			t.Fatalf("forged %s=%d %s", forged, w.Code, w.Body.String())
		}
	}
	w := request("PUT", "/api/v1/role-memory/entries", body, "alice")
	var envelope struct {
		Data rolememory.Entry `json:"data"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &envelope) != nil || envelope.Data.Scope.ProjectID != "server-project" || envelope.Data.Scope.Audience.ID != "alice" {
		t.Fatalf("server scope=%d %s", w.Code, w.Body.String())
	}
	w = request("PUT", "/api/v1/role-memory/entries", strings.Replace(body, `"create"`, `"stale"`, 1), "alice")
	if w.Code != 409 {
		t.Fatalf("CAS=%d %s", w.Code, w.Body.String())
	}
	path := "/api/v1/role-memory/entries?agentId=agent&kind=business&workspaceId=workspace&conversationId=conversation"
	if w = request("GET", path, "", "bob"); w.Code != 200 || strings.Contains(w.Body.String(), "工程约定") {
		t.Fatalf("foreign owner=%d %s", w.Code, w.Body.String())
	}
	a.denied = true
	if w = request("GET", path, "", "alice"); w.Code != 403 || strings.Contains(w.Body.String(), "工程约定") {
		t.Fatalf("revoked=%d %s", w.Code, w.Body.String())
	}
}
