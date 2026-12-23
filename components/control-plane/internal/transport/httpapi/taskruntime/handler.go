// Package taskruntime exposes Task, Chat, runtime-worknode, observability, Session,
// and Agent IDE operations over the HTTP Query/Command transport.
package taskruntime

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/rbac"
	sandboxaccess "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/access/ide"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/authz"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/decode"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/response"
	roleimhttp "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/transport/httpapi/roleim"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/projectmemory"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

const apiPrefix = "/api/v1/"

type ChatService interface {
	ListPersonalConversations(context.Context, iam.Principal, string, workspaceagent.ConversationType) ([]workspaceagent.Conversation, error)
	GetConversation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationDetail, error)
	SubmitTurn(context.Context, iam.Principal, workspaceagent.SubmitTurnRequest) (workspaceagent.Acceptance, error)
	DecideProposal(context.Context, iam.Principal, workspaceagent.DecideProposalRequest) (workspaceagent.ActionProposal, error)
	CompleteActionForm(context.Context, iam.Principal, workspaceagent.CompleteActionFormRequest) (workspaceagent.ActionProposal, error)
	CancelTurn(context.Context, iam.Principal, workspaceagent.CancelTurnRequest) (workspaceagent.Turn, workspaceagent.Event, error)
	GetActionModeSettings(context.Context, iam.Principal, string, string) (workspaceagent.ActionModeSettings, error)
	UpdateActionMode(context.Context, iam.Principal, workspaceagent.UpdateActionModeRequest) (workspaceagent.ActionModeSettings, error)
	ListConversationFiles(context.Context, iam.Principal, string, string, conversationworkspace.Scope) (conversationworkspace.FileList, error)
	ReadConversationFile(context.Context, iam.Principal, string, string, conversationworkspace.Scope, string, int64, int) (conversationworkspace.FileChunk, error)
	StartConversationRepositoryClone(context.Context, iam.Principal, workspaceagent.RepositoryCloneStartRequest) (workspaceagent.RepositoryCloneJob, error)
	ListConversationRepositoryClones(context.Context, iam.Principal, string, string) ([]workspaceagent.RepositoryCloneJob, error)
	CloneConversationRepository(context.Context, iam.Principal, conversationworkspace.RepositoryCloneRequest) (conversationworkspace.RepositoryCloneResult, error)
}

// chatRepositoryReviewer remains separate from ChatService to preserve
// compatibility for existing Chat implementations while a runtime rolls out
// repository review support.
type chatRepositoryReviewer interface {
	ListConversationRepositories(context.Context, iam.Principal, string, string) (conversationworkspace.RepositoryList, error)
	ConversationRepositoryChanges(context.Context, iam.Principal, string, string, string) (conversationworkspace.RepositoryChanges, error)
	ConversationRepositoryDiff(context.Context, iam.Principal, string, string, string, string) (conversationworkspace.RepositoryDiff, error)
}

type ChatModelService interface {
	ListAvailableModels(context.Context, iam.Principal, string, workspaceagent.ConversationType, string) (workspaceagent.AvailableModels, error)
}

type managedRoleModelService interface {
	ListManagedRoleModels(context.Context, iam.Principal, string) (workspaceagent.AvailableModels, error)
}

type ChatConversationLifecycleService interface {
	RenameConversation(context.Context, iam.Principal, workspaceagent.RenameConversationRequest) (workspaceagent.Conversation, error)
	DeleteConversation(context.Context, iam.Principal, workspaceagent.DeleteConversationRequest) error
}

type chatConversationArchiveService interface {
	ArchiveConversation(context.Context, iam.Principal, workspaceagent.ArchiveConversationRequest) (workspaceagent.Conversation, error)
	ListArchivedConversationsPage(context.Context, iam.Principal, string, int, int) (workspaceagent.ConversationPage, error)
}

type chatConversationPreparationService interface {
	PrepareConversation(context.Context, iam.Principal, workspaceagent.PrepareConversationRequest) (workspaceagent.ConversationDetail, error)
}

type chatConversationPreparationReader interface {
	GetConversationPreparation(context.Context, iam.Principal, string, string) (workspaceagent.ConversationPreparation, error)
}

type chatUserQuestionService interface {
	ListUserQuestions(context.Context, iam.Principal, string, string) ([]userquestionv1.Question, error)
	RespondUserQuestion(context.Context, iam.Principal, string, string, userquestionv1.RespondRequest) (userquestionv1.Question, error)
	DeliverUserQuestion(context.Context, iam.Principal, workspaceagent.DeliverUserQuestionRequest) (userquestionv1.Question, error)
}

type RoleAgentService interface {
	DispatchDirect(context.Context, iam.Principal, collaboration.DirectDispatchRequest) (collaboration.DirectDispatchResult, error)
	CancelDirect(context.Context, iam.Principal, string, string, string) error
	RecommendByUser(context.Context, iam.Principal, collaboration.RecommendRequest) (collaboration.Recommendation, error)
	Decide(context.Context, iam.Principal, collaboration.DecisionRequest) (collaboration.Recommendation, *collaboration.Session, error)
	List(context.Context, iam.Principal, string, string) (collaboration.ConversationState, error)
	Leave(context.Context, iam.Principal, collaboration.LeaveRequest) (collaboration.Session, error)
	ListCredentialStatuses(context.Context, iam.Principal, string, string) ([]collaboration.CredentialStatus, error)
	SaveCredential(context.Context, iam.Principal, collaboration.SaveCredentialRequest) (collaboration.CredentialStatus, error)
	DeleteCredential(context.Context, iam.Principal, collaboration.DeleteCredentialRequest) error
}

type IDEAccessService interface {
	Acquire(ideaccess.Scope, string) (ideaccess.Lease, error)
	AcquireControl(string, string, bool) (ideaccess.Lease, error)
	ReleaseControl(string, string) (ideaccess.Lease, error)
	Validate(ideaccess.Scope, string, string, bool) (ideaccess.Lease, error)
}

// IDELauncher 为通过 Task/Attempt 授权的作用域签发网关入口，不返回 Runner 内部地址。
type IDELauncher interface {
	IssueIDELaunch(context.Context, iam.Principal, ideaccess.Scope) (sandboxaccess.Launch, error)
}

type ProjectMemoryHistoryService interface {
	HistoryProjectMemory(ctx context.Context, scope projectmemory.Scope, id, cursor string, size int) (projectmemory.HistoryPage, error)
	RestoreProjectMemory(ctx context.Context, scope projectmemory.Scope, id string, revision, expectedRevision uint64, idempotencyKey string) (api.ProjectMemory, error)
}

type ObservabilityContentService interface {
	ObservabilityContent(context.Context, string, string) (observability.Content, error)
}

type Services struct {
	BrowserSession        func(context.Context, *http.Request) (iam.Principal, bool)
	PersonalRunnerBrowser func(*http.Request) (iam.Principal, bool)
	Overview              OverviewReader
	MergeRequests         MergeRequestsReader
	Queue                 TaskQueueReader
	Works                 WorkReader
	Tasks                 taskcontract.Application
	Chat                  ChatService
	ProjectMemoryHistory  ProjectMemoryHistoryService
	RoleAgents            RoleAgentService
	CollaborationRuns     roleimhttp.Runs
	OwnerQuestions        interface {
		RespondUserQuestion(context.Context, iam.Principal, string, string, userquestionv1.RespondRequest) (userquestionv1.Question, error)
	}
	IDE                  IDEAccessService
	IDELauncher          IDELauncher
	ObservabilityContent ObservabilityContentService
	ContentAccessAudit   ContentAccessAuditor
	Authorizer           rbac.Authorizer
	AllowDemo            bool
}

type Handler struct {
	services           Services
	operations         map[string]route
	configurationCache *chatConfigurationCache
}

func New(services Services) *Handler {
	handler := &Handler{services: services, configurationCache: newChatConfigurationCache()}
	handler.operations = handler.buildRoutes()
	return handler
}

type route struct {
	method string
	handle func(http.ResponseWriter, *http.Request)
}

func (h *Handler) routes() map[string]route {
	return h.operations
}

func (h *Handler) buildRoutes() map[string]route {
	return map[string]route{
		apiPrefix + "task/workspace":                         {http.MethodPost, h.taskWorkspace},
		apiPrefix + "session/composer":                       {http.MethodGet, h.readSessionComposer},
		apiPrefix + "session/queue/control":                  {http.MethodPost, h.controlSessionQueue},
		apiPrefix + "session/composer/send":                  {http.MethodPost, h.sendSessionComposer},
		apiPrefix + "task/pause":                             {http.MethodPost, h.pauseTask},
		apiPrefix + "task/cancel":                            {http.MethodPost, h.cancelTask},
		apiPrefix + "task/merge-request-publish":             {http.MethodPost, h.publishMergeRequest},
		apiPrefix + "task/list":                              {http.MethodGet, h.listTasks},
		apiPrefix + "work/merge-requests":                    {http.MethodGet, h.workMergeRequests},
		apiPrefix + "work/overview":                          {http.MethodGet, h.workOverview},
		apiPrefix + "task/followup-list":                     {http.MethodPost, h.listTaskFollowups},
		apiPrefix + "task/queue-list":                        {http.MethodGet, h.listTaskQueue},
		apiPrefix + "task/runtime-get":                       {http.MethodGet, h.getTaskRuntime},
		apiPrefix + "work/material-decision":                 {http.MethodPost, h.decideWorkMaterials},
		apiPrefix + "work/list":                              {http.MethodGet, h.listWorks},
		apiPrefix + "task/create":                            {http.MethodPost, h.createTask},
		apiPrefix + "task/rebuild":                           {http.MethodPost, h.rebuildTask},
		apiPrefix + "task/creation-retry":                    {http.MethodPost, h.retryTaskCreation},
		apiPrefix + "task/learning-retry":                    {http.MethodPost, h.retryTaskLearning},
		apiPrefix + "task/delete":                            {http.MethodPost, h.deleteTask},
		apiPrefix + "task/start-demo":                        {http.MethodPost, h.startDemo},
		apiPrefix + "task/conversation-archive":              {http.MethodGet, h.getConversationArchive},
		apiPrefix + "task/get-snapshot":                      {http.MethodGet, h.getTaskSnapshot},
		apiPrefix + "task/runtime-snapshots-list":            {http.MethodGet, h.listRuntimeSnapshots},
		apiPrefix + "task/restore":                           {http.MethodPost, h.restoreTask},
		apiPrefix + "task/question-list":                     {http.MethodGet, h.listTaskQuestions},
		apiPrefix + "task/question-respond":                  {http.MethodPost, h.respondTaskQuestion},
		apiPrefix + "task/approval-decide":                   {http.MethodPost, h.decideApproval},
		apiPrefix + "task/get-event-content":                 {http.MethodGet, h.getEventContent},
		apiPrefix + "task/diff-read":                         {http.MethodGet, h.readTaskDiff},
		apiPrefix + "worknode/restart":                       {http.MethodPost, h.restartStage},
		apiPrefix + "task/recovery-get":                      {http.MethodGet, h.recoveryStatus},
		apiPrefix + "worknode/resume":                        {http.MethodPost, h.resumeStage},
		apiPrefix + "worknode/files-list":                    {http.MethodGet, h.listStageFiles},
		apiPrefix + "worknode/file-read":                     {http.MethodGet, h.readStageFile},
		apiPrefix + "chat/instructions-preview":              {http.MethodGet, h.previewChatInstructions},
		apiPrefix + "chat/project-repository-association":    {http.MethodPost, h.setChatProjectRepositoryAssociation},
		apiPrefix + "chat/project-threads":                   {http.MethodGet, h.listChatProjectThreads},
		apiPrefix + "chat/project-thread":                    {http.MethodGet, h.getChatProjectThread},
		apiPrefix + "chat/project-thread-create":             {http.MethodPost, h.createChatProjectThread},
		apiPrefix + "chat/project-thread-review":             {http.MethodPost, h.reviewChatProjectThread},
		apiPrefix + "chat/project-thread-cleanup":            {http.MethodPost, h.cleanupChatProjectThread},
		apiPrefix + "chat/project-workbench-snapshot":        {http.MethodGet, h.getChatProjectWorkbench},
		apiPrefix + "chat/project-workbench-events":          {http.MethodGet, h.getChatProjectWorkbenchEvents},
		apiPrefix + "chat/project-workbench-analytics":       {http.MethodGet, h.getChatProjectWorkbenchAnalytics},
		apiPrefix + "chat/project-thread-dispatches":         {http.MethodGet, h.listChatProjectDispatches},
		apiPrefix + "chat/project-thread-dispatch":           {http.MethodPost, h.dispatchChatProjectThread},
		apiPrefix + "chat/project-thread-dispatch-get":       {http.MethodGet, h.getChatProjectDispatch},
		apiPrefix + "chat/project-thread-dispatch-decision":  {http.MethodPost, h.decideChatProjectDispatch},
		apiPrefix + "chat/project-thread-dispatch-cancel":    {http.MethodPost, h.cancelChatProjectDispatch},
		apiPrefix + "chat/project-thread-delivery-capture":   {http.MethodPost, h.captureChatProjectDelivery},
		apiPrefix + "chat/project-thread-delivery":           {http.MethodGet, h.getChatProjectDelivery},
		apiPrefix + "chat/project-thread-archive":            {http.MethodPost, h.archiveChatProjectThread},
		apiPrefix + "chat/project-main-bind":                 {http.MethodPost, h.bindChatProjectMain},
		apiPrefix + "chat/projects":                          {http.MethodGet, h.listChatProjects},
		apiPrefix + "chat/projects/create":                   {http.MethodPost, h.createChatProject},
		apiPrefix + "chat/projects/purge":                    {http.MethodPost, h.purgeChatProject},
		apiPrefix + "chat/projects/update":                   {http.MethodPost, h.updateChatProject},
		apiPrefix + "chat/projects/memories":                 {http.MethodGet, h.listChatProjectMemories},
		apiPrefix + "chat/projects/memory/upsert":            {http.MethodPost, h.upsertChatProjectMemory},
		apiPrefix + "chat/projects/memory/delete":            {http.MethodPost, h.deleteChatProjectMemory},
		apiPrefix + "chat/projects/memory/history":           {http.MethodGet, h.historyChatProjectMemory},
		apiPrefix + "chat/projects/memory/restore":           {http.MethodPost, h.restoreChatProjectMemory},
		apiPrefix + "chat/conversation-list":                 {http.MethodGet, h.listConversations},
		apiPrefix + "chat/conversation-get":                  {http.MethodGet, h.getConversation},
		apiPrefix + "chat/conversation-page":                 {http.MethodGet, h.getConversationPage},
		apiPrefix + "chat/event-history":                     {http.MethodGet, h.getConversationEventHistory},
		apiPrefix + "chat/conversation-prepare":              {http.MethodPost, h.prepareConversation},
		apiPrefix + "chat/conversation-preparation":          {http.MethodGet, h.getConversationPreparation},
		apiPrefix + "chat/conversation-rename":               {http.MethodPost, h.renameConversation},
		apiPrefix + "chat/conversation-archive":              {http.MethodPost, h.archiveConversation},
		apiPrefix + "chat/conversation-delete":               {http.MethodPost, h.deleteConversation},
		apiPrefix + "chat/context/clean":                     {http.MethodPost, h.cleanChatContext},
		apiPrefix + "chat/conversations/fork":                {http.MethodPost, h.forkChatConversation},
		apiPrefix + "chat/conversations/import":              {http.MethodPost, h.importChatConversation},
		apiPrefix + "chat/sidecar/send":                      {http.MethodPost, h.sendChatSidecar},
		apiPrefix + "chat/composer-predict":                  {http.MethodPost, h.predictChatComposer},
		apiPrefix + "chat/queue/control":                     {http.MethodPost, h.controlChatQueue},
		apiPrefix + "chat/configuration":                     {http.MethodPost, h.readChatConfiguration},
		apiPrefix + "chat/queue/message":                     {http.MethodPost, h.editChatQueuedMessage},
		apiPrefix + "chat/send":                              {http.MethodPost, h.sendChat},
		apiPrefix + "chat/main-input-send":                   {http.MethodPost, h.sendChatMainInput},
		apiPrefix + "chat/main-input-stop":                   {http.MethodPost, h.stopChatMainInput},
		apiPrefix + "chat/model-list-available":              {http.MethodGet, h.listAvailableChatModels},
		apiPrefix + "chat/proposal-decide":                   {http.MethodPost, h.decideProposal},
		apiPrefix + "chat/action-form-complete":              {http.MethodPost, h.completeActionForm},
		apiPrefix + "chat/turn-cancel":                       {http.MethodPost, h.cancelChatTurn},
		apiPrefix + "chat/action-mode-get":                   {http.MethodGet, h.getChatActionMode},
		apiPrefix + "chat/action-mode-update":                {http.MethodPost, h.updateChatActionMode},
		apiPrefix + "chat/execution-preferences-update":      {http.MethodPost, h.updateChatExecutionPreferences},
		apiPrefix + "chat/session-files-list":                {http.MethodGet, h.listConversationFiles},
		apiPrefix + "chat/session-file-edit":                 {http.MethodPost, h.editConversationFile},
		apiPrefix + "chat/session-file-edit-control":         {http.MethodGet, h.getConversationFileEditControl},
		apiPrefix + "chat/session-file-edit-control-acquire": {http.MethodPost, h.acquireConversationFileEditControl},
		apiPrefix + "chat/session-file-edit-control-renew":   {http.MethodPost, h.renewConversationFileEditControl},
		apiPrefix + "chat/session-file-edit-control-release": {http.MethodPost, h.releaseConversationFileEditControl},
		apiPrefix + "chat/session-file-edit-status":          {http.MethodGet, h.getConversationFileEditStatus},
		apiPrefix + "chat/session-file-edit-reconcile":       {http.MethodPost, h.reconcileConversationFileEdit},
		apiPrefix + "chat/session/permission":                {http.MethodPost, h.respondAgentSessionPermission},
		apiPrefix + "chat/question-list":                     {http.MethodGet, h.listUserQuestions},
		apiPrefix + "chat/inbox-list":                        {http.MethodGet, h.listChatInbox},
		apiPrefix + "chat/question-respond":                  {http.MethodPost, h.respondUserQuestion},
		apiPrefix + "chat/question-deliver":                  {http.MethodPost, h.deliverUserQuestion},
		apiPrefix + "chat/session-file-read":                 {http.MethodGet, h.readConversationFile},
		apiPrefix + "chat/session-repositories-list":         {http.MethodGet, h.listConversationRepositories},
		apiPrefix + "chat/session-repository-changes":        {http.MethodGet, h.conversationRepositoryChanges},
		apiPrefix + "chat/session-repository-diff":           {http.MethodGet, h.conversationRepositoryDiff},
		apiPrefix + "chat/session-repository-clone-start":    {http.MethodPost, h.startConversationRepositoryClone},
		apiPrefix + "chat/project-repository-clone-start":    {http.MethodPost, h.startProjectRepositoryClone},
		apiPrefix + "chat/project-repository-clone-list":     {http.MethodGet, h.listProjectRepositoryClones},
		apiPrefix + "chat/project-repositories":              {http.MethodGet, h.listProjectRepositories},
		apiPrefix + "chat/session-repository-clone-list":     {http.MethodGet, h.listConversationRepositoryClones},
		apiPrefix + "chat/session-repository-clone":          {http.MethodPost, h.cloneConversationRepository},
		apiPrefix + "chat/role-agent-state":                  {http.MethodGet, h.getRoleAgentState},
		apiPrefix + "chat/role-agent-dispatch":               {http.MethodPost, h.dispatchRoleAgent},
		apiPrefix + "chat/role-agent-recommend":              {http.MethodPost, h.recommendRoleAgent},
		apiPrefix + "chat/role-agent-decide":                 {http.MethodPost, h.decideRoleAgent},
		apiPrefix + "chat/role-agent-leave":                  {http.MethodPost, h.leaveRoleAgent},
		apiPrefix + "chat/role-agent-credential-list":        {http.MethodGet, h.listRoleAgentCredentials},
		apiPrefix + "chat/role-agent-credential-save":        {http.MethodPost, h.saveRoleAgentCredential},
		apiPrefix + "chat/role-agent-credential-delete":      {http.MethodPost, h.deleteRoleAgentCredential},
		apiPrefix + "session/send":                           {http.MethodPost, h.sendSessionMessage},
		apiPrefix + "session/intervene":                      {http.MethodPost, h.interveneSession},
		apiPrefix + "observability/task-overview":            {http.MethodPost, h.taskOverview},
		apiPrefix + "observability/task-trace":               {http.MethodPost, h.taskTrace},
		apiPrefix + "observability/task-metrics":             {http.MethodPost, h.taskMetrics},
		apiPrefix + "observability/task-context":             {http.MethodPost, h.taskContext},
		apiPrefix + "observability/task-content":             {http.MethodPost, h.taskContent},
		apiPrefix + "observability/runs-list":                {http.MethodGet, h.listObservabilityRuns},
		apiPrefix + "observability/runs-resolve-task":        {http.MethodGet, h.resolveObservabilityRun},
		apiPrefix + "observability/runs-get":                 {http.MethodGet, h.getObservabilityRun},
		apiPrefix + "observability/workspace-overview":       {http.MethodGet, h.workspaceOverview},
		apiPrefix + "observability/workspace-heatmap":        {http.MethodGet, h.workspaceHeatmap},
		apiPrefix + "observability/workspace-model-cost":     {http.MethodGet, h.workspaceModelCost},
		apiPrefix + "observability/sessions-list":            {http.MethodGet, h.listObservabilitySessions},
		apiPrefix + "observability/sessions-get":             {http.MethodGet, h.getObservabilitySession},
		apiPrefix + "observability/status":                   {http.MethodGet, h.observabilityStatus},
		apiPrefix + "observability/runs-purge":               {http.MethodPost, h.purgeObservabilityRun},
		apiPrefix + "agent-ide/acquire":                      {http.MethodPost, h.acquireIDE},
		apiPrefix + "agent-ide/acquire-control":              {http.MethodPost, h.acquireIDEControl},
		apiPrefix + "agent-ide/release-control":              {http.MethodPost, h.releaseIDEControl},
		apiPrefix + "agent-ide/intent":                       {http.MethodPost, h.sendIDEIntent},
	}
}

// Register binds every operation as an exact ServeMux pattern. Exact
// registration lets Workflow and runtime-worknode operations safely share the
// /api/v1/worknode namespace without a catch-all handler ordering dependency.
func (h *Handler) Register(mux *http.ServeMux) {
	if h == nil || mux == nil {
		return
	}
	for _, path := range h.Paths() {
		mux.Handle(path, h)
	}
}

// Paths returns the deterministic exact registration set so composition roots
// can wrap the Handler with authentication before binding it.
func (h *Handler) Paths() []string {
	if h == nil {
		return nil
	}
	paths := make([]string, 0, len(h.operations))
	for path := range h.operations {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h == nil {
		fail(w, r, http.StatusServiceUnavailable, "task_runtime.unavailable", "Task runtime service is unavailable.")
		return
	}
	route, found := h.operations[r.URL.Path]
	if !found {
		fail(w, r, http.StatusNotFound, "request.not_found", "The requested operation was not found.")
		return
	}
	if r.Method != route.method {
		w.Header().Set("Allow", route.method)
		fail(w, r, http.StatusMethodNotAllowed, "request.method_not_allowed", "This operation does not support that HTTP method.")
		return
	}
	route.handle(w, r)
}

func fail(w http.ResponseWriter, r *http.Request, status int, code, info string) {
	response.Failure(w, r, response.Fault{Status: status, Code: code, Info: info})
}

func invalid(w http.ResponseWriter, r *http.Request) {
	fail(w, r, http.StatusBadRequest, "request.invalid", "The request does not match the operation contract.")
}

func unavailable(w http.ResponseWriter, r *http.Request, code, info string) {
	fail(w, r, http.StatusServiceUnavailable, code, info)
}

func body(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, decode.DefaultBodyLimit); err != nil {
		invalid(w, r)
		return false
	}
	return true
}

// chatAuthoringBodyLimit 为 4 MiB 编写正文预留 JSON 转义展开余量；普通聊天
// 正文仍由聊天服务的 32 KiB 校验拒绝，不能借更大的请求体绕过。
const chatAuthoringBodyLimit = 12 << 20

func chatBody(w http.ResponseWriter, r *http.Request, target any) bool {
	if err := decode.JSONBody(r, target, chatAuthoringBodyLimit); err != nil {
		invalid(w, r)
		return false
	}
	return true
}

func query(w http.ResponseWriter, r *http.Request, fields ...decode.Field) (decode.Values, bool) {
	values, err := decode.Query(r, decode.Spec{Fields: fields})
	if err != nil {
		invalid(w, r)
		return decode.Values{}, false
	}
	return values, true
}

func workspace(w http.ResponseWriter, r *http.Request, workspaceID string) (iam.Principal, bool) {
	principal, err := authz.RequireWorkspace(r.Context(), strings.TrimSpace(workspaceID))
	if err != nil {
		authFailure(w, r, err)
		return iam.Principal{}, false
	}
	return principal, true
}

func workspaceAdmin(w http.ResponseWriter, r *http.Request, workspaceID string) (iam.Principal, bool) {
	principal, err := authz.RequireWorkspaceAdmin(r.Context(), strings.TrimSpace(workspaceID))
	if err != nil {
		authFailure(w, r, err)
		return iam.Principal{}, false
	}
	return principal, true
}

func ideMember(w http.ResponseWriter, r *http.Request, workspaceID string) (iam.Principal, bool) {
	principal, ok := workspace(w, r, workspaceID)
	if !ok {
		return iam.Principal{}, false
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == workspaceID && membership.Role == iam.WorkspaceViewer {
			fail(w, r, http.StatusForbidden, "agent_ide.forbidden", "Agent IDE access requires a Workspace member role.")
			return iam.Principal{}, false
		}
	}
	return principal, true
}

func authFailure(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, authz.ErrUnauthenticated) {
		fail(w, r, http.StatusUnauthorized, "auth.unauthenticated", "Authentication is required.")
		return
	}
	fail(w, r, http.StatusForbidden, "auth.forbidden", "The authenticated user cannot access this Workspace.")
}

func idempotencyKey(w http.ResponseWriter, r *http.Request) (string, bool) {
	header := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if header == "" || len(header) > 128 || strings.ContainsAny(header, "\r\n") {
		invalid(w, r)
		return "", false
	}
	return header, true
}

func paginate[T any](values []T, page decode.Page) []T {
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
