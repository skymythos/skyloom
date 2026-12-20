// Package workflow exposes the Workflow registry and design command/query API.
// It deliberately depends on domain services, never on a legacy transport handler.
package workflow

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	flowdesign "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring"
	workflowartifact "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/authoring/artifact"
	flowregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow"
	stageregistry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/worknode"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
)

const apiPrefix = "/api/v1/"

// Services contains only Workflow domain ports. Runtime-worknode operations are
// intentionally owned by the Task adapter and are not routed here.
type Services struct {
	Flows        flowregistry.Service
	Generated    planningstore.GeneratedStore
	Promotion    flowdesign.GeneratedPromoter
	WorkNodes    stageregistry.Service
	Design       flowdesign.MutationService
	Dependencies DependencyValidator
	Employees    EmployeeValidator
}

// Handler is a thin HTTP adapter over the workflow registry/design services.
type Handler struct{ services Services }

// New constructs an adapter. Missing services are reported as safe 503 faults
// when an operation requires them, rather than silently substituting memory.
func New(services Services) *Handler { return &Handler{services: services} }

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil {
		response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "workflow.unavailable", Info: "Workflow service is unavailable."})
		return
	}
	switch r.Method + " " + r.URL.Path {
	case http.MethodGet + " " + apiPrefix + "flow/list":
		h.listFlows(w, r)
	case http.MethodGet + " " + apiPrefix + "flow/get":
		h.getFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/import-draft":
		h.importFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/save-draft":
		h.saveFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/delete":
		h.deleteFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/discard-draft":
		h.discardFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/publish":
		h.publishFlow(w, r)
	case http.MethodGet + " " + apiPrefix + "flow/generated-get":
		h.getGeneratedFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/generated-approve":
		h.approveGeneratedFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/generated-promote":
		h.promoteGeneratedFlow(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/design-apply-changes":
		h.applyFlowDesign(w, r)
	case http.MethodPost + " " + apiPrefix + "flow/worknode-extract":
		h.extractWorkNode(w, r)
	case http.MethodGet + " " + apiPrefix + "worknode/list":
		h.listStages(w, r)
	case http.MethodPost + " " + apiPrefix + "worknode/import-draft":
		h.importStage(w, r)
	case http.MethodPost + " " + apiPrefix + "worknode/save-draft":
		h.saveStage(w, r)
	case http.MethodPost + " " + apiPrefix + "worknode/discard-draft":
		h.discardStage(w, r)
	case http.MethodPost + " " + apiPrefix + "worknode/publish":
		h.publishStage(w, r)
	case http.MethodPost + " " + apiPrefix + "worknode/delete":
		h.deleteStage(w, r)
	case http.MethodPost + " " + apiPrefix + "worknode/move-tag":
		h.moveWorkNodeTag(w, r)
	case http.MethodPost + " " + apiPrefix + "worknode/design-apply-changes":
		h.applyWorkNodeDesign(w, r)
	default:
		if allowedMethod, known := workflowMethods[r.URL.Path]; known {
			w.Header().Set("Allow", allowedMethod)
			response.Failure(w, r, response.Fault{Status: http.StatusMethodNotAllowed, Code: "request.method_not_allowed", Info: "This operation does not support that HTTP method."})
			return
		}
		response.Failure(w, r, response.Fault{Status: http.StatusNotFound, Code: "request.not_found", Info: "The requested operation was not found."})
	}
}

var workflowMethods = map[string]string{
	apiPrefix + "flow/list":                     http.MethodGet,
	apiPrefix + "flow/get":                      http.MethodGet,
	apiPrefix + "flow/import-draft":             http.MethodPost,
	apiPrefix + "flow/save-draft":               http.MethodPost,
	apiPrefix + "flow/delete":                   http.MethodPost,
	apiPrefix + "flow/discard-draft":            http.MethodPost,
	apiPrefix + "flow/publish":                  http.MethodPost,
	apiPrefix + "flow/generated-get":            http.MethodGet,
	apiPrefix + "flow/generated-approve":        http.MethodPost,
	apiPrefix + "flow/generated-promote":        http.MethodPost,
	apiPrefix + "flow/design-apply-changes":     http.MethodPost,
	apiPrefix + "flow/worknode-extract":         http.MethodPost,
	apiPrefix + "worknode/list":                 http.MethodGet,
	apiPrefix + "worknode/import-draft":         http.MethodPost,
	apiPrefix + "worknode/save-draft":           http.MethodPost,
	apiPrefix + "worknode/discard-draft":        http.MethodPost,
	apiPrefix + "worknode/publish":              http.MethodPost,
	apiPrefix + "worknode/delete":               http.MethodPost,
	apiPrefix + "worknode/move-tag":             http.MethodPost,
	apiPrefix + "worknode/design-apply-changes": http.MethodPost,
}

func (h *Handler) listFlows(w http.ResponseWriter, r *http.Request) {
	values, page, ok := h.listQuery(w, r)
	if !ok {
		return
	}
	if !h.access(w, r, values.String("workspaceId")) {
		return
	}
	if h.services.Flows == nil {
		h.unavailable(w, r)
		return
	}
	definitions, err := h.services.Flows.List(r.Context(), values.String("workspaceId"))
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, pageSlice(definitions, page), len(definitions))
}

func (h *Handler) getFlow(w http.ResponseWriter, r *http.Request) {
	values, ok := h.query(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "name", Required: true}}})
	if !ok || !h.access(w, r, values.String("workspaceId")) {
		return
	}
	if h.services.Flows == nil {
		h.unavailable(w, r)
		return
	}
	definition, err := h.services.Flows.Get(r.Context(), values.String("workspaceId"), values.String("name"))
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.OK(w, r, definition)
}

func (h *Handler) importFlow(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Scope            flowregistry.Scope `json:"scope"`
		WorkspaceID      string             `json:"workspaceId"`
		ExpectedRevision uint64             `json:"expectedRevision"`
		ExpectedName     string             `json:"expectedName"`
		BaseVersion      string             `json:"baseVersion"`
		YAML             string             `json:"yaml"`
	}
	if !h.body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.YAML) == "" {
		h.invalid(w, r)
		return
	}
	if !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Flows == nil {
		h.unavailable(w, r)
		return
	}
	if h.services.Dependencies == nil {
		h.unavailable(w, r)
		return
	}
	artifact, err := workflowartifact.ParseDraftFlow([]byte(request.YAML))
	if err != nil || (strings.TrimSpace(request.ExpectedName) != "" && artifact.Name != strings.TrimSpace(request.ExpectedName)) {
		h.invalid(w, r)
		return
	}
	if err := h.validateFlowAssignments(r.Context(), request.WorkspaceID, artifact.Name, artifact.Spec); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	missing, err := h.services.Dependencies.MissingFlowDependencies(r.Context(), request.WorkspaceID, artifact.Spec)
	if err != nil {
		h.unavailable(w, r)
		return
	}
	definition, err := h.services.Flows.SaveDraft(r.Context(), flowregistry.SaveDraftRequest{Scope: request.Scope, WorkspaceID: request.WorkspaceID, Name: artifact.Name, SaveCurrent: true, ExpectedRevision: request.ExpectedRevision, BaseVersion: strings.TrimSpace(request.BaseVersion), SuggestedVersion: artifact.SuggestedVersion, Spec: artifact.Spec})
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.OK(w, r, draftImportResponse[flowregistry.Definition]{Definition: definition, SuggestedVersion: artifact.SuggestedVersion, MissingDependencies: missing})
}

func (h *Handler) saveFlow(w http.ResponseWriter, r *http.Request) {
	var request flowregistry.SaveDraftRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Flows == nil {
		h.unavailable(w, r)
		return
	}
	if err := h.validateFlowAssignments(r.Context(), request.WorkspaceID, request.Name, request.Spec); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	request.SaveCurrent = true
	definition, err := h.services.Flows.SaveDraft(r.Context(), request)
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.OK(w, r, definition)
}

func (h *Handler) discardFlow(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID      string `json:"workspaceId"`
		Name             string `json:"name"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Flows == nil {
		h.unavailable(w, r)
		return
	}
	if err := h.services.Flows.DiscardDraft(r.Context(), request.WorkspaceID, request.Name, request.ExpectedRevision); err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"discarded": true})
}

func (h *Handler) publishFlow(w http.ResponseWriter, r *http.Request) {
	var request flowregistry.PublishRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Flows == nil {
		h.unavailable(w, r)
		return
	}
	if err := h.validateFlowPublication(r.Context(), request.WorkspaceID, request.Name); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	definition, err := h.services.Flows.Publish(r.Context(), request)
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.OK(w, r, definition)
}

func (h *Handler) getGeneratedFlow(w http.ResponseWriter, r *http.Request) {
	values, ok := h.query(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "taskId", Required: true}, {Name: "revision", Required: true}}})
	if !ok || !h.access(w, r, values.String("workspaceId")) {
		return
	}
	if h.services.Generated == nil {
		h.unavailable(w, r)
		return
	}
	revision, err := uintValue(values.String("revision"))
	if err != nil {
		h.invalid(w, r)
		return
	}
	snapshot, err := h.services.Generated.GetGenerated(r.Context(), values.String("workspaceId"), values.String("taskId"), revision)
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.OK(w, r, snapshot)
}

func (h *Handler) approveGeneratedFlow(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkspaceID    string `json:"workspaceId"`
		TaskID         string `json:"taskId"`
		Revision       uint64 `json:"revision"`
		ExpectedSHA256 string `json:"expectedSha256"`
	}
	if !h.body(w, r, &input) || !h.manage(w, r, input.WorkspaceID) {
		return
	}
	if h.services.Generated == nil {
		h.unavailable(w, r)
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return
	}
	request := planningstore.ApproveRequest{WorkspaceID: input.WorkspaceID, TaskID: input.TaskID, Revision: input.Revision, ExpectedSHA256: input.ExpectedSHA256, ApprovedBy: principal.SubjectID}
	snapshot, err := h.services.Generated.ApproveGenerated(r.Context(), request)
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.OK(w, r, snapshot)
}

func (h *Handler) promoteGeneratedFlow(w http.ResponseWriter, r *http.Request) {
	var request flowdesign.PromoteRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Promotion == nil {
		h.unavailable(w, r)
		return
	}
	if err := h.validatePromotion(r.Context(), request); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	definition, err := h.services.Promotion.PromoteGenerated(r.Context(), request)
	if err != nil {
		h.flowFailure(w, r, err)
		return
	}
	response.Created(w, r, definition)
}

func (h *Handler) applyFlowDesign(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID     string                 `json:"workspaceId"`
		Name            string                 `json:"name"`
		BaseRevision    uint64                 `json:"baseRevision"`
		ConfirmHighRisk bool                   `json:"confirmHighRisk"`
		Operations      []flowdesign.Operation `json:"operations"`
	}
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Design == nil {
		h.unavailable(w, r)
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return
	}
	if err := h.validateFlowOperations(r.Context(), request.WorkspaceID, request.Name, request.Operations); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	result, err := h.services.Design.ApplyChanges(r.Context(), flowdesign.Actor{ID: principal.SubjectID, Kind: flowdesign.ActorHuman}, flowdesign.ApplyChangesRequest{WorkspaceID: request.WorkspaceID, Name: request.Name, BaseRevision: request.BaseRevision, IdempotencyKey: key, ConfirmHighRisk: request.ConfirmHighRisk, Operations: request.Operations})
	if err != nil {
		h.designFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) extractWorkNode(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID  string `json:"workspaceId"`
		FlowName     string `json:"flowName"`
		BaseRevision uint64 `json:"baseRevision"`
		NodeID       string `json:"nodeId"`
		WorkNodeName string `json:"worknodeName"`
	}
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Design == nil {
		h.unavailable(w, r)
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return
	}
	if err := h.validateExtraction(r.Context(), request.WorkspaceID, request.FlowName, request.NodeID); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	result, err := h.services.Design.ExtractWorkNode(r.Context(), flowdesign.Actor{ID: principal.SubjectID, Kind: flowdesign.ActorHuman}, flowdesign.ExtractRequest{WorkspaceID: request.WorkspaceID, FlowName: request.FlowName, BaseRevision: request.BaseRevision, NodeID: request.NodeID, WorkNodeName: request.WorkNodeName, IdempotencyKey: key})
	if err != nil {
		h.designFailure(w, r, err)
		return
	}
	response.Created(w, r, result)
}

func (h *Handler) listStages(w http.ResponseWriter, r *http.Request) {
	values, page, ok := h.listQuery(w, r)
	if !ok || !h.access(w, r, values.String("workspaceId")) {
		return
	}
	if h.services.WorkNodes == nil {
		h.unavailable(w, r)
		return
	}
	definitions, err := h.services.WorkNodes.List(r.Context(), values.String("workspaceId"))
	if err != nil {
		h.stageFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, pageSlice(definitions, page), len(definitions))
}

func (h *Handler) importStage(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Scope            stageregistry.Scope `json:"scope"`
		WorkspaceID      string              `json:"workspaceId"`
		ExpectedRevision uint64              `json:"expectedRevision"`
		YAML             string              `json:"yaml"`
	}
	if !h.body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.YAML) == "" {
		h.invalid(w, r)
		return
	}
	if !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.WorkNodes == nil {
		h.unavailable(w, r)
		return
	}
	if h.services.Dependencies == nil {
		h.unavailable(w, r)
		return
	}
	artifact, err := workflowartifact.ParseDraftWorkNode([]byte(request.YAML))
	if err != nil {
		h.invalid(w, r)
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return
	}
	if err = h.validateStageAssignment(r.Context(), request.WorkspaceID, artifact.Name, artifact.Spec); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	if artifact.Spec.Employee == nil {
		if err = h.services.Dependencies.ValidateWorkNodeModelCompatibility(r.Context(), artifact.Spec); err != nil {
			h.stageFailure(w, r, err)
			return
		}
	}
	definition, err := h.services.WorkNodes.SaveDraft(r.Context(), stageregistry.SaveDraftRequest{Scope: request.Scope, WorkspaceID: request.WorkspaceID, Name: artifact.Name, SaveCurrent: true, ExpectedRevision: request.ExpectedRevision, SuggestedVersion: artifact.SuggestedVersion, Spec: artifact.Spec})
	if err != nil {
		h.stageFailure(w, r, err)
		return
	}
	missing := h.services.Dependencies.MissingWorkNodeDependencies(r.Context(), principal, request.WorkspaceID, artifact.Spec)
	response.OK(w, r, draftImportResponse[stageregistry.Definition]{Definition: definition, SuggestedVersion: artifact.SuggestedVersion, MissingDependencies: missing})
}

func (h *Handler) saveStage(w http.ResponseWriter, r *http.Request) {
	var request stageregistry.SaveDraftRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.WorkNodes == nil {
		h.unavailable(w, r)
		return
	}
	if h.services.Dependencies == nil {
		h.unavailable(w, r)
		return
	}
	if err := h.validateStageAssignment(r.Context(), request.WorkspaceID, request.Name, request.Spec); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	if request.Spec.Employee == nil {
		if err := h.services.Dependencies.ValidateWorkNodeModelCompatibility(r.Context(), request.Spec); err != nil {
			h.stageFailure(w, r, err)
			return
		}
	}
	request.SaveCurrent = true
	definition, err := h.services.WorkNodes.SaveDraft(r.Context(), request)
	if err != nil {
		h.stageFailure(w, r, err)
		return
	}
	response.OK(w, r, definition)
}
func (h *Handler) discardStage(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID      string `json:"workspaceId"`
		Name             string `json:"name"`
		ExpectedRevision uint64 `json:"expectedRevision"`
	}
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.WorkNodes == nil {
		h.unavailable(w, r)
		return
	}
	if err := h.services.WorkNodes.DiscardDraft(r.Context(), request.WorkspaceID, request.Name, request.ExpectedRevision); err != nil {
		h.stageFailure(w, r, err)
		return
	}
	response.OK(w, r, map[string]bool{"discarded": true})
}
func (h *Handler) publishStage(w http.ResponseWriter, r *http.Request) {
	var request stageregistry.PublishRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.WorkNodes == nil {
		h.unavailable(w, r)
		return
	}
	if h.services.Dependencies == nil {
		h.unavailable(w, r)
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return
	}
	if err := h.validateStagePublication(r.Context(), request.WorkspaceID, request.Name); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	missing, err := h.services.Dependencies.MissingPublishedWorkNodeDependencies(r.Context(), principal, request.WorkspaceID, request.Name)
	if err != nil {
		h.stageFailure(w, r, err)
		return
	}
	if len(missing) != 0 {
		response.Failure(w, r, response.Fault{Status: http.StatusConflict, Code: "workflow.worknode.dependency_missing", Info: "The WorkNode has unresolved dependencies.", Data: missingDependenciesData{MissingDependencies: missing}})
		return
	}
	definition, err := h.services.WorkNodes.Publish(r.Context(), request)
	if err != nil {
		h.stageFailure(w, r, err)
		return
	}
	response.OK(w, r, definition)
}
func (h *Handler) deleteStage(w http.ResponseWriter, r *http.Request) {
	var request stageregistry.DeleteRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	h.deleteResource(w, r, h.services.WorkNodes != nil, func(ctx context.Context) error {
		return h.services.WorkNodes.Delete(ctx, request)
	}, h.stageFailure)
}
func (h *Handler) moveWorkNodeTag(w http.ResponseWriter, r *http.Request) {
	var request stageregistry.MoveTagRequest
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.WorkNodes == nil {
		h.unavailable(w, r)
		return
	}
	definition, err := h.services.WorkNodes.MoveTag(r.Context(), request)
	if err != nil {
		h.stageFailure(w, r, err)
		return
	}
	response.OK(w, r, definition)
}

func (h *Handler) applyWorkNodeDesign(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID     string                         `json:"workspaceId"`
		Name            string                         `json:"name"`
		BaseRevision    uint64                         `json:"baseRevision"`
		ConfirmHighRisk bool                           `json:"confirmHighRisk"`
		Operations      []flowdesign.WorkNodeOperation `json:"operations"`
	}
	if !h.body(w, r, &request) || !h.manage(w, r, request.WorkspaceID) {
		return
	}
	if h.services.Design == nil {
		h.unavailable(w, r)
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return
	}
	if err := h.validateWorkNodeOperations(r.Context(), request.WorkspaceID, request.Name, request.Operations); err != nil {
		h.assignmentFailure(w, r, err)
		return
	}
	result, err := h.services.Design.ApplyWorkNodeChanges(r.Context(), flowdesign.Actor{ID: principal.SubjectID, Kind: flowdesign.ActorHuman}, flowdesign.ApplyWorkNodeChangesRequest{WorkspaceID: request.WorkspaceID, Name: request.Name, BaseRevision: request.BaseRevision, IdempotencyKey: key, ConfirmHighRisk: request.ConfirmHighRisk, Operations: request.Operations})
	if err != nil {
		h.workNodeDesignFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) listQuery(w http.ResponseWriter, r *http.Request) (decode.Values, decode.Page, bool) {
	values, ok := h.query(w, r, decode.Spec{Fields: []decode.Field{{Name: "workspaceId", Required: true}, {Name: "page"}, {Name: "size"}}})
	if !ok {
		return decode.Values{}, decode.Page{}, false
	}
	page, err := values.Pagination()
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, decode.Page{}, false
	}
	return values, page, true
}
func (h *Handler) query(w http.ResponseWriter, r *http.Request, spec decode.Spec) (decode.Values, bool) {
	values, err := decode.Query(r, spec)
	if err != nil {
		h.invalid(w, r)
		return decode.Values{}, false
	}
	return values, true
}
func (h *Handler) body(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		h.invalid(w, r)
		return false
	}
	return true
}
func (h *Handler) access(w http.ResponseWriter, r *http.Request, workspaceID string) bool {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return false
	}
	if workspaceID == "" || (!principal.IsPlatformAdmin() && !principal.CanAccessWorkspace(workspaceID)) {
		h.authFailure(w, r, authz.ErrForbidden)
		return false
	}
	return true
}
func (h *Handler) manage(w http.ResponseWriter, r *http.Request, workspaceID string) bool {
	principal, err := authz.Principal(r.Context())
	if err != nil {
		h.authFailure(w, r, err)
		return false
	}
	if !principal.CanWriteWorkspace(workspaceID) {
		h.authFailure(w, r, authz.ErrForbidden)
		return false
	}
	return true
}
func (h *Handler) invalid(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "The request is invalid."})
}
func (h *Handler) unavailable(w http.ResponseWriter, r *http.Request) {
	response.Failure(w, r, response.Fault{Status: http.StatusServiceUnavailable, Code: "workflow.unavailable", Info: "Workflow service is unavailable."})
}
func (h *Handler) authFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		response.Failure(w, r, response.Fault{Status: http.StatusUnauthorized, Code: "auth.unauthenticated", Info: "Authentication is required."})
		return
	}
	response.Failure(w, r, response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "You are not allowed to access this Workspace."})
}
var (
	flowErrorRules = []response.ErrorRule{
		response.Rule(flowregistry.ErrForbidden, http.StatusForbidden, "auth.forbidden", "You are not allowed to access this Workspace."),
		{Targets: []error{flowregistry.ErrNotFound, planningstore.ErrNotFound}, Fault: response.Fault{Status: http.StatusNotFound, Code: "workflow.flow.not_found", Info: "The Flow was not found."}},
		response.Rule(flowregistry.ErrAmbiguous, http.StatusConflict, "workflow.flow.ambiguous", "Multiple public Flows have this name; select a source Workspace."),
		{Targets: []error{flowregistry.ErrRevisionConflict, planningstore.ErrRevisionConflict}, Fault: response.Fault{Status: http.StatusConflict, Code: "workflow.flow.revision_conflict", Info: "The Flow has changed since it was loaded."}},
		response.Rule(flowregistry.ErrVersionExists, http.StatusConflict, "workflow.flow.version_exists", "That Flow version already exists."),
		response.Rule(planningstore.ErrApprovalRequired, http.StatusConflict, "workflow.flow.approval_required", "Generated Flow approval is required."),
		{Targets: []error{flowregistry.ErrInvalid, planningstore.ErrInvalid}, Fault: response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "The request is invalid."}},
	}
	stageErrorRules = []response.ErrorRule{
		response.Rule(stageregistry.ErrForbidden, http.StatusForbidden, "auth.forbidden", "You are not allowed to access this Workspace."),
		response.Rule(stageregistry.ErrNotFound, http.StatusNotFound, "workflow.worknode.not_found", "The WorkNode was not found."),
		response.Rule(stageregistry.ErrAmbiguous, http.StatusConflict, "workflow.worknode.ambiguous", "Multiple public WorkNodes have this name; select a source Workspace."),
		response.Rule(stageregistry.ErrRevisionConflict, http.StatusConflict, "workflow.worknode.revision_conflict", "The WorkNode has changed since it was loaded."),
		response.Rule(stageregistry.ErrVersionExists, http.StatusConflict, "workflow.worknode.version_exists", "That WorkNode version already exists."),
		response.Rule(stageregistry.ErrInvalid, http.StatusBadRequest, "request.invalid", "The request is invalid."),
	}
	designErrorRules = []response.ErrorRule{
		{Targets: []error{flowregistry.ErrForbidden, stageregistry.ErrForbidden}, Fault: response.Fault{Status: http.StatusForbidden, Code: "auth.forbidden", Info: "You are not allowed to access this Workspace."}},
		response.Rule(flowdesign.ErrNotFound, http.StatusNotFound, "workflow.design.not_found", "The design target was not found."),
		response.Rule(flowdesign.ErrRevisionConflict, http.StatusConflict, "workflow.flow.revision_conflict", "The Flow has changed since it was loaded."),
		response.Rule(flowdesign.ErrIdempotencyConflict, http.StatusConflict, "workflow.design.idempotency_conflict", "The idempotency key was already used for a different change."),
		response.Rule(flowdesign.ErrTargetExists, http.StatusConflict, "workflow.worknode.already_exists", "The WorkNode already exists."),
		response.Rule(flowdesign.ErrApprovalRequired, http.StatusConflict, "workflow.design.approval_required", "High-risk design changes require confirmation."),
		response.Rule(flowdesign.ErrInvalid, http.StatusBadRequest, "request.invalid", "The request is invalid."),
	}
)

func (h *Handler) flowFailure(w http.ResponseWriter, r *http.Request, err error) {
	response.WriteMappedError(w, r, err, response.Fault{Status: http.StatusInternalServerError, Code: "workflow.flow.operation_failed", Info: "The Flow operation failed."}, flowErrorRules...)
}
func (h *Handler) stageFailure(w http.ResponseWriter, r *http.Request, err error) {
	response.WriteMappedError(w, r, err, response.Fault{Status: http.StatusInternalServerError, Code: "workflow.worknode.operation_failed", Info: "The WorkNode operation failed."}, stageErrorRules...)
}
func (h *Handler) designFailure(w http.ResponseWriter, r *http.Request, err error) {
	response.WriteMappedError(w, r, err, response.Fault{Status: http.StatusInternalServerError, Code: "workflow.design.operation_failed", Info: "The design operation failed."}, designErrorRules...)
}

func (h *Handler) workNodeDesignFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, flowdesign.ErrRevisionConflict) {
		response.Failure(w, r, response.Fault{Status: 409, Code: "workflow.worknode.revision_conflict", Info: "The WorkNode has changed since it was loaded."})
		return
	}
	h.designFailure(w, r, err)
}

func idempotencyKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		response.Failure(w, r, response.Fault{Status: http.StatusBadRequest, Code: "request.invalid", Info: "Idempotency-Key is required."})
		return "", false
	}
	return key, true
}
func uintValue(value string) (uint64, error) {
	parsed, err := strconv.ParseUint(value, 10, 64)
	if err != nil {
		return 0, err
	}
	return parsed, nil
}
func pageSlice[T any](values []T, page decode.Page) []T {
	start := (page.Page - 1) * page.Size
	if start >= len(values) {
		return []T{}
	}
	end := start + page.Size
	if end > len(values) {
		end = len(values)
	}
	return values[start:end]
}
