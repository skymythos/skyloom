package knowledgehttp

import (
	"context"
	"net/http"
	"strings"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) knowledgeBaseListWorkspace(w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.knowledgeListQuery(w, r, "workspaceId")
	if !ok {
		return
	}
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		h.machineListWorkspace(w, r, caller, principal, values.String("workspaceId"), page)
		return
	}
	value, err := h.knowledge().ListWorkspace(r.Context(), principal, values.String("workspaceId"))
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, slice(value, page), len(value))
}

// strictOptionalBool accepts only an absent value, "true" or "false". Other
// spellings, including an empty parameter, are rejected instead of being
// coerced into an index-progress mode.
func strictOptionalBool(values []string) (bool, bool) {
	if len(values) == 0 {
		return true, true
	}
	switch values[0] {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func (h *Handler) knowledgeBaseGet(w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.knowledgeQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "knowledgeBaseId", Required: true}, {Name: "includeIndexProgress"}}})
	if !ok {
		return
	}
	includeProgress, ok := strictOptionalBool(values.Strings("includeIndexProgress"))
	if !ok {
		h.invalid(w, r)
		return
	}
	var value knowledge.Detail
	var err error
	if includeProgress {
		value, err = h.knowledge().GetDetail(r.Context(), principal, values.String("knowledgeBaseId"))
	} else {
		value, err = h.knowledge().GetMetadata(r.Context(), principal, values.String("knowledgeBaseId"))
	}
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, knowledgeDetail(value))
}

func (h *Handler) knowledgeBaseListAccessible(w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.knowledgeQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId"}, {Name: "page"}, {Name: "size"}}})
	if !ok {
		return
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return
	}
	workspaceID := strings.TrimSpace(values.String("workspaceId"))
	if len(values.Strings("workspaceId")) > 0 && workspaceID == "" {
		h.invalid(w, r)
		return
	}
	var value []knowledge.KnowledgeBase
	if workspaceID != "" {
		value, err = h.knowledge().ListAccessibleInWorkspace(r.Context(), principal, workspaceID)
	} else {
		value, err = h.knowledge().ListAccessible(r.Context(), principal)
	}
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, slice(value, page), len(value))
}

type graphQueryInput struct {
	KnowledgeBaseID string `json:"knowledgeBaseId"`
	Query           string `json:"query"`
	MaxDepth        *int   `json:"maxDepth"`
	MaxNodes        *int   `json:"maxNodes"`
}

func validGraphBounds(input graphQueryInput) bool {
	if strings.TrimSpace(input.KnowledgeBaseID) == "" || len([]rune(input.Query)) > 256 {
		return false
	}
	if input.MaxDepth != nil && (*input.MaxDepth < 1 || *input.MaxDepth > 3) {
		return false
	}
	return input.MaxNodes == nil || (*input.MaxNodes >= 1 && *input.MaxNodes <= 200)
}

func buildGraphRequest(input graphQueryInput) (knowledge.GraphRequest, bool) {
	if !validGraphBounds(input) {
		return knowledge.GraphRequest{}, false
	}
	request := knowledge.GraphRequest{KnowledgeBaseID: input.KnowledgeBaseID, Query: input.Query}
	if input.MaxDepth != nil {
		request.MaxDepth = *input.MaxDepth
	}
	if input.MaxNodes != nil {
		request.MaxNodes = *input.MaxNodes
	}
	return request, true
}

func (h *Handler) knowledgeBaseGraph(w http.ResponseWriter, r *http.Request) {
	var input graphQueryInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	request, valid := buildGraphRequest(input)
	if !valid {
		h.invalid(w, r)
		return
	}
	value, err := h.knowledge().GetGraph(r.Context(), principal, request)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) knowledgeBaseSearch(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Query           string `json:"query"`
		KnowledgeBaseID string `json:"knowledgeBaseId"`
		Page            int    `json:"page"`
		Size            int    `json:"size"`
	}
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	page, err := commandPage(input.Page, input.Size)
	if err != nil {
		h.invalid(w, r)
		return
	}
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		h.machineSearch(w, r, caller, principal, input.KnowledgeBaseID, input.Query, page)
		return
	}
	// Knowledge search has a governed, deterministic top-100 result window.
	// total is exact for that window and pages are stable over the same query
	// snapshot; callers needing fresh ranking issue a new search command.
	var value []knowledge.SearchHit
	if input.KnowledgeBaseID == "" {
		value, err = h.knowledge().Search(r.Context(), principal, input.Query, decode.MaxSize)
	} else {
		searcher, supported := h.knowledge().(interface {
			SearchInBase(context.Context, knowledge.Principal, string, string, int) ([]knowledge.SearchHit, error)
		})
		if !supported {
			h.unavailable(w, r, "knowledge")
			return
		}
		value, err = searcher.SearchInBase(r.Context(), principal, input.KnowledgeBaseID, input.Query, decode.MaxSize)
	}
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, slice(value, page), len(value))
}

func (h *Handler) knowledgeBaseCreate(w http.ResponseWriter, r *http.Request) {
	var input knowledge.CreateKnowledgeBaseRequest
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().CreateKnowledgeBase(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) knowledgeBaseArchive(w http.ResponseWriter, r *http.Request) {
	var input idRequest
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().Archive(r.Context(), principal, input.KnowledgeBaseID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) knowledgeBasePurge(w http.ResponseWriter, r *http.Request) {
	var input idRequest
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().Purge(r.Context(), principal, input.KnowledgeBaseID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) folderList(w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.knowledgeListQuery(w, r, "knowledgeBaseId")
	if !ok {
		return
	}
	value, err := h.knowledge().ListFolders(r.Context(), principal, values.String("knowledgeBaseId"))
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, slice(value, page), len(value))
}

func (h *Handler) folderCreate(w http.ResponseWriter, r *http.Request) {
	var input knowledge.CreateFolderInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().CreateFolder(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) folderMove(w http.ResponseWriter, r *http.Request) {
	var input knowledge.MoveFolderInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().MoveFolder(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) folderArchive(w http.ResponseWriter, r *http.Request) {
	var input knowledge.ArchiveFolderInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	if err := h.knowledge().ArchiveFolder(r.Context(), principal, input); err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"archived": true})
}
