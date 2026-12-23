package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	distillationconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/distillationconfig"
	identitytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/identitytest"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	idempotencytest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/idempotencytest"
	httpidentity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/identity"
	httpplatform "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/platformconfig"
)

type platformBridgeIdentities struct{ users map[string]iam.Principal }

func (fixture *platformBridgeIdentities) ResolveActivePrincipal(_ context.Context, id string) (iam.Principal, error) {
	principal, ok := fixture.users[id]
	if !ok {
		return iam.Principal{}, errors.New("inactive")
	}
	return principal, nil
}

type platformBridgeExternalAuth struct{ calls int }

func (auth *platformBridgeExternalAuth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.calls++
		http.Error(w, "browser session required", http.StatusUnauthorized)
	})
}
func (*platformBridgeExternalAuth) LoginHandler() http.Handler  { return http.NotFoundHandler() }
func (*platformBridgeExternalAuth) LogoutHandler() http.Handler { return http.NotFoundHandler() }

type platformBridgeDistillation struct {
	saves int
	input distillationconfig.SaveRequest
}

func (*platformBridgeDistillation) Get(context.Context, iam.Principal) (distillationconfig.Overview, error) {
	return distillationconfig.Overview{}, nil
}
func (fixture *platformBridgeDistillation) Save(_ context.Context, _ iam.Principal, input distillationconfig.SaveRequest) (distillationconfig.Overview, error) {
	fixture.saves++
	fixture.input = input
	return distillationconfig.Overview{}, nil
}

func newPlatformBridgeFixture(t *testing.T) (*platformOperationBridge, *http.ServeMux, *platformBridgeIdentities, *platformBridgeExternalAuth) {
	t.Helper()
	bridge, mux := newPlatformOperationBridge(), http.NewServeMux()
	identities := &platformBridgeIdentities{users: map[string]iam.Principal{
		"a":     {SubjectID: "a", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember, WorkspaceIDs: []string{"workspace-a"}},
		"b":     {SubjectID: "b", Status: iam.UserActive, PlatformRole: iam.PlatformRoleMember, WorkspaceIDs: []string{"workspace-b"}},
		"admin": {SubjectID: "admin", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin},
	}}
	if err := bridge.Bind(mux, identities, idempotencytest.NewMemoryStore()); err != nil {
		t.Fatal(err)
	}
	return bridge, mux, identities, &platformBridgeExternalAuth{}
}
func platformBridgeStatus(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var result struct {
		Status string `json:"status"`
	}
	if json.Unmarshal(raw, &result) != nil {
		t.Fatal(string(raw))
	}
	return result.Status
}

func TestPlatformOperationBridgeUsesActualAdminHTTPHandlerAndStableReceipt(t *testing.T) {
	t.Parallel()
	bridge, mux, identities, external := newPlatformBridgeFixture(t)
	distillation := &platformBridgeDistillation{}
	handler := bridge.Authenticator(external).Middleware(httpplatform.New(httpplatform.Config{MemoryDistillation: distillation}))
	mux.Handle("POST /api/v1/memory-distillation/save", handler)
	input := json.RawMessage(`{"enabled":true,"expectedRevision":1}`)
	denied, _ := bridge.Invoke(t.Context(), "a", "member-command", "memoryDistillationSave", nil, input)
	if platformBridgeStatus(t, denied) != "rejected" || distillation.saves != 0 || !strings.Contains(string(denied), "auth.forbidden") {
		t.Fatalf("member=%s saves=%d", denied, distillation.saves)
	}
	success, _ := bridge.Invoke(t.Context(), "admin", "admin-command", "memoryDistillationSave", nil, input)
	replay, _ := bridge.Invoke(t.Context(), "admin", "admin-command", "memoryDistillationSave", nil, input)
	if platformBridgeStatus(t, success) != "completed" || platformBridgeStatus(t, replay) != "completed" || distillation.saves != 1 || !distillation.input.Enabled || external.calls != 0 {
		t.Fatalf("success=%s replay=%s saves=%d external=%d", success, replay, distillation.saves, external.calls)
	}
	delete(identities.users, "admin")
	revoked, _ := bridge.Invoke(t.Context(), "admin", "admin-command", "memoryDistillationSave", nil, input)
	if platformBridgeStatus(t, revoked) != "forbidden" || distillation.saves != 1 {
		t.Fatalf("revoked=%s saves=%d", revoked, distillation.saves)
	}
}

func TestPlatformOperationBridgePersonalWritesRemainOwnedByCurrentSpeaker(t *testing.T) {
	t.Parallel()
	bridge, mux, _, external := newPlatformBridgeFixture(t)
	repository := identitytest.NewMemoryRepository()
	for _, id := range []string{"a", "b"} {
		if err := repository.CreateUser(t.Context(), iam.User{ID: id, Email: id + "@example.test", Status: iam.UserActive}); err != nil {
			t.Fatal(err)
		}
	}
	handler := bridge.Authenticator(external).Middleware(httpidentity.New(httpidentity.Config{PersonalInstructions: iam.NewService(repository)}))
	mux.Handle("POST /api/v1/account/ai-instructions-save", handler)
	mux.Handle("GET /api/v1/account/ai-instructions-get", handler)
	saved, _ := bridge.Invoke(t.Context(), "a", "personal-command", "personalInstructionsSave", nil, json.RawMessage(`{"enabled":true,"text":"A private instructions","expectedRevision":0}`))
	own, _ := bridge.Invoke(t.Context(), "a", "read-a", "personalInstructionsGet", nil, nil)
	other, _ := bridge.Invoke(t.Context(), "b", "read-b", "personalInstructionsGet", nil, nil)
	if platformBridgeStatus(t, saved) != "completed" || !strings.Contains(string(own), "A private instructions") || strings.Contains(string(other), "A private instructions") {
		t.Fatalf("saved=%s own=%s other=%s", saved, own, other)
	}
	forged, _ := bridge.Invoke(t.Context(), "b", "forged", "personalInstructionsGet", map[string]any{"userId": "a"}, nil)
	if platformBridgeStatus(t, forged) != "invalid_request" {
		t.Fatalf("user override=%s", forged)
	}
}

func TestPlatformOperationBridgeKeepsWorkspaceAuthAndExternalAuthentication(t *testing.T) {
	t.Parallel()
	bridge, mux, _, external := newPlatformBridgeFixture(t)
	calls := 0
	protected := bridge.Authenticator(external).Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := authz.RequireWorkspace(r.Context(), r.URL.Query().Get("workspaceId")); err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	mux.Handle("GET /api/v1/workspace/get", protected)
	own, _ := bridge.Invoke(t.Context(), "a", "read-a", "workspaceSettingsGet", map[string]any{"workspaceId": "workspace-a"}, nil)
	denied, _ := bridge.Invoke(t.Context(), "a", "read-b", "workspaceSettingsGet", map[string]any{"workspaceId": "workspace-b"}, nil)
	if platformBridgeStatus(t, own) != "completed" || platformBridgeStatus(t, denied) != "rejected" || calls != 1 {
		t.Fatalf("own=%s denied=%s calls=%d", own, denied, calls)
	}
	for _, request := range []*http.Request{
		httptest.NewRequest("GET", "/api/v1/workspace/get?workspaceId=workspace-a", nil).WithContext(iam.WithPrincipal(t.Context(), iam.Principal{SubjectID: "admin", Status: iam.UserActive, PlatformRole: iam.PlatformRoleAdmin})),
		httptest.NewRequest("GET", "/api/v1/workspace/get?workspaceId=workspace-a", nil).WithContext(context.WithValue(t.Context(), platformOperationContextKey{newPlatformOperationBridge()}, platformOperationActor{"admin"})),
	} {
		request.Header.Set("X-Fusion-User-ID", "admin")
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, request)
		if recorder.Code != 401 {
			t.Fatalf("forged internal identity accepted: %d %s", recorder.Code, recorder.Body.String())
		}
	}
	if external.calls != 2 || calls != 1 {
		t.Fatalf("external=%d calls=%d", external.calls, calls)
	}
}

func TestPlatformOperationBridgeCatalogRequiresCurrentIdentity(t *testing.T) {
	t.Parallel()
	bridge, _, identities, _ := newPlatformBridgeFixture(t)
	found, _ := bridge.Search(t.Context(), "a", "memory-distillation", 4)
	described, _ := bridge.Describe(t.Context(), "a", "memoryDistillationSave")
	if !strings.Contains(string(found), "memoryDistillationSave") || !strings.Contains(string(described), "expectedRevision") {
		t.Fatalf("found=%s described=%s", found, described)
	}
	delete(identities.users, "a")
	found, _ = bridge.Search(t.Context(), "a", "memory-distillation", 4)
	described, _ = bridge.Describe(t.Context(), "a", "memoryDistillationSave")
	if platformBridgeStatus(t, found) != "forbidden" || platformBridgeStatus(t, described) != "forbidden" {
		t.Fatalf("revoked catalog found=%s described=%s", found, described)
	}
}
