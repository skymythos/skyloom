package knowledgehttp

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	project "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

type idRequest struct {
	KnowledgeBaseID string `json:"knowledgeBaseId"`
}

type saveDraftRequest struct {
	KnowledgeBaseID       string  `json:"knowledgeBaseId"`
	DocumentID            string  `json:"documentId,omitempty"`
	DestinationFolderID   string  `json:"destinationFolderId,omitempty"`
	Path                  string  `json:"path,omitempty"`
	ParentPath            string  `json:"parentPath,omitempty"`
	ExpectedRevision      *uint64 `json:"expectedRevision,omitempty"`
	Title                 string  `json:"title"`
	Content               string  `json:"content"`
	ContentType           string  `json:"contentType,omitempty"`
	ExpectedDraftRevision uint64  `json:"expectedDraftRevision"`
}

// moveDocumentRequest uses a stable folder identity. The persistence path is
// deliberately resolved inside this adapter and is never exposed as API data.
type moveDocumentRequest struct {
	KnowledgeBaseID       string  `json:"knowledgeBaseId"`
	DocumentID            string  `json:"documentId"`
	DestinationFolderID   string  `json:"destinationFolderId,omitempty"`
	Title                 string  `json:"title,omitempty"`
	ExpectedRevision      *uint64 `json:"expectedRevision,omitempty"`
	ExpectedDraftRevision uint64  `json:"expectedDraftRevision"`
}

func (v saveDraftRequest) domain() knowledge.SaveDocumentDraftInput {
	return knowledge.SaveDocumentDraftInput{KnowledgeBaseID: v.KnowledgeBaseID, DocumentID: v.DocumentID, Title: v.Title, Content: v.Content, ContentType: v.ContentType, Path: v.Path, ParentPath: v.ParentPath, ExpectedDraftRevision: requestRevision(v.ExpectedRevision, v.ExpectedDraftRevision)}
}

func requestRevision(value *uint64, legacy uint64) uint64 {
	if value != nil {
		return *value
	}
	return legacy
}

func (h *Handler) resolveKnowledgeFolderPath(ctx context.Context, principal knowledge.Principal, knowledgeBaseID, folderID string) (string, error) {
	if strings.TrimSpace(folderID) == "" {
		return "", nil
	}
	folders, err := h.knowledge().ListFolders(ctx, principal, knowledgeBaseID)
	if err != nil {
		return "", err
	}
	for _, folder := range folders {
		if folder.ID == folderID {
			return folder.Path, nil
		}
	}
	return "", knowledge.ErrNotFound
}

func documentQuerySpec() decode.Spec {
	return decode.Spec{Fields: []decode.Field{{Name: "knowledgeBaseId", Required: true}, {Name: "documentId", Required: true}}}
}

func (h *Handler) knowledgeListDocumentQuery(w http.ResponseWriter, r *http.Request) (decode.Values, decode.Page, knowledge.Principal, bool) {
	values, principal, ok := h.knowledgeQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "knowledgeBaseId", Required: true}, {Name: "documentId", Required: true}, {Name: "page"}, {Name: "size"}}})
	if !ok {
		return decode.Values{}, decode.Page{}, knowledge.Principal{}, false
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, knowledge.Principal{}, false
	}
	return values, page, principal, true
}

func (h *Handler) knowledgeListQuery(w http.ResponseWriter, r *http.Request, resourceID string) (decode.Values, decode.Page, knowledge.Principal, bool) {
	fields := []decode.Field{{Name: "page"}, {Name: "size"}}
	if resourceID != "" {
		fields = append([]decode.Field{{Name: resourceID, Required: true}}, fields...)
	}
	values, principal, ok := h.knowledgeQuery(w, r, decode.Spec{Fields: fields})
	if !ok {
		return decode.Values{}, decode.Page{}, knowledge.Principal{}, false
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, knowledge.Principal{}, false
	}
	return values, page, principal, true
}

func (h *Handler) knowledgeQuery(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, knowledge.Principal, bool) {
	values, err := decode.Query(r, spec)
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, knowledge.Principal{}, false
	}
	principal, ok := h.knowledgePrincipal(w, r)
	return values, principal, ok
}

func (h *Handler) knowledgeBody(w http.ResponseWriter, r *http.Request, target any) (knowledge.Principal, bool) {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		h.invalid(w, r)
		return knowledge.Principal{}, false
	}
	return h.knowledgePrincipal(w, r)
}

func (h *Handler) knowledgePrincipal(w http.ResponseWriter, r *http.Request) (knowledge.Principal, bool) {
	if h.config.Knowledge == nil {
		h.unavailable(w, r, "knowledge")
		return knowledge.Principal{}, false
	}
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		return machineKnowledgePrincipal(caller), true
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return knowledge.Principal{}, false
	}
	return projectKnowledgePrincipal(principal), true
}

func (h *Handler) iamQuery(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, iam.Principal, bool) {
	values, err := decode.Query(r, spec)
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, iam.Principal{}, false
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return decode.Values{}, iam.Principal{}, false
	}
	return values, principal, true
}

func (h *Handler) iamBody(w http.ResponseWriter, r *http.Request, target any) (iam.Principal, bool) {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		h.invalid(w, r)
		return iam.Principal{}, false
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return iam.Principal{}, false
	}
	return principal, true
}

func (h *Handler) iamListQuery(w http.ResponseWriter, r *http.Request, fields []decode.Field) (decode.Values, decode.Page, iam.Principal, bool) {
	fields = append(fields, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	values, principal, ok := h.iamQuery(w, r, decode.Spec{Fields: fields})
	if !ok {
		return decode.Values{}, decode.Page{}, iam.Principal{}, false
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, iam.Principal{}, false
	}
	return values, page, principal, true
}

func (h *Handler) knowledge() KnowledgeService    { return h.config.Knowledge }
func (h *Handler) projects() project.Service      { return h.config.Projects }
func (h *Handler) memory() personalmemory.Service { return h.config.Memory }

func (h *Handler) projectsAvailable(w http.ResponseWriter, r *http.Request) bool {
	if h.config.Projects == nil {
		h.unavailable(w, r, "project")
		return false
	}
	return true
}

func (h *Handler) memoryAvailable(w http.ResponseWriter, r *http.Request) bool {
	if h.config.Memory == nil {
		h.unavailable(w, r, "memory")
		return false
	}
	return true
}

func projectKnowledgePrincipal(value iam.Principal) knowledge.Principal {
	result := knowledge.Principal{SubjectID: value.SubjectID, WorkspaceIDs: append([]string(nil), value.WorkspaceIDs...), WorkspaceOrganizations: map[string]string{}, SystemAdmin: value.IsPlatformAdmin(), PlatformOperator: value.CanOperatePlatform()}
	for _, membership := range value.Memberships {
		if membership.OrganizationID != "" && !has(result.OrganizationIDs, membership.OrganizationID) {
			result.OrganizationIDs = append(result.OrganizationIDs, membership.OrganizationID)
		}
		result.WorkspaceOrganizations[membership.WorkspaceID] = membership.OrganizationID
		if !has(result.WorkspaceIDs, membership.WorkspaceID) {
			result.WorkspaceIDs = append(result.WorkspaceIDs, membership.WorkspaceID)
		}
		if membership.Role == iam.WorkspaceAdmin {
			result.WorkspaceAdminIDs = append(result.WorkspaceAdminIDs, membership.WorkspaceID)
		}
		if membership.Role == iam.WorkspaceViewer {
			result.WorkspaceViewerIDs = append(result.WorkspaceViewerIDs, membership.WorkspaceID)
		}
	}
	if value.HasRole(iam.RoleWorkspaceAdmin) {
		result.WorkspaceAdminIDs = append(result.WorkspaceAdminIDs, value.WorkspaceIDs...)
	}
	return result
}

func has(values []string, want string) bool {
	return slices.Contains(values, want)
}

func (h *Handler) invalid(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "The request is invalid."})
}

func (h *Handler) unavailable(w http.ResponseWriter, r *http.Request, domain string) {
	response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: domain + ".unavailable", Info: "The service is unavailable."})
}

func (h *Handler) authFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "You are not authorized for this operation."})
}

var (
	knowledgeErrorRules = []response.ErrorRule{
		response.Rule(knowledge.ErrForbidden, http.StatusForbidden, "knowledge.forbidden", "Knowledge access is forbidden."),
		response.Rule(knowledge.ErrRuntimeNotConfigured, http.StatusServiceUnavailable, "knowledge.runtime_not_configured", "知识服务尚未配置，请联系平台管理员完成知识服务部署与组织运行配置。"),
		response.Rule(knowledge.ErrNotFound, http.StatusNotFound, "knowledge.not_found", "The Knowledge resource was not found."),
		response.Rule(knowledge.ErrRevisionConflict, http.StatusConflict, "knowledge.revision_conflict", "The Knowledge resource has changed."),
		response.Rule(knowledge.ErrConflict, http.StatusConflict, "knowledge.conflict", "The Knowledge command conflicts with current state."),
		response.Rule(knowledge.ErrReleasePending, http.StatusConflict, "knowledge.release_pending", "The Knowledge release is not ready."),
		response.Rule(knowledge.ErrInvalid, http.StatusBadRequest, "request.invalid", "The request is invalid."),
		response.Rule(knowledge.ErrGraphUnsupported, http.StatusNotImplemented, "knowledge.graph_unsupported", "The Knowledge backend does not support graph reads."),
		response.Rule(knowledge.ErrBackendUnavailable, http.StatusBadGateway, "knowledge.backend_unavailable", "The Knowledge backend is unavailable."),
	}
	projectErrorRules = []response.ErrorRule{
		response.Rule(project.ErrForbidden, http.StatusForbidden, "project.forbidden", "Project access is forbidden."),
		response.Rule(project.ErrNotFound, http.StatusNotFound, "project.not_found", "The Project was not found."),
		response.Rule(project.ErrConflict, http.StatusConflict, "project.conflict", "The Project already exists."),
		response.Rule(project.ErrInvalid, http.StatusBadRequest, "request.invalid", "The request is invalid."),
	}
	memoryErrorRules = []response.ErrorRule{
		response.Rule(personalmemory.ErrForbidden, http.StatusForbidden, "memory.forbidden", "Personal Memory access is forbidden."),
		response.Rule(personalmemory.ErrNotFound, http.StatusNotFound, "memory.not_found", "The Personal Memory resource was not found."),
		response.Rule(personalmemory.ErrRevisionConflict, http.StatusConflict, "memory.revision_conflict", "The Personal Memory has changed."),
		response.Rule(personalmemory.ErrUnavailable, http.StatusServiceUnavailable, "memory.unavailable", "Personal Memory is unavailable."),
		response.Rule(personalmemory.ErrSensitive, http.StatusUnprocessableEntity, "memory.sensitive_content", "Sensitive material cannot be stored in Personal Memory."),
		response.Rule(personalmemory.ErrInvalid, http.StatusBadRequest, "request.invalid", "The request is invalid."),
	}
)

func (h *Handler) knowledgeFailure(w http.ResponseWriter, r *http.Request, err error) {
	response.WriteMappedError(w, r, err, response.Fault{Status: http.StatusInternalServerError, Code: "knowledge.operation_failed", Info: "The Knowledge operation failed."}, knowledgeErrorRules...)
}

func (h *Handler) projectFailure(w http.ResponseWriter, r *http.Request, err error) {
	response.WriteMappedError(w, r, err, response.Fault{Status: http.StatusInternalServerError, Code: "project.operation_failed", Info: "The Project operation failed."}, projectErrorRules...)
}

func (h *Handler) memoryFailure(w http.ResponseWriter, r *http.Request, err error) {
	response.WriteMappedError(w, r, err, response.Fault{Status: http.StatusInternalServerError, Code: "memory.operation_failed", Info: "The Personal Memory operation failed."}, memoryErrorRules...)
}

func slice[T any](values []T, page decode.Page) []T {
	start := (page.Page - 1) * page.Size
	if start >= len(values) {
		return []T{}
	}
	end := min(start+page.Size, len(values))
	return values[start:end]
}

func commandPage(page, size int) (decode.Page, error) {
	if page == 0 {
		page = decode.DefaultPage
	}
	if size == 0 {
		size = decode.DefaultSize
	}
	if page < 1 || size < 1 || size > decode.MaxSize {
		return decode.Page{}, decode.ErrInvalidPagination
	}
	return decode.Page{Page: page, Size: size}, nil
}
