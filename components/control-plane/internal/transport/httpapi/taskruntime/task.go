package taskruntime

import (
	"context"
	"errors"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"net/http"
	"strconv"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/skybotpersonal"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	projectknowledge "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/project"
	environmentconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/profile"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/google/uuid"
)

type taskRef struct {
	WorkspaceID string `json:"workspaceId"`
	TaskID      string `json:"taskId"`
}

func (h *Handler) listTasks(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true},
		decode.Field{Name: "page"}, decode.Field{Name: "size"},
		decode.Field{Name: "query"}, decode.Field{Name: "status"},
	)
	if !ok {
		return
	}
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	if h.services.Tasks.Tasks == nil {
		unavailable(w, r, "task.unavailable", "Task service is unavailable.")
		return
	}
	listQuery := taskcontract.ListQuery{WorkspaceID: values.String("workspaceId"), Query: values.String("query"), Status: taskcontract.TaskStatus(values.String("status")), Page: page.Page, Size: page.Size}
	if !listQuery.Valid() {
		invalid(w, r)
		return
	}
	result, err := h.services.Tasks.Tasks.List(r.Context(), listQuery)
	if err != nil {
		taskReadFailure(w, r, err, "task.list_failed", "The Task list could not be read.")
		return
	}
	response.List(w, r, http.StatusOK, result.Tasks, result.Total)
}

func (h *Handler) getTaskSnapshot(w http.ResponseWriter, r *http.Request) {
	values, ok := h.taskQuery(w, r)
	if !ok || !h.requireTasks(w, r) {
		return
	}
	snapshot, err := h.services.Tasks.Tasks.Snapshot(r.Context(), values.String("workspaceId"), values.String("taskId"))
	if err != nil {
		taskReadFailure(w, r, err, "task.read_failed", "The Task snapshot could not be read.")
		return
	}
	response.OK(w, r, snapshot)
}

func (h *Handler) getTaskRuntime(w http.ResponseWriter, r *http.Request) {
	values, ok := h.taskQuery(w, r)
	if !ok {
		return
	}
	if h.services.Tasks.Runtime == nil {
		unavailable(w, r, "task_runtime.unavailable", "Task runtime is unavailable.")
		return
	}
	value, err := h.services.Tasks.Runtime.RuntimeSnapshot(r.Context(), values.String("workspaceId"), values.String("taskId"))
	if err != nil {
		taskReadFailure(w, r, err, "task_runtime.read_failed", "The Task runtime could not be read.")
		return
	}
	response.OK(w, r, value)
}

type createTaskRequest struct {
	ModelSource           string                            `json:"modelSource,omitempty"`
	RuntimeID             string                            `json:"runtimeId,omitempty"`
	RequirementText       string                            `json:"requirementText,omitempty"`
	ExecutionTarget       taskcontract.ExecutionTarget      `json:"executionTarget,omitzero"`
	WorkspaceID           string                            `json:"workspaceId"`
	ProjectID             string                            `json:"projectId,omitempty"`
	Title                 string                            `json:"title"`
	FlowID                string                            `json:"flowId"`
	FlowVersion           string                            `json:"flowVersion"`
	GitConnectorID        string                            `json:"gitConnectorId,omitempty"`
	Repository            string                            `json:"repository"`
	BaseBranch            string                            `json:"baseBranch"`
	FlowInputs            map[string]string                 `json:"flowInputs,omitempty"`
	ModelRef              taskcontract.ModelRef             `json:"modelRef"`
	Documents             []taskcontract.TaskDocument       `json:"documents"`
	WorkItems             []taskcontract.WorkItem           `json:"workItems"`
	KnowledgeBaseIDs      []string                          `json:"knowledgeBaseIds,omitempty"`
	RuntimeClass          string                            `json:"runtimeClass,omitempty"`
	RuntimeSize           string                            `json:"runtimeSize,omitempty"`
	WorkloadID            string                            `json:"workloadId,omitempty"`
	LarkConnectionID      string                            `json:"larkConnectionId,omitempty"`
	ConnectorSelections   []taskcontract.ConnectorSelection `json:"connectorSelections,omitempty"`
	ArtifactConfiguration *artifactruntime.Selection        `json:"artifactConfiguration,omitempty"`
}

// Empty selections mean no assets; environment access is checked by ResolveRuntime.
func normalizeTaskArtifactConfiguration(selection *artifactruntime.Selection) *artifactruntime.Selection {
	if selection == nil || len(selection.Artifacts) == 0 {
		return nil
	}
	normalized := artifactruntime.CloneSelection(selection)
	normalized.EnvironmentID = strings.TrimSpace(normalized.EnvironmentID)
	if normalized.EnvironmentID == "" {
		normalized.EnvironmentID = artifactruntime.DefaultEnvironmentID
	}
	return normalized
}

func (h *Handler) createTask(w http.ResponseWriter, r *http.Request) {
	var request createTaskRequest
	if !body(w, r, &request) {
		return
	}
	if request.ModelSource == "subscription" {
		if !h.personalTaskBrowser(w, r) {
			return
		}
	}
	request.ArtifactConfiguration = normalizeTaskArtifactConfiguration(request.ArtifactConfiguration)
	if strings.TrimSpace(request.WorkspaceID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	if request.ExecutionTarget.IsLocal() {
		fail(w, r, http.StatusGone, "native_machine_disabled", "Local machine execution is disabled. Use a cloud Sandbox.")
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok || h.services.Tasks.Tasks == nil {
		if ok {
			unavailable(w, r, "task.unavailable", "Task service is unavailable.")
		}
		return
	}
	domainRequest := taskcontract.CreateRequest{
		ModelSource: request.ModelSource, RuntimeID: request.RuntimeID, RequirementText: request.RequirementText,
		IdempotencyKey: key, WorkspaceID: request.WorkspaceID, ProjectID: request.ProjectID,
		ExecutionTarget: request.ExecutionTarget,
		Title:           request.Title, FlowID: request.FlowID, FlowVersion: request.FlowVersion,
		GitConnectorID: request.GitConnectorID, Repository: request.Repository, BaseBranch: request.BaseBranch,
		FlowInputs: request.FlowInputs, ModelRef: request.ModelRef, Documents: request.Documents,
		WorkItems: request.WorkItems, KnowledgeBaseIDs: request.KnowledgeBaseIDs,
		CreatedByUserID: principal.SubjectID, RuntimeClass: request.RuntimeClass,
		RuntimeSize: request.RuntimeSize, WorkloadID: request.WorkloadID,
		LarkConnectionID:      request.LarkConnectionID,
		ConnectorSelections:   request.ConnectorSelections,
		ArtifactConfiguration: request.ArtifactConfiguration,
	}
	taskID, err := h.submitTask(r, principal, domainRequest)
	if err != nil {
		taskCreateFailure(w, r, err)
		return
	}
	response.Accepted(w, r, map[string]string{"taskId": taskID})
}

func (h *Handler) rebuildTask(w http.ResponseWriter, r *http.Request) {
	var request taskRef
	if !body(w, r, &request) {
		return
	}
	if !validTaskRef(request) {
		invalid(w, r)
		return
	}
	if !h.requireTasks(w, r) {
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	taskID, err := h.services.Tasks.Tasks.Rebuild(r.Context(), request.WorkspaceID, request.TaskID, principal.SubjectID)
	if err != nil {
		taskCreateFailure(w, r, err)
		return
	}
	response.Accepted(w, r, map[string]string{"taskId": taskID})
}

func (h *Handler) retryTaskCreation(w http.ResponseWriter, r *http.Request) {
	var request taskRef
	if !body(w, r, &request) {
		return
	}
	if !validTaskRef(request) {
		invalid(w, r)
		return
	}
	if !h.requireTasks(w, r) {
		return
	}
	if _, ok := workspace(w, r, request.WorkspaceID); !ok {
		return
	}
	err := h.services.Tasks.Tasks.RetryCreation(r.Context(), request.WorkspaceID, request.TaskID)
	switch {
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	case errors.Is(err, taskcontract.ErrTaskCreationNotRetryable):
		fail(w, r, http.StatusConflict, "task.creation_not_retryable", "Task creation is not retryable.")
	case errors.Is(err, llmgateway.ErrSecretUnavailable):
		fail(w, r, http.StatusConflict, "task.creation_not_retryable", "The frozen model credential is no longer available.")
	case errors.Is(err, taskpolicy.ErrForbidden):
		fail(w, r, http.StatusForbidden, "task.forbidden", "The Task could not be authorized.")
	case err != nil:
		fail(w, r, http.StatusInternalServerError, "task.creation_retry_failed", "Task creation could not be retried.")
	default:
		response.Accepted(w, r, map[string]bool{"retried": true})
	}
}

func (h *Handler) deleteTask(w http.ResponseWriter, r *http.Request) {
	var request taskRef
	if !body(w, r, &request) {
		return
	}
	if !validTaskRef(request) {
		invalid(w, r)
		return
	}
	if !h.requireTasks(w, r) {
		return
	}
	if _, ok := workspace(w, r, request.WorkspaceID); !ok {
		return
	}
	if err := h.services.Tasks.Tasks.Delete(r.Context(), request.WorkspaceID, request.TaskID); err != nil {
		taskReadFailure(w, r, err, "task.delete_failed", "The Task could not be deleted.")
		return
	}
	response.OK(w, r, map[string]bool{"deleted": true})
}

func (h *Handler) startDemo(w http.ResponseWriter, r *http.Request) {
	var request struct{}
	if !body(w, r, &request) {
		return
	}
	if _, err := authz.Principal(r.Context()); err != nil {
		authFailure(w, r, err)
		return
	}
	if !h.services.AllowDemo || h.services.Tasks.Demo == nil {
		fail(w, r, http.StatusNotFound, "task.demo_unavailable", "Demo Task creation is unavailable.")
		return
	}
	taskID, err := h.services.Tasks.Demo.StartDemo(r.Context())
	if err != nil {
		fail(w, r, http.StatusInternalServerError, "task.demo_failed", "The demo Task could not be started.")
		return
	}
	response.Accepted(w, r, map[string]string{"taskId": taskID})
}

func (h *Handler) pauseTask(w http.ResponseWriter, r *http.Request) {
	var request taskRef
	if !body(w, r, &request) {
		return
	}
	h.controlTask(w, r, request.WorkspaceID, request.TaskID, "", true)
}

func (h *Handler) cancelTask(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID string `json:"workspaceId"`
		TaskID      string `json:"taskId"`
		Reason      string `json:"reason,omitempty"`
	}
	if !body(w, r, &request) {
		return
	}
	h.controlTask(w, r, request.WorkspaceID, request.TaskID, request.Reason, false)
}

func (h *Handler) controlTask(w http.ResponseWriter, r *http.Request, workspaceID, taskID, reason string, pause bool) {
	if strings.TrimSpace(workspaceID) == "" || strings.TrimSpace(taskID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, workspaceID)
	if !ok {
		return
	}
	if h.services.Tasks.TaskControl == nil {
		unavailable(w, r, "task.control_unavailable", "Task control is unavailable.")
		return
	}
	var err error
	if pause {
		err = h.services.Tasks.TaskControl.PauseTask(r.Context(), workspaceID, taskID, principal.SubjectID)
	} else {
		err = h.services.Tasks.TaskControl.CancelTask(r.Context(), workspaceID, taskID, principal.SubjectID, reason)
	}
	if err != nil {
		taskOperationFailure(w, r, err)
		return
	}
	response.Accepted(w, r, map[string]bool{"accepted": true})
}

func (h *Handler) publishMergeRequest(w http.ResponseWriter, r *http.Request) {
	var request taskRef
	if !body(w, r, &request) {
		return
	}
	if !validTaskRef(request) {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	if h.services.Tasks.TaskPublish == nil {
		unavailable(w, r, "task.publish_unavailable", "Merge Request publication is unavailable.")
		return
	}
	value, err := h.services.Tasks.TaskPublish.PublishMergeRequest(r.Context(), request.WorkspaceID, request.TaskID, principal.SubjectID)
	if err != nil {
		taskOperationFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) listRuntimeSnapshots(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true},
		decode.Field{Name: "page"}, decode.Field{Name: "size"},
	)
	if !ok {
		return
	}
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	if h.services.Tasks.RuntimeRestore == nil {
		unavailable(w, r, "task_runtime.snapshot_unavailable", "Runtime snapshots are unavailable.")
		return
	}
	items, err := h.services.Tasks.RuntimeRestore.ListRuntimeSnapshots(r.Context(), values.String("workspaceId"), values.String("taskId"))
	if err != nil {
		runtimeRestoreFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, paginate(items, page), len(items))
}

func (h *Handler) restoreTask(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID string `json:"workspaceId"`
		TaskID      string `json:"taskId"`
		SnapshotID  string `json:"snapshotId"`
	}
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" || strings.TrimSpace(request.SnapshotID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	if h.services.Tasks.RuntimeRestore == nil {
		unavailable(w, r, "task_runtime.restore_unavailable", "Runtime restore is unavailable.")
		return
	}
	value, err := h.services.Tasks.RuntimeRestore.RestoreRuntime(r.Context(), taskcontract.RestoreRequest{
		WorkspaceID: request.WorkspaceID, TaskID: request.TaskID, SnapshotID: request.SnapshotID,
		RequestedByUserID: principal.SubjectID, IdempotencyKey: key,
	})
	if err != nil {
		runtimeRestoreFailure(w, r, err)
		return
	}
	response.Accepted(w, r, value)
}

func (h *Handler) restartStage(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID string `json:"workspaceId"`
		TaskID      string `json:"taskId"`
		WorkNodeID  string `json:"workNodeId"`
	}
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" || strings.TrimSpace(request.WorkNodeID) == "" {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	commandID := r.Header.Get("Idempotency-Key")
	if commandID == "" {
		commandID = uuid.NewString()
	}
	if h.services.Tasks.StageRestart == nil {
		unavailable(w, r, "worknode.restart_unavailable", "WorkNode restart is unavailable.")
		return
	}
	if err := h.services.Tasks.StageRestart.RestartStage(r.Context(), taskcontract.ResumeStageInput{WorkspaceID: request.WorkspaceID, TaskID: request.TaskID, WorkNodeID: request.WorkNodeID, CreatedByUserID: principal.SubjectID, CommandID: commandID}); err != nil {
		taskOperationFailure(w, r, err)
		return
	}
	response.Accepted(w, r, acceptedCommandResponse{Accepted: true, CommandID: commandID})
}

func (h *Handler) resumeStage(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID                 string `json:"workspaceId"`
		TaskID                      string `json:"taskId"`
		WorkNodeID                  string `json:"workNodeId"`
		ExpectedExecutionGeneration uint64 `json:"expectedExecutionGeneration"`
		ExpectedAttempt             int    `json:"expectedAttempt"`
		ExpectedSessionID           string `json:"expectedSessionId"`
		ExpectedRuntimeGeneration   int    `json:"expectedRuntimeGeneration"`
		Text                        string `json:"text,omitempty"`
		Markdown                    string `json:"markdown,omitempty"`
		Filename                    string `json:"filename,omitempty"`
		ConfirmSideEffects          bool   `json:"confirmSideEffects,omitempty"`
	}
	if !body(w, r, &request) {
		return
	}
	if !validResume(request.WorkspaceID, request.TaskID, request.WorkNodeID, request.Text, request.Markdown, request.Filename) {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	commandID := r.Header.Get("Idempotency-Key")
	if commandID == "" {
		commandID = uuid.NewString()
	}
	if h.services.Tasks.StageResume == nil {
		unavailable(w, r, "worknode.resume_unavailable", "WorkNode resume is unavailable.")
		return
	}
	err := h.services.Tasks.StageResume.ResumeStage(r.Context(), taskcontract.ResumeStageInput{
		CommandID:   commandID,
		WorkspaceID: request.WorkspaceID, TaskID: request.TaskID, WorkNodeID: request.WorkNodeID,
		ExpectedExecutionGeneration: request.ExpectedExecutionGeneration, ExpectedAttempt: request.ExpectedAttempt,
		ExpectedSessionID: request.ExpectedSessionID, ExpectedRuntimeGeneration: request.ExpectedRuntimeGeneration,
		CreatedByUserID: principal.SubjectID, Text: request.Text, Markdown: request.Markdown,
		Filename: request.Filename, ConfirmSideEffects: request.ConfirmSideEffects,
	})
	if err != nil {
		taskOperationFailure(w, r, err)
		return
	}
	response.Accepted(w, r, acceptedCommandResponse{Accepted: true, CommandID: commandID})
}

func validResume(workspaceID, taskID, workNodeID, text, markdown, filename string) bool {
	return strings.TrimSpace(workspaceID) != "" && strings.TrimSpace(taskID) != "" && strings.TrimSpace(workNodeID) != "" &&
		len([]byte(text)) <= taskcontract.MaxResumeDirectiveTextBytes && len([]byte(markdown)) <= taskcontract.MaxResumeDirectiveMarkdownBytes &&
		(filename == "" || markdown != "" && !strings.ContainsAny(filename, `/\\`) && filename != "." && filename != "..")
}

func (h *Handler) decideApproval(w http.ResponseWriter, r *http.Request) {
	var request struct {
		WorkspaceID                 string                                  `json:"workspaceId"`
		TaskID                      string                                  `json:"taskId"`
		ApprovalID                  string                                  `json:"approvalId"`
		ExpectedExecutionGeneration uint64                                  `json:"expectedExecutionGeneration"`
		Decision                    taskcontract.CompletionApprovalDecision `json:"decision"`
		Reason                      string                                  `json:"reason,omitempty"`
	}
	if !body(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" || strings.TrimSpace(request.ApprovalID) == "" || request.ExpectedExecutionGeneration == 0 || !validApprovalDecision(request.Decision, request.Reason) {
		invalid(w, r)
		return
	}
	principal, ok := workspace(w, r, request.WorkspaceID)
	if !ok {
		return
	}
	key, ok := idempotencyKey(w, r)
	if !ok {
		return
	}
	if h.services.Tasks.CompletionApproval == nil {
		unavailable(w, r, "task.approval_unavailable", "Task completion approval is unavailable.")
		return
	}
	err := h.services.Tasks.CompletionApproval.DecideCompletionApproval(r.Context(), taskcontract.CompletionApprovalInput{
		WorkspaceID: request.WorkspaceID, TaskID: request.TaskID, ApprovalID: request.ApprovalID,
		RequestedByUserID: principal.SubjectID, IdempotencyKey: key,
		ExpectedExecutionGeneration: request.ExpectedExecutionGeneration, Decision: request.Decision,
		Reason: strings.TrimSpace(request.Reason),
	})
	if err != nil {
		taskOperationFailure(w, r, err)
		return
	}
	response.Accepted(w, r, map[string]bool{"accepted": true})
}

func validApprovalDecision(decision taskcontract.CompletionApprovalDecision, reason string) bool {
	switch decision {
	case taskcontract.CompletionApprovalApprove:
		return true
	case taskcontract.CompletionApprovalRequestChanges, taskcontract.CompletionApprovalReject:
		return strings.TrimSpace(reason) != ""
	default:
		return false
	}
}

func (h *Handler) getEventContent(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true},
		decode.Field{Name: "contentId", Required: true}, decode.Field{Name: "offset", Required: true}, decode.Field{Name: "limit", Required: true},
	)
	if !ok || !h.requireTasks(w, r) {
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	offset, limit, ok := chunkRange(values.String("offset"), values.String("limit"), 4, taskcontract.MaxEventContentPage)
	if !ok {
		invalid(w, r)
		return
	}
	value, err := h.services.Tasks.Tasks.ReadEventContent(r.Context(), values.String("workspaceId"), values.String("taskId"), values.String("contentId"), offset, limit)
	if err != nil {
		eventContentFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) listStageFiles(w http.ResponseWriter, r *http.Request) {
	values, ok := h.stageFileQuery(w, r, false)
	if !ok || !h.requireTasks(w, r) {
		return
	}
	page, err := values.Pagination()
	if err != nil {
		invalid(w, r)
		return
	}
	value, err := h.services.Tasks.Tasks.ListStageFiles(r.Context(), values.String("workspaceId"), values.String("taskId"), values.String("workNodeId"), taskcontract.StageFileScope(values.String("scope")))
	if err != nil {
		stageFileFailure(w, r, err)
		return
	}
	response.List(w, r, http.StatusOK, paginate(value.Files, page), len(value.Files))
}

func (h *Handler) readStageFile(w http.ResponseWriter, r *http.Request) {
	values, ok := h.stageFileQuery(w, r, true)
	if !ok || !h.requireTasks(w, r) {
		return
	}
	offset, limit, valid := chunkRange(values.String("offset"), values.String("limit"), 1, taskcontract.MaxStageFilePage)
	if !valid {
		invalid(w, r)
		return
	}
	value, err := h.services.Tasks.Tasks.ReadStageFile(r.Context(), values.String("workspaceId"), values.String("taskId"), values.String("workNodeId"), taskcontract.StageFileScope(values.String("scope")), values.String("path"), offset, limit)
	if err != nil {
		stageFileFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) readTaskDiff(w http.ResponseWriter, r *http.Request) {
	values, ok := query(w, r,
		decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true}, decode.Field{Name: "workNodeId", Required: true},
		decode.Field{Name: "offset", Required: true}, decode.Field{Name: "limit", Required: true},
	)
	if !ok || !h.requireTasks(w, r) {
		return
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return
	}
	offset, limit, valid := chunkRange(values.String("offset"), values.String("limit"), 1, taskcontract.MaxStageFilePage)
	if !valid {
		invalid(w, r)
		return
	}
	value, err := h.services.Tasks.Tasks.ReadTaskDiff(r.Context(), values.String("workspaceId"), values.String("taskId"), values.String("workNodeId"), offset, limit)
	if err != nil {
		stageFileFailure(w, r, err)
		return
	}
	response.OK(w, r, value)
}

func (h *Handler) stageFileQuery(w http.ResponseWriter, r *http.Request, read bool) (decode.Values, bool) {
	fields := []decode.Field{{Name: "workspaceId", Required: true}, {Name: "taskId", Required: true}, {Name: "workNodeId", Required: true}, {Name: "scope", Required: true}}
	if read {
		fields = append(fields, decode.Field{Name: "path", Required: true}, decode.Field{Name: "offset", Required: true}, decode.Field{Name: "limit", Required: true})
	} else {
		fields = append(fields, decode.Field{Name: "page"}, decode.Field{Name: "size"})
	}
	values, ok := query(w, r, fields...)
	if !ok {
		return values, false
	}
	if _, ok = workspace(w, r, values.String("workspaceId")); !ok {
		return values, false
	}
	scope := taskcontract.StageFileScope(values.String("scope"))
	if scope != taskcontract.StageFileCode && scope != taskcontract.StageFileArtifact {
		invalid(w, r)
		return values, false
	}
	return values, true
}

func (h *Handler) taskQuery(w http.ResponseWriter, r *http.Request) (decode.Values, bool) {
	values, ok := query(w, r, decode.Field{Name: "workspaceId", Required: true}, decode.Field{Name: "taskId", Required: true})
	if !ok {
		return values, false
	}
	_, ok = workspace(w, r, values.String("workspaceId"))
	return values, ok
}

func (h *Handler) requireTasks(w http.ResponseWriter, r *http.Request) bool {
	if h.services.Tasks.Tasks == nil {
		unavailable(w, r, "task.unavailable", "Task service is unavailable.")
		return false
	}
	return true
}

func validTaskRef(request taskRef) bool {
	return strings.TrimSpace(request.WorkspaceID) != "" && strings.TrimSpace(request.TaskID) != ""
}

func chunkRange(offsetText, limitText string, minimum, maximum int) (int64, int, bool) {
	offset, offsetErr := strconv.ParseInt(offsetText, 10, 64)
	limit, limitErr := strconv.Atoi(limitText)
	return offset, limit, offsetErr == nil && limitErr == nil && offset >= 0 && limit >= minimum && limit <= maximum
}

func taskReadFailure(w http.ResponseWriter, r *http.Request, err error, code, info string) {
	if errors.Is(err, taskcontract.ErrTaskNotFound) {
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
		return
	}
	fail(w, r, http.StatusInternalServerError, code, info)
}

func taskCreateFailure(w http.ResponseWriter, r *http.Request, err error) {
	if writeTaskPrerequisiteFailure(w, r, err) {
		return
	}
	switch {
	case errors.Is(err, skybotpersonal.ErrRetired):
		fail(w, r, http.StatusGone, "skybot.personal_runner.retired", "Choose a model configured with a personal API key in the Sandbox.")
	case errors.Is(err, skybotpersonal.ErrUnavailable):
		fail(w, r, http.StatusConflict, "task.personal_unavailable", "Connect an online personal Runner before starting this task.")
	case errors.Is(err, skybotpersonal.ErrInvalid):
		invalid(w, r)
	case errors.Is(err, executioncore.ErrTargetUnavailable):
		fail(w, r, http.StatusConflict, "task.execution_target_unavailable", "所选本地机器离线、未授权或不具备 Workflow 执行能力。")
	case errors.Is(err, taskpolicy.ErrForbidden):
		fail(w, r, http.StatusForbidden, "task.forbidden", "The Task cannot be created in this Workspace.")
	case errors.Is(err, taskpolicy.ErrOrganizationInactive):
		fail(w, r, http.StatusForbidden, "organization.inactive", "The Workspace Organization is inactive.")
	case errors.Is(err, taskpolicy.ErrDisabled), errors.Is(err, taskpolicy.ErrTokenExhausted), errors.Is(err, taskpolicy.ErrCostExhausted), errors.Is(err, taskpolicy.ErrUnavailable):
		taskModelFailure(w, r, err)
	case errors.Is(err, environmentconfig.ErrForbidden):
		fail(w, r, http.StatusForbidden, "environment_config.forbidden", "You cannot use this artifact environment configuration.")
	case errors.Is(err, environmentconfig.ErrMissingKeys):
		fail(w, r, http.StatusUnprocessableEntity, "environment_config.missing_keys", "The selected environment is missing required artifact variables.")
	case errors.Is(err, environmentconfig.ErrNotFound), errors.Is(err, environmentconfig.ErrInvalid):
		fail(w, r, http.StatusBadRequest, "environment_config.invalid", "Select an available environment and published artifact template.")
	case errors.Is(err, environmentconfig.ErrRevisionConflict):
		fail(w, r, http.StatusConflict, "environment_config.conflict", "The frozen environment configuration does not match this use.")

	case errors.Is(err, llmgateway.ErrForbidden), errors.Is(err, gitconnector.ErrForbidden), errors.Is(err, projectknowledge.ErrForbidden):
		fail(w, r, http.StatusForbidden, "task.forbidden", "The Task cannot be created in this Workspace.")
	case errors.Is(err, projectknowledge.ErrNotFound):
		fail(w, r, http.StatusNotFound, "project.not_found", "The selected Project was not found.")
	case errors.Is(err, llmgateway.ErrSecretUnavailable):
		chatFailure(w, r, workspaceagent.ErrPersonalCredentialUnavailable)
	case errors.Is(err, llmgateway.ErrNotFound), errors.Is(err, llmgateway.ErrInvalid):
		fail(w, r, http.StatusUnprocessableEntity, "task.model_unavailable", "The selected model is unavailable.")
	case errors.Is(err, taskcontract.ErrTaskCreationConflict):
		fail(w, r, http.StatusConflict, "task.idempotency_conflict", "The idempotency key belongs to a different Task request.")
	case errors.Is(err, executioncore.ErrInvalidIntent), errors.Is(err, taskcontract.ErrUnsupportedFlow), errors.Is(err, gitconnector.ErrInvalid):
		invalid(w, r)
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	default:
		fail(w, r, http.StatusInternalServerError, "task.create_failed", "The Task could not be created.")
	}
}

func taskModelFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, taskpolicy.ErrDisabled):
		fail(w, r, http.StatusForbidden, "task.model_disabled", "The selected model is disabled by Workspace policy.")
	case errors.Is(err, taskpolicy.ErrTokenExhausted):
		fail(w, r, http.StatusTooManyRequests, "task.model_token_quota_exhausted", "The Workspace monthly model Token quota is exhausted.")
	case errors.Is(err, taskpolicy.ErrCostExhausted):
		fail(w, r, http.StatusTooManyRequests, "task.model_cost_quota_exhausted", "The Workspace monthly model cost quota is exhausted.")
	default:
		unavailable(w, r, "task.model_policy_unavailable", "Workspace model policy is unavailable.")
	}
}

func runtimeRestoreFailure(w http.ResponseWriter, r *http.Request, err error) {
	if writeTaskPrerequisiteFailure(w, r, err) {
		return
	}
	switch {
	case errors.Is(err, taskcontract.ErrTaskNotFound), errors.Is(err, runtimesnapshot.ErrNotFound):
		fail(w, r, http.StatusNotFound, "task_runtime.snapshot_not_found", "The Task or runtime snapshot was not found.")
	case errors.Is(err, taskcontract.ErrRestoreUnavailable):
		unavailable(w, r, "task_runtime.restore_unavailable", "Runtime restore is unavailable.")
	case errors.Is(err, taskcontract.ErrRestoreConflict):
		fail(w, r, http.StatusConflict, "task_runtime.restore_conflict", "Runtime restore conflicts with another transition.")
	case errors.Is(err, runtimesnapshot.ErrInvalid):
		fail(w, r, http.StatusUnprocessableEntity, "task_runtime.snapshot_invalid", "The runtime snapshot is not restorable.")
	default:
		fail(w, r, http.StatusInternalServerError, "task_runtime.restore_failed", "Runtime restore failed.")
	}
}

func eventContentFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	case errors.Is(err, taskcontract.ErrEventContentNotFound):
		fail(w, r, http.StatusNotFound, "task.event_content_not_found", "The event content was not found.")
	case errors.Is(err, taskcontract.ErrInvalidEventContent):
		invalid(w, r)
	default:
		fail(w, r, http.StatusInternalServerError, "task.event_content_read_failed", "The event content could not be read.")
	}
}

func stageFileFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, taskcontract.ErrTaskNotFound):
		fail(w, r, http.StatusNotFound, "task.not_found", "The Task was not found.")
	case errors.Is(err, taskcontract.ErrStageFileNotFound):
		fail(w, r, http.StatusNotFound, "worknode.file_not_found", "The WorkNode file was not found.")
	case errors.Is(err, taskcontract.ErrStageFilesUnavailable):
		unavailable(w, r, "worknode.files_unavailable", "WorkNode files are unavailable.")
	case errors.Is(err, taskcontract.ErrInvalidStageFile):
		invalid(w, r)
	default:
		fail(w, r, http.StatusInternalServerError, "worknode.file_read_failed", "WorkNode files could not be read.")
	}
}

func (h *Handler) recoveryStatus(w http.ResponseWriter, r *http.Request) {
	workspaceID, taskID, commandID := r.URL.Query().Get("workspaceId"), r.URL.Query().Get("taskId"), r.URL.Query().Get("commandId")
	if workspaceID == "" || taskID == "" || commandID == "" {
		invalid(w, r)
		return
	}
	if _, ok := workspace(w, r, workspaceID); !ok {
		return
	}
	if h.services.Tasks.RecoveryCommands == nil {
		unavailable(w, r, "task.recovery_unavailable", "Recovery commands are unavailable.")
		return
	}
	result, err := h.services.Tasks.RecoveryCommands.RecoveryStatus(r.Context(), workspaceID, taskID, commandID)
	if err != nil {
		taskOperationFailure(w, r, err)
		return
	}
	response.OK(w, r, result)
}

func (h *Handler) personalTaskBrowser(w http.ResponseWriter, r *http.Request) bool {
	if h.services.PersonalRunnerBrowser == nil || h.services.Tasks.PersonalTasks == nil {
		unavailable(w, r, "task.personal_unavailable", "Personal Runner Task is unavailable.")
		return false
	}
	principal, ok := h.services.PersonalRunnerBrowser(r)
	if !ok || principal.IsService() {
		fail(w, r, http.StatusForbidden, "task.browser_required", "A browser session is required for personal subscription Tasks.")
		return false
	}
	*r = *r.WithContext(iam.WithPrincipal(r.Context(), principal))
	return true
}

func (h *Handler) submitTask(r *http.Request, actor iam.Principal, request taskcontract.CreateRequest) (string, error) {
	if request.ModelSource == "subscription" {
		return h.services.Tasks.PersonalTasks.CreatePersonal(r.Context(), request)
	}
	if llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) {
		if !h.verifiedModelBrowser(r, actor, request.WorkspaceID) {
			return "", taskpolicy.ErrForbidden
		}
		creator, ok := h.services.Tasks.Tasks.(interface {
			CreatePersonalProviderTask(context.Context, taskcontract.CreateRequest) (string, error)
		})
		if !ok {
			return "", taskpolicy.ErrUnavailable
		}
		return creator.CreatePersonalProviderTask(r.Context(), request)
	}
	return h.services.Tasks.Tasks.Create(r.Context(), request)
}
