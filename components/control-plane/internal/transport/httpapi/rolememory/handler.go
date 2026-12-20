package rolememoryhttp

import (
	"errors"
	"net/http"

	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type Handler struct {
	store         *rolememory.Store
	contributions *rolememory.Contributions
	scopes        rolememory.SelectionScopes
}

func New(store *rolememory.Store, contributions *rolememory.Contributions, scopes rolememory.SelectionScopes) (*Handler, error) {
	if store == nil || contributions == nil || scopes == nil {
		return nil, rolememory.ErrInvalid
	}
	return &Handler{store, contributions, scopes}, nil
}
func (*Handler) Paths() []string {
	return []string{
		"GET /api/v1/role-memory/entries", "PUT /api/v1/role-memory/entries", "DELETE /api/v1/role-memory/entries",
		"GET /api/v1/role-memory/settings", "PUT /api/v1/role-memory/settings", "GET /api/v1/role-memory/contribution",
	}
}
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, err := authz.Principal(r.Context())
	if err != nil {
		fail(w, r, http.StatusUnauthorized, "auth.unauthenticated")
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/api/v1/role-memory/entries" {
		h.entriesPage(w, r, p)
		return
	}
	if r.Method == http.MethodGet {
		var fields []decode.Field
		switch r.URL.Path {
		case "/api/v1/role-memory/settings":
			fields = []decode.Field{{Name: "agentId", Required: true}}
		case "/api/v1/role-memory/contribution":
			fields = []decode.Field{{Name: "sessionId", Required: true}, {Name: "invocationId", Required: true}}
		case "/api/v1/role-memory/entries":
			fields = []decode.Field{{Name: "agentId", Required: true}, {Name: "kind", Required: true}, {Name: "workspaceId"}, {Name: "conversationId"}}
		}
		if _, err = decode.Query(r, decode.Spec{Fields: fields}); err != nil {
			failure(w, r, rolememory.ErrInvalid)
			return
		}
	}
	var value any
	switch r.Method + " " + r.URL.Path {
	case "GET /api/v1/role-memory/settings":
		value, err = h.store.Settings(r.Context(), p, r.URL.Query().Get("agentId"))
	case "PUT /api/v1/role-memory/settings":
		var q struct {
			AgentID            string `json:"agentId"`
			AutoLearningPaused *bool  `json:"autoLearningPaused"`
			ExpectedRevision   uint64 `json:"expectedRevision"`
			IdempotencyKey     string `json:"idempotencyKey"`
		}
		if decode.JSONBody(r, &q, 64<<10) != nil || q.AutoLearningPaused == nil {
			failure(w, r, rolememory.ErrInvalid)
			return
		}
		value, err = h.store.SaveSettings(r.Context(), p, rolememory.SaveSettingsRequest{AgentID: q.AgentID, AutoLearningPaused: *q.AutoLearningPaused, ExpectedRevision: q.ExpectedRevision, IdempotencyKey: q.IdempotencyKey})
	case "GET /api/v1/role-memory/contribution":
		value, err = h.contributions.Status(r.Context(), p, r.URL.Query().Get("sessionId"), r.URL.Query().Get("invocationId"))
	case "DELETE /api/v1/role-memory/entries":
		var q struct {
			rolememory.Selection
			EntryID          string `json:"entryId"`
			ExpectedRevision uint64 `json:"expectedRevision"`
			IdempotencyKey   string `json:"idempotencyKey"`
		}
		if decode.JSONBody(r, &q, 4096) != nil {
			failure(w, r, rolememory.ErrInvalid)
			return
		}
		scope, e := h.scopes.ResolveMemorySelection(r.Context(), p, q.Selection)
		if e != nil {
			failure(w, r, e)
			return
		}
		value, err = h.store.Delete(r.Context(), p, rolememory.DeleteRequest{Scope: scope, EntryID: q.EntryID, ExpectedRevision: q.ExpectedRevision, IdempotencyKey: q.IdempotencyKey, Origin: rolememory.OriginUser})
	case "PUT /api/v1/role-memory/entries":
		var q rolememory.EditRequest
		if decode.JSONBody(r, &q, 64<<10) != nil {
			failure(w, r, rolememory.ErrInvalid)
			return
		}
		scope, e := h.scopes.ResolveMemorySelection(r.Context(), p, q.Selection)
		if e != nil {
			failure(w, r, e)
			return
		}
		value, err = h.store.Put(r.Context(), p, rolememory.PutRequest{Scope: scope, EntryID: q.EntryID, Title: q.Title, Content: q.Content, Disabled: q.Disabled, ExpectedRevision: q.ExpectedRevision, IdempotencyKey: q.IdempotencyKey, Origin: rolememory.OriginUser})
	default:
		fail(w, r, http.StatusMethodNotAllowed, "http.method_not_allowed")
		return
	}
	if err != nil {
		failure(w, r, err)
		return
	}
	response.OK(w, r, value)
}
func failure(w http.ResponseWriter, r *http.Request, err error) {
	status, code := http.StatusServiceUnavailable, "role_memory.unavailable"
	switch {
	case errors.Is(err, rolememory.ErrInvalid), errors.Is(err, rolememory.ErrTooLarge):
		status, code = http.StatusBadRequest, "role_memory.invalid"
	case errors.Is(err, rolememory.ErrForbidden):
		status, code = http.StatusForbidden, "role_memory.forbidden"
	case errors.Is(err, rolememory.ErrConflict):
		status, code = http.StatusConflict, "role_memory.conflict"
	case errors.Is(err, rolememory.ErrNotFound):
		status, code = http.StatusNotFound, "role_memory.not_found"
	}
	fail(w, r, status, code)
}
func fail(w http.ResponseWriter, r *http.Request, status int, code string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: "Role memory request could not be completed."})
}
