package platformcli

import (
	"context"
	"errors"
	"net/http"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	memoryengine "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func resolveClaimsMemoryKind(claims Claims, scopeKind string, disablePersonal bool) string {
	kind := strings.TrimSpace(scopeKind)
	if kind == "" {
		kind = defaultClaimsMemoryKind(claims, disablePersonal)
	}
	if disablePersonal && kind == "personal" {
		if mKind := strings.TrimSpace(claims.MemoryScopeKind); mKind != "" {
			return mKind
		}
		return "autopilot"
	}
	return kind
}

func defaultClaimsMemoryKind(claims Claims, disablePersonal bool) string {
	if mKind := strings.TrimSpace(claims.MemoryScopeKind); mKind != "" {
		return mKind
	}
	if strings.TrimSpace(claims.ProjectID) != "" {
		return "project"
	}
	if disablePersonal {
		return "autopilot"
	}
	return "personal"
}

func resolveClaimsOwnerAndAudience(claims Claims, subjectID string, isMultiUser, disablePersonal bool) (string, string, string) {
	owner := subjectID
	audienceID := strings.TrimSpace(claims.AudienceID)
	sharedOwner := strings.TrimSpace(claims.MemorySharedOwner)
	if isMultiUser {
		if sharedOwner != "" {
			owner = sharedOwner
		}
		return owner, "group", audienceID
	}
	if claims.AudienceKind == "im_direct" {
		if audienceID != "" && audienceID == subjectID {
			return owner, "direct_user", audienceID
		}
		if sharedOwner != "" {
			owner = sharedOwner
		}
		return owner, "shared", audienceID
	}
	if disablePersonal && sharedOwner != "" {
		return sharedOwner, "shared", audienceID
	}
	return owner, "", audienceID
}

func memoryReadChainForClaims(claims Claims, principal iam.Principal, scopeKind string) store.ReadChain {
	isExternal := claims.IsExternalIM || claims.AudienceKind == "im_direct" || claims.AudienceKind == "im_group"
	isMultiUser := claims.IsMultiUserSession || claims.AudienceKind == "im_group"
	disablePersonal := claims.DisablePersonalMem || isExternal || isMultiUser
	kind := resolveClaimsMemoryKind(claims, scopeKind, disablePersonal)
	owner, audienceKind, audienceID := resolveClaimsOwnerAndAudience(claims, principal.SubjectID, isMultiUser, disablePersonal)

	return memoryengine.ResolveReadChain(memoryengine.ScopeInput{
		Owner:               owner,
		SharedOwner:         strings.TrimSpace(claims.MemorySharedOwner),
		Agent:               strings.TrimSpace(claims.AgentID),
		Workspace:           claims.WorkspaceID,
		Project:             claims.ProjectID,
		AudienceKind:        audienceKind,
		AudienceID:          audienceID,
		Kind:                kind,
		IncludePersonalBase: !disablePersonal,
		IsExternalIM:        isExternal,
		IsMultiUserSession:  isMultiUser,
	})
}

func (h *Handler) handleMemoryList(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	if h.cfg.Memory == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "memory.unavailable")
		return
	}
	var input struct {
		Prefix    string `json:"prefix,omitempty"`
		Level     *int   `json:"level,omitempty"`
		ScopeKind string `json:"scopeKind,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}
	if !decodeLenientOrEmptyJSON(w, r, &input) {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	tq := store.TreeQuery{Prefix: strings.TrimSpace(input.Prefix)}
	if input.Level != nil && *input.Level >= 0 && *input.Level <= int(store.LevelEpisode) {
		lvl := store.Level(uint8(*input.Level))
		tq.Level = &lvl
	}
	chain := memoryReadChainForClaims(claims, principal, input.ScopeKind)
	nodes, err := h.cfg.Memory.ListTree(r.Context(), chain.Writable, tq)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "memory.list_failed")
		return
	}
	if input.Limit > 0 && len(nodes) > input.Limit {
		nodes = nodes[:input.Limit]
	}
	writeJSON(w, http.StatusOK, map[string]any{"scope": chain.Writable, "items": nodes, "count": len(nodes)})
}

func (h *Handler) handleMemoryRead(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	if h.cfg.Memory == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "memory.unavailable")
		return
	}
	var input struct {
		ID        string `json:"id,omitempty"`
		Path      string `json:"path,omitempty"`
		ScopeKind string `json:"scopeKind,omitempty"`
	}
	if !decodeStrictJSON(w, r, 16<<10, &input) || (strings.TrimSpace(input.ID) == "" && strings.TrimSpace(input.Path) == "") {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	chain := memoryReadChainForClaims(claims, principal, input.ScopeKind)
	doc, found, err := readFromMountChain(r.Context(), h.cfg.Memory, chain, strings.TrimSpace(input.ID), strings.TrimSpace(input.Path))
	if err != nil {
		writeErrorJSON(w, http.StatusInternalServerError, "memory.read_failed")
		return
	}
	if !found {
		writeErrorJSON(w, http.StatusNotFound, "memory.not_found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc})
}

func readFromMountChain(ctx context.Context, s store.Store, chain store.ReadChain, id, virtualPath string) (store.Document, bool, error) {
	for _, mount := range chain.Mounts {
		var doc store.Document
		var err error
		if id != "" {
			doc, err = s.GetByID(ctx, mount.Scope, id)
		} else {
			doc, err = s.GetByPath(ctx, mount.Scope, virtualPath)
		}
		if err == nil {
			return doc, true, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return store.Document{}, false, err
		}
	}
	return store.Document{}, false, nil
}

func (h *Handler) handleMemorySearch(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	if h.cfg.Memory == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "memory.unavailable")
		return
	}
	var input struct {
		Query     string `json:"query"`
		Limit     int    `json:"limit,omitempty"`
		ScopeKind string `json:"scopeKind,omitempty"`
	}
	if !decodeStrictJSON(w, r, 16<<10, &input) || strings.TrimSpace(input.Query) == "" {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	limit := input.Limit
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	chain := memoryReadChainForClaims(claims, principal, input.ScopeKind)
	hits, err := searchMemoryMounts(r.Context(), h.cfg.Memory, chain, strings.TrimSpace(input.Query), limit)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "memory.search_failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"query": input.Query, "items": hits, "count": len(hits)})
}

func searchMemoryMounts(ctx context.Context, s store.Store, chain store.ReadChain, query string, limit int) ([]store.SearchHit, error) {
	if ms, ok := s.(store.MultiScopeSearcher); ok {
		return ms.SearchMultiScope(ctx, store.MultiScopeQuery{
			Mounts: chain.Mounts,
			Query:  query,
			TopK:   limit,
		})
	}
	return s.Search(ctx, store.SearchQuery{
		Scope: chain.Writable,
		Query: query,
		TopK:  limit,
	})
}
