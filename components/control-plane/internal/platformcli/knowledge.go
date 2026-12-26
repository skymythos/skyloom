package platformcli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/knowledge"
)

func knowledgeDelegation(claims Claims, principal iam.Principal) knowledge.TaskDelegation {
	orgID := strings.TrimSpace(claims.OrganizationID)
	if orgID == "" {
		for _, m := range principal.Memberships {
			if m.WorkspaceID == claims.WorkspaceID && m.OrganizationID != "" {
				orgID = m.OrganizationID
				break
			}
		}
	}
	taskID := ""
	execKind := claims.ScopeKind
	if claims.ScopeKind == ScopeTask {
		taskID = claims.ExecutionID
		execKind = ""
	}
	return knowledge.TaskDelegation{
		QualityPolicy:    claims.QualityPolicy,
		TaskID:           taskID,
		SubjectID:        principal.SubjectID,
		OrganizationID:   orgID,
		WorkspaceID:      claims.WorkspaceID,
		ExecutionKind:    execKind,
		PolicyID:         claims.KnowledgePolicyID,
		KnowledgeBaseIDs: claims.KnowledgeBaseIDs,
		ExpiresAt:        claims.ExpiresAt,
	}
}

func (h *Handler) handleKnowledgeRecall(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	if h.cfg.Knowledge == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "knowledge.unavailable")
		return
	}
	if strings.TrimSpace(claims.KnowledgePolicyID) == "" {
		writeErrorJSON(w, http.StatusForbidden, "knowledge.recall_unbound")
		return
	}
	var input struct {
		Query      string `json:"query"`
		Limit      int    `json:"limit"`
		WorkNodeID string `json:"workNodeId,omitempty"`
		Attempt    int    `json:"attempt,omitempty"`
	}
	if !decodeStrictJSON(w, r, 16<<10, &input) {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	if input.Limit == 0 {
		input.Limit = 8
	}
	ctx := knowledge.WithQualityContext(context.WithoutCancel(r.Context()), input.WorkNodeID, input.Attempt)
	result, err := h.cfg.Knowledge.RecallWithDelegation(ctx, knowledgeDelegation(claims, principal), input.Query, input.Limit)
	if err != nil {
		status, code := mapKnowledgeError(err)
		writeErrorJSON(w, status, code)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func handleKnowledgeQuality[T any](
	h *Handler,
	w http.ResponseWriter,
	r *http.Request,
	claims Claims,
	principal iam.Principal,
	submit func(context.Context, knowledge.TaskDelegation, T) (knowledge.QualityReceipt, error),
) {
	if h.cfg.Knowledge == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "knowledge.unavailable")
		return
	}
	if strings.TrimSpace(claims.KnowledgePolicyID) == "" {
		writeErrorJSON(w, http.StatusForbidden, "knowledge.recall_unbound")
		return
	}
	var input T
	if !decodeStrictJSON(w, r, 64<<10, &input) {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	receipt, err := submit(r.Context(), knowledgeDelegation(claims, principal), input)
	if err != nil {
		status, code := mapKnowledgeError(err)
		writeErrorJSON(w, status, code)
		return
	}
	writeJSON(w, http.StatusAccepted, receipt)
}

func (h *Handler) handleKnowledgeReport(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	handleKnowledgeQuality(h, w, r, claims, principal, h.cfg.Knowledge.ReportQualityWithDelegation)
}

func (h *Handler) handleKnowledgeHook(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	handleKnowledgeQuality(h, w, r, claims, principal, h.cfg.Knowledge.ReportQualityHookWithDelegation)
}

func (h *Handler) handleKnowledgeBasesList(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	h.callWorkspaceKnowledgeTool(w, r, claims, principal, "knowledge_bases_list__v1")
}

func (h *Handler) handleKnowledgeDocumentsList(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	h.callWorkspaceKnowledgeTool(w, r, claims, principal, "knowledge_documents_list__v1")
}

func (h *Handler) handleKnowledgeDocumentGet(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	h.callWorkspaceKnowledgeTool(w, r, claims, principal, "knowledge_document_get__v1")
}

func (h *Handler) handleKnowledgeDocumentSave(w http.ResponseWriter, r *http.Request, claims Claims, principal iam.Principal) {
	h.callWorkspaceKnowledgeTool(w, r, claims, principal, "knowledge_document_save__v1")
}

func (h *Handler) callWorkspaceKnowledgeTool(
	w http.ResponseWriter,
	r *http.Request,
	claims Claims,
	principal iam.Principal,
	toolName string,
) {
	if h.cfg.WorkspaceKnowledge == nil {
		writeErrorJSON(w, http.StatusServiceUnavailable, "knowledge.unavailable")
		return
	}
	if strings.TrimSpace(claims.KnowledgePolicyID) == "" || len(claims.KnowledgeBaseIDs) == 0 {
		writeErrorJSON(w, http.StatusForbidden, "knowledge.unbound")
		return
	}
	var payload map[string]any
	if !decodeLenientOrEmptyJSON(w, r, &payload) {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	if payload == nil {
		payload = map[string]any{}
	}
	if toolName != "knowledge_bases_list__v1" {
		kbID, _ := payload["knowledgeBaseId"].(string)
		if !slices.Contains(claims.KnowledgeBaseIDs, strings.TrimSpace(kbID)) {
			writeErrorJSON(w, http.StatusForbidden, "knowledge.forbidden")
			return
		}
	}
	args, err := json.Marshal(payload)
	if err != nil {
		writeErrorJSON(w, http.StatusBadRequest, "request.invalid")
		return
	}
	turn, scopeID := newTurnScope(claims, principal)
	tools, _, err := h.cfg.WorkspaceKnowledge.ResolveWorkspaceKnowledgeTools(r.Context(), principal, turn)
	if err != nil {
		status := mapToolErrorStatus(err)
		writeErrorJSON(w, status, mapToolErrorCode(err))
		return
	}
	out, status, errCode := executeRuntimeTool(r.Context(), tools, toolName, claims, scopeID, args)
	if errCode != "" {
		writeErrorJSON(w, status, errCode)
		return
	}
	if toolName == "knowledge_bases_list__v1" {
		out = filterKnowledgeBasesOutput(out, claims.KnowledgeBaseIDs)
	}
	writeRawJSON(w, http.StatusOK, out)
}

func filterKnowledgeBasesOutput(raw json.RawMessage, allowed []string) json.RawMessage {
	var envelope map[string]any
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return raw
	}
	items, ok := envelope["knowledgeBases"].([]any)
	if !ok {
		return raw
	}
	filtered := make([]any, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if id, _ := m["id"].(string); slices.Contains(allowed, id) {
			filtered = append(filtered, item)
		}
	}
	envelope["knowledgeBases"] = filtered
	if updated, err := json.Marshal(envelope); err == nil {
		return updated
	}
	return raw
}

func mapKnowledgeError(err error) (int, string) {
	switch {
	case errors.Is(err, knowledge.ErrInvalid):
		return http.StatusBadRequest, "request.invalid"
	case errors.Is(err, knowledge.ErrForbidden):
		return http.StatusForbidden, "knowledge.forbidden"
	case errors.Is(err, knowledge.ErrNotFound):
		return http.StatusNotFound, "knowledge.not_found"
	case errors.Is(err, knowledge.ErrConflict):
		return http.StatusConflict, "knowledge.conflict"
	default:
		return http.StatusInternalServerError, "knowledge.internal_error"
	}
}
