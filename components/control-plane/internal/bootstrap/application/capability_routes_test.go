package application

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	skillworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/skill/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/skillworkspacetest"
	capabilityhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/capability"
)

func TestMainMuxSkillSaveReturnsJSONAndPersistsDraft(t *testing.T) {
	t.Parallel()
	service, capabilities, principal, draft := capabilityRouteSkill(t)
	mux := http.NewServeMux()
	handler := capabilityhttp.New(capabilityhttp.Config{SkillWorkspace: service})
	registerCapabilityRoutes(mux, handler, func(next http.Handler) http.Handler { return next })
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Console</title>"))
	})
	body := `{"workspaceId":"team","capabilityId":"` + draft.ID + `","expectedRevision":1,"scope":"public","displayName":"Saved review"}`
	for _, test := range []struct {
		name, method, key, code string
		principal               identity.Principal
		status                  int
	}{
		{"unauthenticated", http.MethodPost, "save", "auth.unauthenticated", identity.Principal{}, http.StatusUnauthorized},
		{"missing-key", http.MethodPost, "", "request.idempotency_key_required", principal, http.StatusBadRequest},
		{"outsider", http.MethodPost, "save", "auth.forbidden", identity.Principal{SubjectID: "outsider"}, http.StatusForbidden},
		{"saved", http.MethodPost, "save", "ok", principal, http.StatusOK},
		{"stale", http.MethodPost, "retry", "capability.skill_draft.revision_conflict", principal, http.StatusConflict},
		{"wrong-method", http.MethodGet, "", "request.method_not_allowed", principal, http.StatusMethodNotAllowed},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "/api/v1/capability/skill-draft-save", strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Idempotency-Key", test.key)
			request = request.WithContext(identity.WithPrincipal(request.Context(), test.principal))
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, request)
			var envelope struct{ Code string }
			if response.Code != test.status || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") || json.Unmarshal(response.Body.Bytes(), &envelope) != nil || envelope.Code != test.code {
				t.Fatalf("save status=%d type=%s body=%s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
			}
		})
	}
	stored, err := service.Get(t.Context(), principal, skillworkspace.GetRequest{WorkspaceID: "team", CapabilityID: draft.ID})
	if err != nil || stored.Revision != 2 || stored.Scope != registry.ScopePublic || stored.DisplayName != "Saved review" {
		t.Fatalf("saved draft = %#v, %v", stored, err)
	}
	current, err := capabilities.GetManaged(t.Context(), principal, registry.ScopePublic, "team", registry.KindSkill, "review")
	if err != nil || current.SourceRevision != 2 || current.Tags["latest"] == "" || current.DisplayName != stored.DisplayName {
		t.Fatalf("saved runtime = %#v, %v", current, err)
	}
}

func capabilityRouteSkill(t *testing.T) (*skillworkspace.Service, *registry.Registry, identity.Principal, skillworkspace.Draft) {
	t.Helper()
	capabilities, err := registry.New(registry.NewMemory(), &managedAssetBlobs{values: map[string][]byte{}})
	if err != nil {
		t.Fatal(err)
	}
	service, err := skillworkspace.New(skillworkspacetest.NewMemoryRepository(), capabilities)
	if err != nil {
		t.Fatal(err)
	}
	principal := identity.Principal{SubjectID: "author", WorkspaceIDs: []string{"team"}}
	draft, err := service.Create(t.Context(), principal, skillworkspace.CreateRequest{Scope: registry.ScopeWorkspace, WorkspaceID: "team", Name: "review", DisplayName: "Review", Owner: "Author"})
	if err != nil {
		t.Fatal(err)
	}
	return service, capabilities, principal, draft
}
