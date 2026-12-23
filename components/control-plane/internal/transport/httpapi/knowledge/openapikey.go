package knowledgehttp

import (
	"context"
	"mime"
	"net/http"
	"sort"
	"strings"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type knowledgeBaseSearcher interface {
	SearchInBase(context.Context, knowledge.Principal, string, string, int) ([]knowledge.SearchHit, error)
}

var exposedMachineRoutes = map[string]bool{
	http.MethodGet + " " + prefix + "knowledge-base/list-workspace": true,
	http.MethodPost + " " + prefix + "knowledge-base/search":        true,
	http.MethodGet + " " + prefix + "knowledge-document/list":       true,
	http.MethodGet + " " + prefix + "knowledge-document/get":        true,
	http.MethodGet + " " + prefix + "knowledge-document/content":    true,
}

func isExposedMachineRoute(method, path string) bool {
	return exposedMachineRoutes[method+" "+path]
}

func machineKnowledgePrincipal(caller openapikey.Caller) knowledge.Principal {
	return knowledge.Principal{
		SubjectID:         "openapi-key:" + caller.KeyID,
		WorkspaceIDs:      []string{caller.WorkspaceID},
		WorkspaceAdminIDs: []string{caller.WorkspaceID},
	}
}

func isWorkspaceOwnedBase(base knowledge.KnowledgeBase, workspaceID string) bool {
	return base.Scope != knowledge.KnowledgeScopeSelf && base.OwnerWorkspaceID == workspaceID
}

func denyMachineResource(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{
		Status: http.StatusForbidden,
		Code:   "openapikey.resource_not_granted",
		Info:   "OpenAPI key is not authorized for this resource.",
	})
}

func notFoundPublishedDocument(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{
		Status: http.StatusNotFound,
		Code:   "request.not_found",
		Info:   "Published document was not found.",
	})
}

func (h *Handler) authorizeMachineKnowledgeBase(w http.ResponseWriter, r *http.Request, caller openapikey.Caller, principal knowledge.Principal, scope openapikey.Scope, kbID string) bool {
	if !caller.Allows(scope, openapikey.ResourceKnowledgeBase, kbID) {
		denyMachineResource(w, r)
		return false
	}
	detail, err := h.knowledge().GetMetadata(r.Context(), principal, kbID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return false
	}
	if !isWorkspaceOwnedBase(detail.KnowledgeBase, caller.WorkspaceID) {
		denyMachineResource(w, r)
		return false
	}
	return true
}

func (h *Handler) machineListWorkspace(w http.ResponseWriter, r *http.Request, caller openapikey.Caller, principal knowledge.Principal, workspaceID string, page decode.Page) {
	if workspaceID != caller.WorkspaceID {
		denyMachineResource(w, r)
		return
	}
	bases, err := h.knowledge().ListWorkspace(r.Context(), principal, caller.WorkspaceID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	filtered := filterAuthorizedWorkspaceBases(bases, caller, openapikey.ScopeKnowledgeBasesSearch)
	response.List(w, r, http.StatusOK, slice(filtered, page), len(filtered))
}

func filterAuthorizedWorkspaceBases(bases []knowledge.KnowledgeBase, caller openapikey.Caller, scope openapikey.Scope) []knowledge.KnowledgeBase {
	filtered := make([]knowledge.KnowledgeBase, 0, len(bases))
	for _, base := range bases {
		if isWorkspaceOwnedBase(base, caller.WorkspaceID) && caller.Allows(scope, openapikey.ResourceKnowledgeBase, base.ID) {
			filtered = append(filtered, base)
		}
	}
	return filtered
}

func (h *Handler) machineSearch(w http.ResponseWriter, r *http.Request, caller openapikey.Caller, principal knowledge.Principal, kbID, query string, page decode.Page) {
	searcher, supported := h.knowledge().(knowledgeBaseSearcher)
	if !supported {
		h.unavailable(w, r, "knowledge")
		return
	}
	if kbID != "" {
		if !h.authorizeMachineKnowledgeBase(w, r, caller, principal, openapikey.ScopeKnowledgeBasesSearch, kbID) {
			return
		}
		hits, err := searcher.SearchInBase(r.Context(), principal, kbID, query, decode.MaxSize)
		if err != nil {
			h.knowledgeFailure(w, r, err)
			return
		}
		response.List(w, r, http.StatusOK, slice(hits, page), len(hits))
		return
	}
	if strings.TrimSpace(query) == "" {
		h.invalid(w, r)
		return
	}
	hits, err := h.searchAuthorizedWorkspaceBases(r.Context(), caller, principal, searcher, query)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, slice(hits, page), len(hits))
}

func (h *Handler) searchAuthorizedWorkspaceBases(ctx context.Context, caller openapikey.Caller, principal knowledge.Principal, searcher knowledgeBaseSearcher, query string) ([]knowledge.SearchHit, error) {
	bases, err := h.knowledge().ListWorkspace(ctx, principal, caller.WorkspaceID)
	if err != nil {
		return nil, err
	}
	allowed := filterAuthorizedWorkspaceBases(bases, caller, openapikey.ScopeKnowledgeBasesSearch)
	hits := []knowledge.SearchHit{}
	for _, base := range allowed {
		part, err := searcher.SearchInBase(ctx, principal, base.ID, query, decode.MaxSize)
		if err != nil {
			return nil, err
		}
		hits = append(hits, part...)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > decode.MaxSize {
		hits = hits[:decode.MaxSize]
	}
	return hits, nil
}

func (h *Handler) machineDocumentList(w http.ResponseWriter, r *http.Request, caller openapikey.Caller, principal knowledge.Principal, kbID string, page decode.Page) {
	if !h.authorizeMachineKnowledgeBase(w, r, caller, principal, openapikey.ScopeKnowledgeDocumentsRead, kbID) {
		return
	}
	docs, err := h.knowledge().ListWorkspaceDocuments(r.Context(), principal, kbID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	published := make([]knowledge.DocumentSummary, 0, len(docs))
	for _, doc := range docs {
		if doc.PublishedRevisionID == "" {
			continue
		}
		doc.DraftDirty = false
		doc.CurrentRevisionID = doc.PublishedRevisionID
		published = append(published, doc)
	}
	response.List(w, r, http.StatusOK, documentSummaries(slice(published, page)), len(published))
}

func (h *Handler) machineDocumentGet(w http.ResponseWriter, r *http.Request, caller openapikey.Caller, principal knowledge.Principal, kbID, docID string) {
	if !h.authorizeMachineKnowledgeBase(w, r, caller, principal, openapikey.ScopeKnowledgeDocumentsRead, kbID) {
		return
	}
	doc, err := h.knowledge().GetWorkspaceDocument(r.Context(), principal, kbID, docID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	if doc.PublishedRevisionID == "" {
		notFoundPublishedDocument(w, r)
		return
	}
	if doc.DraftDirty {
		rev, revErr := h.knowledge().GetDocumentRevision(r.Context(), principal, kbID, docID, doc.PublishedRevisionID)
		if revErr != nil {
			h.knowledgeFailure(w, r, revErr)
			return
		}
		doc.Content, doc.Title, doc.Path, doc.ContentType = rev.Content, rev.Title, rev.Path, rev.ContentType
	}
	doc.DraftDirty = false
	doc.CurrentRevisionID = doc.PublishedRevisionID
	doc.CanManage = false
	doc.CanDelete = false
	response.OK(w, r, documentDetail(doc))
}

func (h *Handler) machineDocumentContent(w http.ResponseWriter, r *http.Request, caller openapikey.Caller, principal knowledge.Principal, kbID, docID, reqRev string) {
	if !h.authorizeMachineKnowledgeBase(w, r, caller, principal, openapikey.ScopeKnowledgeDocumentsRead, kbID) {
		return
	}
	doc, err := h.knowledge().GetWorkspaceDocument(r.Context(), principal, kbID, docID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	if doc.PublishedRevisionID == "" || (reqRev != "" && reqRev != doc.PublishedRevisionID) {
		notFoundPublishedDocument(w, r)
		return
	}
	value, err := h.knowledge().GetAssetContent(r.Context(), principal, kbID, docID, doc.PublishedRevisionID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	writeAssetContent(w, value)
}

func writeAssetContent(w http.ResponseWriter, value knowledge.AssetContent) {
	disposition := "inline"
	if value.ContentType == "image/svg+xml" {
		disposition = "attachment"
	}
	w.Header().Set("Content-Type", value.ContentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": value.FileName}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(value.Content)
}
