package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

type workspaceObservabilityService interface {
	QueryObservabilityRuns(context.Context, observabilityrun.Query) (observabilityrun.Page, error)
	QueryObservabilitySessions(context.Context, observabilityrun.Query) (observabilityrun.SessionPage, error)
	WorkspaceObservability(context.Context, observabilityrun.Query, *time.Location, time.Duration) (observabilityrun.WorkspaceReport, error)
	ObservabilityStatus(context.Context) map[string]any
}

type observabilityTaskRequest struct {
	WorkspaceID string `json:"workspaceId"`
	TaskID      string `json:"taskId"`
	Reveal      bool   `json:"reveal,omitempty"`
	WorkNodeID  string `json:"workNodeId,omitempty"`
	Attempt     int    `json:"attempt,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Offset      int    `json:"offset,omitempty"`
}

func (h *Handler) taskOverview(w http.ResponseWriter, r *http.Request) {
	h.readTaskObservability(w, r, "overview")
}

func (h *Handler) taskTrace(w http.ResponseWriter, r *http.Request) {
	h.readTaskObservability(w, r, "trace")
}

func (h *Handler) taskMetrics(w http.ResponseWriter, r *http.Request) {
	h.readTaskObservability(w, r, "metrics")
}

func (h *Handler) readTaskObservability(w http.ResponseWriter, r *http.Request, projection string) {
	var request observabilityTaskRequest
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Tasks.ObservabilityRuns != nil {
		run, runErr := h.services.Tasks.ObservabilityRuns.ResolveObservabilityRunByTask(r.Context(), request.WorkspaceID, request.TaskID)
		if runErr != nil {
			observabilityFailure(w, r, runErr, "observability.run_resolve_failed", "The observability Run could not be resolved.")
			return
		}
		if run.WorkloadKind == "development_machine" && run.OwnerUserID != principal.SubjectID {
			fail(w, r, http.StatusNotFound, "observability.run_not_found", "The observability Run was not found.")
			return
		}
	}
	if h.services.Tasks.Observability == nil {
		unavailable(w, r, "observability.unavailable", "Task observability is unavailable.")
		return
	}
	report, err := h.services.Tasks.Observability.Observability(r.Context(), request.WorkspaceID, request.TaskID)
	if err != nil {
		observabilityFailure(w, r, err, "observability.read_failed", "Task observability could not be read.")
		return
	}
	switch projection {
	case "overview":
		response.OK(w, r, report.Overview)
	case "trace":
		response.OK(w, r, report.Trace)
	case "metrics":
		response.OK(w, r, report.Metrics)
	}
}

func (h *Handler) taskContext(w http.ResponseWriter, r *http.Request) {
	var request observabilityTaskRequest
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	if request.Attempt < 0 {
		invalid(w, r)
		return
	}
	if h.services.Tasks.ObservabilityRuns != nil {
		run, runErr := h.services.Tasks.ObservabilityRuns.ResolveObservabilityRunByTask(r.Context(), request.WorkspaceID, request.TaskID)
		if runErr != nil {
			observabilityFailure(w, r, runErr, "observability.run_resolve_failed", "The observability Run could not be resolved.")
			return
		}
		if run.WorkloadKind == "development_machine" && run.OwnerUserID != principal.SubjectID {
			fail(w, r, http.StatusNotFound, "observability.run_not_found", "The observability Run was not found.")
			return
		}
	}
	if h.services.Tasks.Observability == nil {
		unavailable(w, r, "observability.unavailable", "Task observability is unavailable.")
		return
	}
	report, err := h.services.Tasks.Observability.Observability(r.Context(), request.WorkspaceID, request.TaskID)
	if err != nil {
		observabilityFailure(w, r, err, "observability.read_failed", "Task observability could not be read.")
		return
	}
	contextReport := observability.BuildContextReport(report, strings.TrimSpace(request.WorkNodeID), request.Attempt)
	total := contextReport.Total
	limit := request.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	offset := request.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	page := contextReport.Requests[offset:end]
	requestIDs := make(map[string]bool, len(page))
	for _, item := range page {
		requestIDs[item.RequestID] = true
	}
	contextReport.Requests = page
	contextReport.Items = filterContextItems(contextReport.Items, requestIDs)
	contextReport.Events = filterContextEvents(contextReport.Events, requestIDs)
	contextReport.Total = total
	contextReport.Offset = offset
	contextReport.Limit = limit
	response.OK(w, r, contextReport)
}

func filterContextItems(items []observability.ContextItem, requestIDs map[string]bool) []observability.ContextItem {
	filtered := make([]observability.ContextItem, 0, len(items))
	for _, item := range items {
		if requestIDs[item.RequestID] {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func filterContextEvents(events []observability.ContextEvent, requestIDs map[string]bool) []observability.ContextEvent {
	filtered := make([]observability.ContextEvent, 0, len(events))
	for _, event := range events {
		if event.RequestID == "" || requestIDs[event.RequestID] {
			filtered = append(filtered, event)
		}
	}
	return filtered
}

func (h *Handler) taskContent(w http.ResponseWriter, r *http.Request) {
	var request observabilityTaskRequest
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	if !request.Reveal {
		fail(w, r, http.StatusBadRequest, "observability.reveal_required", "Prompt and response content reveal must be explicit.")
		return
	}
	if h.services.Tasks.ObservabilityRuns != nil {
		run, runErr := h.services.Tasks.ObservabilityRuns.ResolveObservabilityRunByTask(r.Context(), request.WorkspaceID, request.TaskID)
		if runErr != nil {
			observabilityFailure(w, r, runErr, "observability.run_resolve_failed", "The observability Run could not be resolved.")
			return
		}
		if run.WorkloadKind == "development_machine" && run.OwnerUserID != principal.SubjectID {
			fail(w, r, http.StatusNotFound, "observability.run_not_found", "The observability Run was not found.")
			return
		}
	}
	if !principalIsWorkspaceAdmin(principal, request.WorkspaceID) && !h.isObservabilityOwner(r, principal.SubjectID, request.WorkspaceID, request.TaskID) {
		fail(w, r, http.StatusForbidden, "observability.content_forbidden", "Prompt and response content is restricted to the Run owner and Workspace administrators.")
		return
	}
	if !h.auditContentAccess(w, r, request.WorkspaceID, request.TaskID, principal.SubjectID) {
		return
	}
	if h.services.ObservabilityContent == nil {
		unavailable(w, r, "observability.content_unavailable", "Prompt and response content is unavailable.")
		return
	}
	value, err := h.services.ObservabilityContent.ObservabilityContent(r.Context(), request.WorkspaceID, request.TaskID)
	if err != nil {
		observabilityFailure(w, r, err, "observability.content_read_failed", "Prompt and response content could not be read.")
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) isObservabilityOwner(r *http.Request, userID, workspaceID, taskID string) bool {
	if h.services.Tasks.ObservabilityRuns != nil {
		if run, err := h.services.Tasks.ObservabilityRuns.ResolveObservabilityRunByTask(r.Context(), workspaceID, taskID); err == nil && run.OwnerUserID != "" {
			return run.OwnerUserID == userID
		}
	}
	if h.services.Tasks.Tasks != nil {
		if snapshot, err := h.services.Tasks.Tasks.Snapshot(r.Context(), workspaceID, taskID); err == nil {
			return snapshot.CreatedByUserID != "" && snapshot.CreatedByUserID == userID
		}
	}
	return false
}

func principalIsWorkspaceAdmin(principal iam.Principal, workspaceID string) bool {
	if principal.HasRole(iam.RoleSystemAdmin) {
		return true
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == iam.WorkspaceAdmin {
			return true
		}
	}
	return false
}

func (h *Handler) listObservabilityRuns(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, observabilityFilterFields...)
	if !ok {
		return
	}
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	if h.services.Tasks.ObservabilityRuns == nil {
		unavailable(w, r, "observability.run_index_unavailable", "The observability Run index is unavailable.")
		return
	}
	if service, supported := h.services.Tasks.ObservabilityRuns.(workspaceObservabilityService); supported {
		filter, _, _, filterErr := observabilityFilter(values, principal.SubjectID, false)
		if filterErr != nil {
			invalid(w, r)
			return
		}
		filter.Offset, filter.Limit = (page.Page-1)*page.Size, page.Size
		result, queryErr := service.QueryObservabilityRuns(r.Context(), filter)
		if queryErr != nil {
			observabilityFailure(w, r, queryErr, "observability.run_list_failed", "Observability Runs could not be listed.")
			return
		}
		response.List(w, r, http.StatusOK, result.Items, result.Total)
		return
	}
	items, err := h.services.Tasks.ObservabilityRuns.ListObservabilityRuns(r.Context(), values.String("workspaceId"))
	if err != nil {
		observabilityFailure(w, r, err, "observability.run_list_failed", "Observability Runs could not be listed.")
		return
	}
	visible := items[:0]
	for _, item := range items {
		if item.WorkloadKind != "development_machine" || item.OwnerUserID == principal.SubjectID {
			visible = append(visible, item)
		}
	}
	response.List(w, r, http.StatusOK, paginate(visible, page), len(visible))
}

func (h *Handler) resolveObservabilityRun(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	if h.services.Tasks.ObservabilityRuns == nil {
		unavailable(w, r, "observability.run_index_unavailable", "The observability Run index is unavailable.")
		return
	}
	value, err := h.services.Tasks.ObservabilityRuns.ResolveObservabilityRunByTask(r.Context(), values.String("workspaceId"), values.String("taskId"))
	if err != nil {
		observabilityFailure(w, r, err, "observability.run_resolve_failed", "The observability Run could not be resolved.")
		return
	}
	if value.WorkloadKind == "development_machine" && value.OwnerUserID != principal.SubjectID {
		fail(w, r, http.StatusNotFound, "observability.run_not_found", "The observability Run was not found.")
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) getObservabilityRun(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "runId", Required: true})
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	if h.services.Tasks.ObservabilityRuns == nil {
		unavailable(w, r, "observability.run_index_unavailable", "The observability Run index is unavailable.")
		return
	}
	value, err := h.services.Tasks.ObservabilityRuns.GetObservabilityRun(r.Context(), values.String("workspaceId"), values.String("runId"))
	if err != nil {
		observabilityFailure(w, r, err, "observability.run_read_failed", "The observability Run could not be read.")
		return
	}
	if value.Run.WorkloadKind == "development_machine" && value.Run.OwnerUserID != principal.SubjectID {
		fail(w, r, http.StatusNotFound, "observability.run_not_found", "The observability Run was not found.")
		return
	}
	response.OK(w, r, value)
}

var observabilityFilterFields = []decode.Field{
	{Name: "workspaceId", Required: true}, {Name: "from"}, {Name: "to"}, {Name: "timezone"}, {Name: "bucket"},
	{Name: "search"}, {Name: "traceId"}, {Name: "scope"}, {Name: "workloadId"}, {Name: "projectId"}, {Name: "modelId"}, {Name: "status"}, {Name: "page"}, {Name: "size"},
}

func (h *Handler) workspaceOverview(w http.ResponseWriter, r *http.Request) {
	h.workspaceProjection(w, r, "overview")
}
func (h *Handler) workspaceHeatmap(w http.ResponseWriter, r *http.Request) {
	h.workspaceProjection(w, r, "heatmap")
}
func (h *Handler) workspaceModelCost(w http.ResponseWriter, r *http.Request) {
	h.workspaceProjection(w, r, "model-cost")
}

func (h *Handler) workspaceProjection(w http.ResponseWriter, r *http.Request, projection string) {
	values, ok := query(w, r, observabilityFilterFields...)
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	service, ok := h.services.Tasks.ObservabilityRuns.(workspaceObservabilityService)
	if !ok {
		unavailable(w, r, "observability.workspace_unavailable", "Workspace observability is unavailable.")
		return
	}
	filter, location, bucket, err := observabilityFilter(values, principal.SubjectID, false)
	if err != nil {
		invalid(w, r)
		return
	}
	report, err := service.WorkspaceObservability(r.Context(), filter, location, bucket)
	if err != nil {
		observabilityFailure(w, r, err, "observability.workspace_read_failed", "Workspace observability could not be read.")
		return
	}
	switch projection {
	case "heatmap":
		response.OK(w, r, workspaceHeatmapReport{From: report.From, To: report.To, Timezone: report.Timezone, Bucket: report.Bucket, Buckets: report.Buckets, Summary: report.Summary, IndexEvidence: report.IndexEvidence, DetailEvidence: report.DetailEvidence})
	case "model-cost":
		response.OK(w, r, workspaceModelCostReport{From: report.From, To: report.To, Models: report.Models, Summary: report.Summary, IndexEvidence: report.IndexEvidence, DetailEvidence: report.DetailEvidence})
	default:
		response.OK(w, r, report)
	}
}

type observabilitySessionItem struct {
	SessionID    string                      `json:"sessionId"`
	Conversation workspaceagent.Conversation `json:"conversation"`
	RunCount     int                         `json:"runCount"`
	Summary      observabilityrun.Summary    `json:"summary"`
	LatestRun    *observabilityrun.Run       `json:"latestRun,omitempty"`
}
type observabilitySessionDetail struct {
	SessionID    string                            `json:"sessionId"`
	Conversation workspaceagent.ConversationDetail `json:"conversation"`
	Runs         []observabilityrun.Run            `json:"runs"`
	RunTotal     int                               `json:"runTotal"`
	Summary      observabilityrun.Summary          `json:"summary"`
}

func (h *Handler) listObservabilitySessions(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, observabilityFilterFields...)
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	service, ok := h.services.Tasks.ObservabilityRuns.(workspaceObservabilityService)
	if !ok || h.services.Chat == nil {
		unavailable(w, r, "observability.sessions_unavailable", "Agent Sessions observability is unavailable.")
		return
	}
	filter, _, _, err := observabilityFilter(values, principal.SubjectID, true)
	if err != nil {
		invalid(w, r)
		return
	}
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	filter.Offset, filter.Limit = (page.Page-1)*page.Size, page.Size
	sessions, err := service.QueryObservabilitySessions(r.Context(), filter)
	if err != nil {
		observabilityFailure(w, r, err, "observability.session_list_failed", "Agent Sessions could not be listed.")
		return
	}
	items := make([]observabilitySessionItem, 0, len(sessions.Items))
	for _, session := range sessions.Items {
		detail, readErr := h.services.Chat.GetConversation(r.Context(), principal, filter.WorkspaceID, session.SessionID)
		if readErr != nil || detail.Conversation.Type != workspaceagent.ConversationTypeAgentSession {
			continue
		}
		copied := session.LatestRun
		items = append(items, observabilitySessionItem{SessionID: session.SessionID, Conversation: detail.Conversation, RunCount: session.RunCount, Summary: session.Summary, LatestRun: &copied})
	}
	response.List(w, r, http.StatusOK, items, sessions.Total)
}

func (h *Handler) getObservabilitySession(w http.ResponseWriter, r *http.Request) {
	fields := append(append([]decode.Field{}, observabilityFilterFields...), decode.Field{Name: "sessionId", Required: true})
	values, ok := query(w, r, fields...)
	if !ok {
		return
	}
	principal, ok := workspace(w, r, values.String("workspaceId"))
	if !ok {
		return
	}
	if h.services.Chat == nil {
		unavailable(w, r, "observability.sessions_unavailable", "Agent Sessions observability is unavailable.")
		return
	}
	conversation, err := h.services.Chat.GetConversation(r.Context(), principal, values.String("workspaceId"), values.String("sessionId"))
	if err != nil || conversation.Conversation.Type != workspaceagent.ConversationTypeAgentSession {
		fail(w, r, http.StatusNotFound, "observability.session_not_found", "The Agent Session was not found.")
		return
	}
	service, ok := h.services.Tasks.ObservabilityRuns.(workspaceObservabilityService)
	if !ok {
		unavailable(w, r, "observability.sessions_unavailable", "Agent Sessions observability is unavailable.")
		return
	}
	filter, _, _, err := observabilityFilter(values, principal.SubjectID, true)
	if err != nil {
		invalid(w, r)
		return
	}
	filter.WorkloadID = conversation.Conversation.ID
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	filter.Offset, filter.Limit = (page.Page-1)*page.Size, page.Size
	runs, err := service.QueryObservabilityRuns(r.Context(), filter)
	if err != nil {
		observabilityFailure(w, r, err, "observability.session_read_failed", "The Agent Session could not be read.")
		return
	}
	aggregateFilter := filter
	aggregateFilter.Offset, aggregateFilter.Limit = 0, 0
	report, err := service.WorkspaceObservability(r.Context(), aggregateFilter, time.UTC, 24*time.Hour)
	if err != nil {
		observabilityFailure(w, r, err, "observability.session_read_failed", "The Agent Session could not be read.")
		return
	}
	response.OK(w, r, observabilitySessionDetail{SessionID: conversation.Conversation.ID, Conversation: conversation, Runs: runs.Items, RunTotal: runs.Total, Summary: report.Summary})
}

func (h *Handler) observabilityStatus(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true})
	if !ok {
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	service, ok := h.services.Tasks.ObservabilityRuns.(workspaceObservabilityService)
	if !ok {
		unavailable(w, r, "observability.status_unavailable", "Observability status is unavailable.")
		return
	}
	response.OK(w, r, service.ObservabilityStatus(r.Context()))
}

func observabilityFilter(values decode.Values, owner string, sessions bool) (observabilityrun.Query, *time.Location, time.Duration, error) {
	now, from, to := time.Now().UTC(), time.Time{}, time.Time{}
	from, to = now.Add(-7*24*time.Hour), now
	var err error
	if value := strings.TrimSpace(values.String("from")); value != "" {
		from, err = time.Parse(time.RFC3339, value)
		if err != nil {
			return observabilityrun.Query{}, nil, 0, err
		}
	}
	if value := strings.TrimSpace(values.String("to")); value != "" {
		to, err = time.Parse(time.RFC3339, value)
		if err != nil {
			return observabilityrun.Query{}, nil, 0, err
		}
	}
	zone := strings.TrimSpace(values.String("timezone"))
	if zone == "" {
		zone = "UTC"
	}
	location, err := time.LoadLocation(zone)
	if err != nil {
		return observabilityrun.Query{}, nil, 0, err
	}
	bucket := 24 * time.Hour
	if values.String("bucket") == "hour" {
		bucket = time.Hour
	} else if value := values.String("bucket"); value != "" && value != "day" {
		return observabilityrun.Query{}, nil, 0, errors.New("invalid bucket")
	}
	workload := strings.TrimSpace(values.String("scope"))
	excludePersonal := workload == "team"
	if workload == "all" || excludePersonal {
		workload = ""
	}
	switch workload {
	case "", observabilityrun.WorkloadKindWorkflow, observabilityrun.WorkloadKindDevelopmentMachine, observabilityrun.WorkloadKindServerlessAgentBot, observabilityrun.WorkloadKindManagedAgent:
	default:
		return observabilityrun.Query{}, nil, 0, errors.New("invalid scope")
	}
	filter := observabilityrun.Query{ExcludePersonal: excludePersonal, ProjectID: strings.TrimSpace(values.String("projectId")), Search: strings.TrimSpace(values.String("search")), TraceID: strings.TrimSpace(values.String("traceId")), WorkspaceID: values.String("workspaceId"), OwnerUserID: owner, WorkloadKind: workload, WorkloadID: strings.TrimSpace(values.String("workloadId")), ModelID: values.String("modelId"), Status: values.String("status"), From: from.UTC(), To: to.UTC()}
	if sessions {
		// Agent Session grouping is per person, so the workload axis is dropped here.
		filter.WorkloadKind = ""
		filter.ExcludePersonal = false
		filter.SessionOnly = true
	}
	return filter, location, bucket, observabilityrun.ValidateQuery(filter)
}

func (h *Handler) purgeObservabilityRun(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID string `json:"workspaceId"`
		RunID       string `json:"runId"`
	}
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.RunID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspaceAdmin(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Tasks.ObservabilityRuns == nil {
		unavailable(w, r, "observability.purge_unavailable", "Observability purge is unavailable.")
		return
	}
	value, readErr := h.services.Tasks.ObservabilityRuns.GetObservabilityRun(r.Context(), request.WorkspaceID, request.RunID)
	if readErr != nil {
		observabilityFailure(w, r, readErr, "observability.run_read_failed", "The observability Run could not be read.")
		return
	}
	if value.Run.WorkloadKind == "development_machine" && value.Run.OwnerUserID != principal.SubjectID {
		fail(w, r, http.StatusNotFound, "observability.run_not_found", "The observability Run was not found.")
		return
	}
	if err := h.services.Tasks.ObservabilityRuns.PurgeObservabilityRun(r.Context(), request.WorkspaceID, request.RunID, principal.SubjectID); err != nil {
		observabilityFailure(w, r, err, "observability.run_purge_failed", "The observability Run could not be purged.")
		return
	}
	response.OK(w, r, map[string]bool{"purged": true})
}

func observabilityFailure(w http.ResponseWriter, r *http.Request, err error, code, info string) {
	if errors.Is(err, taskcontract.ErrTaskNotFound) || errors.Is(err, observabilityrun.ErrRunNotFound) {
		fail(w, r, http.StatusNotFound, "observability.run_not_found", "The Task or observability Run was not found.")
		return
	}
	fail(w, r, http.StatusInternalServerError, code, info)
}
