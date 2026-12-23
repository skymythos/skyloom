package knowledgehttp

import (
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strings"

	knowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

func (h *Handler) documentList(w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.knowledgeListQuery(w, r, "knowledgeBaseId")
	if !ok {
		return
	}
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		h.machineDocumentList(w, r, caller, principal, values.String("knowledgeBaseId"), page)
		return
	}
	value, total, err := h.knowledge().ListWorkspaceDocumentsPage(r.Context(), principal, values.String("knowledgeBaseId"), page.Page, page.Size)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, documentSummaries(value), total)
}

func (h *Handler) documentGet(w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.knowledgeQuery(w, r, documentQuerySpec())
	if !ok {
		return
	}
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		h.machineDocumentGet(w, r, caller, principal, values.String("knowledgeBaseId"), values.String("documentId"))
		return
	}
	value, err := h.knowledge().GetWorkspaceDocument(r.Context(), principal, values.String("knowledgeBaseId"), values.String("documentId"))
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, documentDetail(value))
}

func (h *Handler) documentHistory(w http.ResponseWriter, r *http.Request) {
	values, page, principal, ok := h.knowledgeListDocumentQuery(w, r)
	if !ok {
		return
	}
	value, err := h.knowledge().ListDocumentHistory(r.Context(), principal, values.String("knowledgeBaseId"), values.String("documentId"))
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, documentRevisions(slice(value, page)), len(value))
}

func (h *Handler) documentGetRevision(w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.knowledgeQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "knowledgeBaseId", Required: true}, {Name: "documentId", Required: true}, {Name: "revisionId", Required: true}}})
	if !ok {
		return
	}
	value, err := h.knowledge().GetDocumentRevision(r.Context(), principal, values.String("knowledgeBaseId"), values.String("documentId"), values.String("revisionId"))
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, documentRevisionDetail(value))
}

func (h *Handler) documentSaveDraft(w http.ResponseWriter, r *http.Request) {
	var input saveDraftRequest
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	if !validSaveDraftRequest(r.URL.Path, input) {
		h.knowledgeFailure(w, r, knowledge.ErrInvalid)
		return
	}
	domainInput := input.domain()
	parentPath, err := h.resolveKnowledgeFolderPath(r.Context(), principal, input.KnowledgeBaseID, input.DestinationFolderID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	if parentPath != "" {
		domainInput.ParentPath = parentPath
	}
	value, err := h.knowledge().SaveDocumentDraft(r.Context(), principal, domainInput)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	status := http.StatusOK
	if input.DocumentID == "" {
		status = http.StatusCreated
	}
	response.Write(w, r, status, documentDetail(value))
}

func validSaveDraftRequest(path string, input saveDraftRequest) bool {
	if strings.HasSuffix(path, "/save") && input.ExpectedRevision == nil {
		return false
	}
	if strings.HasSuffix(path, "/save-draft") && (input.Path != "" || input.ParentPath != "") {
		return false
	}
	return input.DocumentID == "" || input.DestinationFolderID == ""
}

func (h *Handler) documentMove(w http.ResponseWriter, r *http.Request) {
	var input moveDocumentRequest
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	documents, err := h.knowledge().ListWorkspaceDocuments(r.Context(), principal, input.KnowledgeBaseID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	currentPath := ""
	for _, document := range documents {
		if document.ID == input.DocumentID {
			currentPath = document.Path // transport-only lookup; this path is never returned.
			break
		}
	}
	if currentPath == "" {
		h.knowledgeFailure(w, r, knowledge.ErrNotFound)
		return
	}
	parentPath, err := h.resolveKnowledgeFolderPath(r.Context(), principal, input.KnowledgeBaseID, input.DestinationFolderID)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	value, err := h.knowledge().MoveWorkspaceDocument(r.Context(), principal, knowledge.MoveDocumentInput{KnowledgeBaseID: input.KnowledgeBaseID, DocumentID: input.DocumentID, Path: path.Join(parentPath, path.Base(currentPath)), Title: input.Title, ExpectedDraftRevision: requestRevision(input.ExpectedRevision, input.ExpectedDraftRevision)})
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, documentDetail(value))
}

func (h *Handler) documentArchive(w http.ResponseWriter, r *http.Request) {
	var input knowledge.ArchiveDocumentInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	input.ExpectedDraftRevision = requestRevision(input.ExpectedRevision, input.ExpectedDraftRevision)
	if err := h.knowledge().ArchiveWorkspaceDocument(r.Context(), principal, input); err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"archived": true})
}

func (h *Handler) documentPublish(w http.ResponseWriter, r *http.Request) {
	var input knowledge.PublishDocumentInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().PublishWorkspaceDocument(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.Accepted(w, r, documentRevision(value))
}

func (h *Handler) documentRetryIndex(w http.ResponseWriter, r *http.Request) {
	var input knowledge.RetryDocumentIndexInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	retry, ok := h.knowledge().(documentIndexRetryService)
	if !ok {
		h.knowledgeFailure(w, r, knowledge.ErrBackendUnavailable)
		return
	}
	value, err := retry.RetryWorkspaceDocumentIndex(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.Accepted(w, r, documentRevision(value))
}

func (h *Handler) documentRestore(w http.ResponseWriter, r *http.Request) {
	var input knowledge.RestoreDocumentInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	input.ExpectedDraftRevision = requestRevision(input.ExpectedRevision, input.ExpectedDraftRevision)
	value, err := h.knowledge().RestoreDocumentRevision(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, documentDetail(value))
}

func (h *Handler) documentCreateManual(w http.ResponseWriter, r *http.Request) {
	var input knowledge.CreateManualDocumentInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().CreateManualDocument(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) documentGetManual(w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.knowledgeQuery(w, r, documentQuerySpec())
	if !ok {
		return
	}
	value, err := h.knowledge().GetManualDocument(r.Context(), principal, values.String("knowledgeBaseId"), values.String("documentId"))
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) documentUpdateManual(w http.ResponseWriter, r *http.Request) {
	var input knowledge.UpdateManualDocumentInput
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().UpdateManualDocument(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) documentUpload(w http.ResponseWriter, r *http.Request) {
	principal, ok := h.knowledgePrincipal(w, r)
	if !ok {
		return
	}
	if h.config.Knowledge == nil {
		h.unavailable(w, r, "knowledge")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxKnowledgeUploadBytes+(1<<20))
	if err := r.ParseMultipartForm(maxKnowledgeUploadBytes + (1 << 20)); err != nil {
		h.invalid(w, r)
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		h.invalid(w, r)
		return
	}
	defer func() { _ = file.Close() }()
	name := filepath.Base(strings.TrimSpace(header.Filename))
	content, err := io.ReadAll(io.LimitReader(file, maxKnowledgeUploadBytes+1))
	if err != nil || name == "" || len(content) == 0 || len(content) > maxKnowledgeUploadBytes {
		h.invalid(w, r)
		return
	}
	value, err := h.knowledge().UploadDocument(r.Context(), principal, knowledge.UploadDocumentInput{KnowledgeBaseID: strings.TrimSpace(r.FormValue("knowledgeBaseId")), Path: strings.TrimSpace(r.FormValue("path")), FileName: name, ContentType: header.Header.Get("Content-Type"), Content: content})
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.Created(w, r, value)
}

func (h *Handler) documentContent(w http.ResponseWriter, r *http.Request) {
	values, principal, ok := h.knowledgeQuery(w, r, decode.Spec{Fields: []decode.Field{{Name: "knowledgeBaseId", Required: true}, {Name: "documentId", Required: true}, {Name: "revisionId"}}})
	if !ok {
		return
	}
	if caller, isMachine := openapikey.CallerFromContext(r.Context()); isMachine {
		h.machineDocumentContent(w, r, caller, principal, values.String("knowledgeBaseId"), values.String("documentId"), values.String("revisionId"))
		return
	}
	value, err := h.knowledge().GetAssetContent(r.Context(), principal, values.String("knowledgeBaseId"), values.String("documentId"), values.String("revisionId"))
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	writeAssetContent(w, value)
}

func (h *Handler) grantSave(w http.ResponseWriter, r *http.Request) {
	var input knowledge.SaveGrantRequest
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	value, err := h.knowledge().SaveGrant(r.Context(), principal, input)
	if err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) grantRevoke(w http.ResponseWriter, r *http.Request) {
	var input struct {
		KnowledgeBaseID string `json:"knowledgeBaseId"`
		GrantID         string `json:"grantId"`
	}
	principal, ok := h.knowledgeBody(w, r, &input)
	if !ok {
		return
	}
	if err := h.knowledge().RevokeGrant(r.Context(), principal, input.KnowledgeBaseID, input.GrantID); err != nil {
		h.knowledgeFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"revoked": true})
}
