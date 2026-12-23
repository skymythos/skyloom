package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	groupcontext "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/groupcontext"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type Executor interface {
	Run(context.Context, native.RunRequest, func(native.Event) error) error
	Permission(context.Context, native.PermissionResponse) error
}

// capacityAdmittingExecutor 在原生容量已预约、进程尚未启动时提交 turn.running。
type capacityAdmittingExecutor interface {
	RunWithAdmission(context.Context, native.RunRequest, func() (native.RunRequest, error), func(native.Event) error) error
}

type projectCapacityProvider interface {
	ProjectCapacity(context.Context, string, []string, []string) api.ProjectCapacity
}

// BrowserOperator 绑定当前会话已授权的可视浏览器。
type BrowserOperator interface {
	UseBrowserAuthorized(context.Context, string, string, sessiontools.BrowserInput, func(context.Context) error) (sessiontools.BrowserResult, error)
	HoldAgent(string, string) func()
}

type Server struct {
	browser            BrowserOperator
	groupContexts      *groupcontext.Store
	store              *Store
	generation         uint64
	executor           Executor
	telemetry          observability.Recorder
	memberPermission   func(context.Context, native.PermissionResponse) error
	ctx                context.Context
	cancel             context.CancelFunc
	mu                 sync.Mutex
	running            map[string]context.CancelFunc
	inputWorkers       map[string]bool
	inputWorkerCancels map[string]context.CancelFunc
	activeRequests     map[string]native.RunRequest
	workerExited       chan struct{}
	// false 表示已尝试但只导出部分证据；避免进程内重放重复计费，true 表示完整回放。
	memberTraces    map[string]bool
	wg              sync.WaitGroup
	autoCaptureMu   sync.Mutex
	autoCaptures    int
	autoCaptureDone chan struct{}
}

// ServerOptions 为执行观测注入 recorder；未配置时原有调用保持无遥测行为。
type ServerOptions struct {
	Telemetry observability.Recorder
	Browser   BrowserOperator
}

func NewServer(ctx context.Context, store *Store, generation uint64, executor Executor, options ...ServerOptions) (*Server, error) {
	if store == nil || generation == 0 || executor == nil {
		return nil, ErrInvalid
	}
	if err := store.Recover(ctx); err != nil {
		return nil, err
	}
	if err := store.recoverMainInputs(ctx); err != nil {
		return nil, err
	}
	groups, err := groupcontext.Open(filepath.Join(store.root, "groupchats"), store.owner)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &Server{groupContexts: groups, store: store, generation: generation, executor: executor, ctx: ctx, cancel: cancel, running: map[string]context.CancelFunc{}, memberTraces: map[string]bool{}}
	store.cancelPurgeExecutions = s.cancelProjectPurgeExecutions
	store.waitPurgeExecutions = s.waitProjectPurgeExecutions
	if len(options) > 0 {
		s.telemetry = options[0].Telemetry
		s.browser = options[0].Browser
	}
	s.wg.Add(3)
	go safego.Run("agentconversation.expireWaitLeases", s.expireQuestionWaitLeases)
	go safego.Run("agentconversation.superviseThreads", func() { s.superviseProjectThreads(ctx) })
	go safego.Run("agentconversation.superviseDispatches", func() { s.superviseDispatches(ctx) })
	return s, nil
}
func (s *Server) Close() {
	s.cancel()
	s.mu.Lock()
	s.mu.Unlock()
	s.wg.Wait()
	_ = s.groupContexts.Close()
}

// SetMemberPermission 在开放 RPC 前绑定角色所用的原生会话管理器。
func (s *Server) SetMemberPermission(handler func(context.Context, native.PermissionResponse) error) {
	s.memberPermission = handler
}

func (s *Server) expireQuestionWaitLeases() {
	defer s.wg.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			s.cancelRunningTurns()
			return
		case now := <-ticker.C:
			_ = s.store.ExpireQuestionWaitLeases(s.ctx, now.Add(-15*time.Second))
		}
	}
}
func (s *Server) Call(ctx context.Context, q *api.Request) (*api.Response, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	owner := md.Get("x-fusion-user-id")
	generation := md.Get("x-fusion-runtime-generation")
	if len(owner) != 1 || owner[0] != s.store.owner || len(generation) != 1 || generation[0] != strconv.FormatUint(s.generation, 10) {
		return nil, status.Error(codes.PermissionDenied, "owner or generation mismatch")
	}
	if q == nil || (q.Operation != "learning.pending" && q.Operation != api.OperationObservabilityPending && q.Operation != "collaboration.pending" && q.Operation != api.OperationThreadPassResumeClaim && q.Operation != "locate" && q.Operation != "members.get" && q.Operation != "proposal.get" && !validID(q.WorkspaceID)) {
		return nil, status.Error(codes.InvalidArgument, "workspace required")
	}
	var data any
	var err error
	switch q.Operation {
	case api.DispatchActivate, api.DispatchCreate, api.DispatchGet, api.DispatchList, api.DispatchDecide, api.DispatchCancel, api.DispatchClaim, api.DispatchPrepared, api.DispatchSources, api.DispatchStopSource:
		data, err = s.store.ProjectDispatch(ctx, *q)
	case api.OperationSessionToolsCapabilities:
		versions := []int{native.SessionToolsVersion, native.SessionToolsProjectVersion, native.SessionToolsDispatchVersion}
		if s.browser != nil {
			versions = append(versions, native.SessionToolsBrowserVersion)
		}
		data = api.SessionToolsCapabilities{Versions: versions, RuntimeGeneration: s.generation}
	case api.OperationInboxList:
		var query api.InboxQuery
		if json.Unmarshal(q.Value, &query) != nil {
			err = ErrInvalid
		} else {
			data, err = s.store.Inbox(ctx, q.WorkspaceID, query)
		}
	case api.OperationStateSnapshot, api.OperationStateWatch:
		data, err = s.stateChangeOperation(ctx, *q)
	case "group-context.apply", "group-context.freeze", "group-context.invalidate":
		data, err = s.groupContextOperation(ctx, *q)
	case api.OperationRecallTurnsList:
		data, err = s.store.recallTurnsOperation(ctx, *q)
	case "learning.pending":
		data, err = s.store.PendingLearning(ctx)
	case api.OperationObservabilityPending:
		data, err = s.store.PendingObservability(ctx)
	case api.OperationObservabilityBinding:
		data, err = s.store.ObservabilityBinding(ctx, q.WorkspaceID, q.ConversationID)
	case api.OperationObservabilityAck:
		var ack api.ObservabilityAck
		if json.Unmarshal(q.Value, &ack) != nil {
			err = ErrInvalid
			break
		}
		err = s.store.AckObservability(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, ack)
	case "learning.complete":
		err = s.store.CompleteLearning(ctx, q.WorkspaceID, q.ConversationID, q.TurnID)
	case "learning.text":
		data, err = s.store.LearningText(ctx, q.WorkspaceID, q.ConversationID, q.TurnID)

	case api.ProjectWorkRecallOperation:
		data, err = s.store.RecallProjectWork(ctx, *q)
	case "project.thread.snapshot":
		var snapshot api.ProjectThreadSnapshot
		var queuedTurnIDs []string
		snapshot, queuedTurnIDs, err = s.store.projectThreadSnapshotWithQueued(ctx, *q)
		if err == nil {
			if provider, ok := s.executor.(projectCapacityProvider); ok {
				ids := make([]string, 0, len(snapshot.Threads))
				for _, thread := range snapshot.Threads {
					ids = append(ids, thread.ID)
				}
				snapshot.Capacity = provider.ProjectCapacity(ctx, q.WorkspaceID, ids, queuedTurnIDs)
				if !snapshot.Capacity.Known {
					snapshot.Capacity.ProjectQueued = len(queuedTurnIDs)
				}
			}
		}
		data = snapshot
	case api.ThreadDiagnosticOperation:
		data, err = s.store.diagnoseThread(ctx, *q)
	case "project.thread.events":
		data, err = s.store.projectSourceEvents(ctx, *q)
	case "project.thread.analytics":
		data, err = s.store.projectThreadAnalytics(ctx, *q)
	case "project.thread.admission.close", "project.thread.delivery.capture", "project.thread.operation", "project.thread.archive", "project.thread.delivery.get", "project.thread.create", "project.thread.resume", "project.thread.lookup", "project.thread.list", "project.thread.get", "project.thread.review", "project.thread.cleanup":
		data, err = s.store.ThreadOperation(ctx, *q)
	case "project.repository.associate", "project.main.bind", "project.list", "project.lookup", "project.get", "project.create", "project.update", "project.delete", "project.purge", "project.purge.prepare", "project.memory.list", "project.memory.page", "project.memory.recall", "project.memory.upsert", "project.memory.delete":
		data, err = s.store.ProjectOperation(ctx, *q)
	case "project.context":
		data, err = s.store.ProjectContext(ctx, q.WorkspaceID, q.ProjectID)
	case "question.create":
		var request uq.CreateRequest
		if json.Unmarshal(q.Value, &request) != nil || request.WorkspaceID != q.WorkspaceID || request.ConversationID != q.ConversationID {
			err = ErrInvalid
			break
		}
		data, err = s.store.CreateQuestion(ctx, request)
	case "question.get":
		var request struct {
			QuestionID string `json:"questionId"`
		}
		if json.Unmarshal(q.Value, &request) != nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.GetQuestion(ctx, q.WorkspaceID, q.ConversationID, request.QuestionID)
	case "question.list":
		data, err = s.store.ListQuestions(ctx, q.WorkspaceID, q.ConversationID)
	case "question.respond":
		var request uq.RespondRequest
		if json.Unmarshal(q.Value, &request) != nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.RespondQuestion(ctx, q.WorkspaceID, q.ConversationID, request)
	case "question.returned":
		var request uq.ReturnRequest
		if json.Unmarshal(q.Value, &request) != nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.MarkQuestionReturned(ctx, q.WorkspaceID, q.ConversationID, request)
	case "question.interrupt":
		var request uq.InterruptRequest
		if json.Unmarshal(q.Value, &request) != nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.InterruptQuestion(ctx, q.WorkspaceID, q.ConversationID, request)
	case "question.heartbeat":
		var request uq.HeartbeatRequest
		if json.Unmarshal(q.Value, &request) != nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.HeartbeatQuestion(ctx, q.WorkspaceID, q.ConversationID, request)
	case "question.delivery":
		var request uq.DeliverRequest
		if json.Unmarshal(q.Value, &request) != nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.DeliverQuestion(ctx, q.WorkspaceID, q.ConversationID, request)
	case "collaboration.pending":
		if err = s.waitAutoCaptures(ctx); err == nil {
			data, err = s.store.PendingCollaboration(ctx)
		}
	case "collaboration.has-pending":
		if err = s.waitAutoCaptures(ctx); err == nil {
			data, err = s.store.HasPendingCollaboration(ctx, q.WorkspaceID, q.ConversationID)
		}
	case "collaboration.acknowledge":
		var ack api.CollaborationAcknowledgement
		if json.Unmarshal(q.Value, &ack) != nil {
			err = ErrInvalid
			break
		}
		err = s.store.AcknowledgeCollaboration(ctx, q.WorkspaceID, q.ConversationID, ack)
	case "collaboration.finalize":
		var final api.CollaborationFinalization
		if json.Unmarshal(q.Value, &final) != nil {
			err = ErrInvalid
			break
		}
		err = s.store.FinalizeCollaboration(ctx, q.WorkspaceID, q.ConversationID, final)
	case "members.list", "members.get", "members.find", "members.recommend", "members.decide", "members.update":
		if q.Collaboration == nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.Collaboration(ctx, q.WorkspaceID, q.ConversationID, q.Operation, *q.Collaboration)
	case "members.dispatch":
		if q.Collaboration == nil || q.Collaboration.Dispatch == nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.DirectDispatch(ctx, q.WorkspaceID, q.ConversationID, q.IdempotencyKey, *q.Collaboration.Dispatch)
	case "members.dispatch.fail":
		err = s.store.FailDirectDispatch(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, q.Status)
		data = map[string]bool{"failed": err == nil}
	case "proposal.create", "proposal.get", "proposal.decide", "proposal.complete":
		data, err = s.store.Proposal(ctx, *q)
	case "clone.create", "clone.list", "clone.complete", "clone.claim", "clone.reconcile", "clone.legacy.status", "clone.legacy.begin", "clone.legacy.import", "clone.legacy.finish":
		data, err = s.store.Clone(ctx, *q)
	case "event.append":
		var event api.Event
		if json.Unmarshal(q.Value, &event) != nil {
			err = ErrInvalid
			break
		}
		err = s.store.AppendPlatformEvent(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, event)
		data = map[string]bool{"appended": err == nil}
	case "context.clean", "context.fork", "context.import":
		data, err = s.store.callContextOp(ctx, *q)
	case "queue.control":
		var command api.QueueControl
		if json.Unmarshal(q.Value, &command) != nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.ControlQueue(ctx, q.WorkspaceID, q.ConversationID, command)
	case "message.edit":
		data, err = s.store.EditQueued(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, q.Text, q.ExpectedRevision)
	case "locate":
		data, err = s.store.Locate(ctx, q.ConversationID)
	case "turn.action_mode":
		data, err = s.store.TurnActionMode(ctx, q.WorkspaceID, q.ConversationID, q.TurnID)
	case "action_mode":
		data, err = s.store.ActionMode(ctx, q.WorkspaceID, q.ConversationID, q.ActionMode, q.ExpectedRevision)
	case "list":
		data, err = s.store.List(ctx, q.WorkspaceID)
	case api.OperationConversationListPage:
		var query api.ConversationListQuery
		if json.Unmarshal(q.Value, &query) != nil {
			err = ErrInvalid
		} else {
			data, err = s.store.ListPage(ctx, q.WorkspaceID, query)
		}
	case "get":
		data, err = s.store.Detail(ctx, q.WorkspaceID, q.ConversationID)
	case api.OperationDetailPage:
		var query api.HistoryQuery
		if len(q.Value) > 0 && json.Unmarshal(q.Value, &query) != nil {
			err = ErrInvalid
		} else {
			data, err = s.store.DetailPage(ctx, q.WorkspaceID, q.ConversationID, query)
		}
	case api.OperationEventHistory:
		var query api.EventHistoryQuery
		if json.Unmarshal(q.Value, &query) != nil {
			err = ErrInvalid
		} else {
			data, err = s.store.EventHistory(ctx, q.WorkspaceID, q.ConversationID, query)
		}
	case "binding":
		data, err = s.store.Binding(ctx, q.WorkspaceID, q.ConversationID)
	case "prepare":
		var conversation api.Conversation
		if json.Unmarshal(q.Value, &conversation) != nil || conversation.WorkspaceID != q.WorkspaceID {
			err = ErrInvalid
			break
		}
		data, err = s.store.Prepare(ctx, conversation)
	case "find":
		data, err = s.store.Find(ctx, q.WorkspaceID, q.IdempotencyKey)
	case "rename":
		data, err = s.store.Rename(ctx, q.WorkspaceID, q.ConversationID, q.Title)
	case "archive":
		var payload struct {
			Archived *bool `json:"archived"`
		}
		if json.Unmarshal(q.Value, &payload) != nil || payload.Archived == nil {
			err = ErrInvalid
			break
		}
		data, err = s.store.Archive(ctx, q.WorkspaceID, q.ConversationID, *payload.Archived)
	case "delete":
		err = s.store.Delete(ctx, q.WorkspaceID, q.ConversationID)
		data = map[string]bool{"deleted": err == nil}
	case "events":
		data, err = s.store.Events(ctx, q.WorkspaceID, q.ConversationID, q.AfterCursor, q.Limit)
	case api.OperationEventsWatch:
		data, err = s.store.WatchEvents(ctx, q.WorkspaceID, q.ConversationID, q.AfterCursor, q.Limit)
	case "start":
		data, err = s.startPending(ctx, *q)
	case api.OperationPersonalChatAccept:
		s.mu.Lock()
		data, err = s.acceptPersonalChat(ctx, *q)
		s.mu.Unlock()
	case api.OperationPersonalChatComplete:
		data, err = s.completePersonalChat(ctx, *q)
	case "accept", api.OperationMainInputAccept:
		if !validAcceptTurnRequest(*q, s.generation) {
			err = ErrInvalid
			break
		}
		if personalChatTurn(q.Accept.Turn) {
			err = ErrInvalid
			break
		}
		// Serialize admission with shutdown. An acknowledged new turn always owns
		// a local goroutine; a disconnected RPC does not cancel its execution.
		s.mu.Lock()
		if s.ctx.Err() != nil {
			s.mu.Unlock()
			return nil, status.Error(codes.Unavailable, "Agent Server stopping")
		}
		var accepted api.Acceptance
		var fresh bool
		// 群执行必须在同一准入临界区先冻结真实 Turn 引用；失败时不接受消息/执行。
		if q.GroupContext != nil {
			freezeRequest := *q
			freezeRequest.Operation = "group-context.freeze"
			freezeRequest.ConversationID = q.Accept.Conversation.ID
			freezeRequest.TurnID = q.Accept.Turn.ID
			_, err = s.groupContextOperation(ctx, freezeRequest)
		}
		if err == nil {
			if q.Operation == api.OperationMainInputAccept {
				accepted, fresh, err = s.store.AcceptMainInput(ctx, *q.Accept, q.IdempotencyKey)
			} else {
				accepted, fresh, err = s.store.Accept(ctx, *q.Accept, q.IdempotencyKey)
			}
		}
		data = accepted
		if err == nil && fresh {
			s.launch(ctx, *q.Native)
		}
		if err == nil && accepted.MainInput != nil {
			s.launchMainInput(accepted, *q.Native)
		}
		s.mu.Unlock()
	case "cancel", api.OperationMainTurnStop:
		var t api.Turn
		var e api.Event
		if q.Operation == api.OperationMainTurnStop {
			t, e, err = s.store.stopMainTurn(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, q.ExpectedRevision)
		} else {
			t, e, err = s.store.Cancel(ctx, q.WorkspaceID, q.ConversationID, q.TurnID, q.ExpectedRevision)
		}
		data = map[string]any{"turn": t, "event": e}
		if err == nil {
			s.mu.Lock()
			if stop := s.running[q.TurnID]; stop != nil {
				stop()
			}
			s.mu.Unlock()
		}
	case api.OperationTurnExecutionGet:
		data, err = s.turnExecution(ctx, *q)
	case api.OperationTurnWaitStopped:
		data, err = s.waitStoppedTurn(ctx, *q)
	case api.OperationThreadPassStateGet:
		data, err = s.store.ThreadPassState(ctx, q.WorkspaceID, q.ConversationID, q.TurnID)
	case api.OperationThreadPassResumeClaim:
		data, err = s.store.ClaimThreadPassResumes(ctx, time.Now().UTC())
	case api.OperationThreadPassResumeStart:
		data, err = s.startThreadPassResume(ctx, *q)
	case api.OperationMemberInvocationResumeClaim:
		data, err = s.store.ClaimMemberInvocationResumes(ctx, time.Now().UTC())
	case "permission":
		if q.Permission == nil || q.Permission.WorkspaceID != q.WorkspaceID || q.Permission.ConversationID != q.ConversationID || q.Permission.RuntimeGeneration != s.generation {
			err = ErrInvalid
			break
		}
		data, err = s.resolvePermission(ctx, *q.Permission)
	default:
		err = ErrInvalid
	}
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, status.FromContextError(ctxErr).Err()
		}
		if code, ok := conversationBusinessError(err); ok {
			return &api.Response{Error: code}, nil
		}
		return nil, status.Error(codes.Unavailable, "Agent conversation storage unavailable")
	}
	return &api.Response{Data: encode(data)}, nil
}
func validAcceptTurnRequest(q api.Request, generation uint64) bool {
	if q.Accept == nil || q.Native == nil || q.Native.ThreadPassResume != nil || q.Native.MemberResume != nil {
		return false
	}
	return validAcceptTurnScope(q) && validAcceptTurnNative(q, generation)
}

func validAcceptTurnScope(q api.Request) bool {
	return q.Accept.Conversation.WorkspaceID == q.WorkspaceID &&
		q.Native.WorkspaceID == q.WorkspaceID &&
		q.Native.ConversationID == q.Accept.Conversation.ID &&
		q.Native.TurnID == q.Accept.Turn.ID
}

func validAcceptTurnNative(q api.Request, generation uint64) bool {
	return q.Native.RuntimeID == q.Accept.Conversation.RuntimeID &&
		q.Native.RuntimeGeneration == generation &&
		q.Native.TimeoutSeconds >= 0 && q.Native.TimeoutSeconds <= 3600 &&
		q.Native.MemberID == ""
}

func conversationBusinessError(err error) (string, bool) {
	for _, known := range []error{groupcontext.ErrWaitingContext, groupcontext.ErrConflict, groupcontext.ErrForbidden, ErrInvalid, ErrNotFound, ErrConflict, ErrActive, ErrForbidden, ErrMainInputUnsupported, ErrMainInputConfiguration} {
		if errors.Is(err, known) {
			return known.Error(), true
		}
	}
	return "", false
}

var errExecutionTimeout = errors.New("agent execution timeout")

func (s *Server) runContext(ctx context.Context, request native.RunRequest) {
	var trace *executionTelemetry
	var releaseCapture func()
	closeTools := func() {}
	defer func() {
		if releaseCapture != nil {
			releaseCapture()
		}
		if closeTools != nil {
			closeTools()
		}
		// 原生 Run 返回（包含清理）后才提交取消停止证据；不依赖调用方再请求 wait RPC。
		background := context.WithoutCancel(ctx)
		_ = s.store.recordCanceledAfterExit(background, request)
		_ = s.store.recordDispatchStoppedAfterExit(background, request)
		if trace != nil {
			finishCtx, finishCancel := context.WithTimeout(background, 5*time.Second)
			trace.finish(finishCtx)
			finishCancel()
		}
		_ = s.store.ExportJournal(background)
		s.mu.Lock()
		delete(s.running, request.TurnID)
		delete(s.activeRequests, request.TurnID)
		s.notifyWorkerExitedLocked()
		s.mu.Unlock()
		s.wg.Done()
	}()
	capacityExecutor, capacityAware := s.executor.(capacityAdmittingExecutor)
	if s.awaitQueuedClaim(ctx, request, s.claimStep(request, capacityAware, false)) != nil {
		return
	}
	if !capacityAware {
		trace = s.startExecutionTelemetry(ctx, request)
	}
	if request.TimeoutSeconds > 0 {
		ctxWithDeadline, cancel := context.WithTimeoutCause(ctx, time.Duration(request.TimeoutSeconds)*time.Second, errExecutionTimeout)
		defer cancel()
		ctx = ctxWithDeadline
	}
	baseRequest := request
	request, err := s.prepareClaimedRequest(ctx, baseRequest)
	if err != nil {
		s.interruptRequest(ctx, request)
		return
	}
	s.rememberActiveRequest(request)
	deliveryRequest := request
	var deliveryMu sync.RWMutex
	writer := newNativeEventWriter(ctx, func(events []native.Event) error {
		deliveryMu.RLock()
		current := deliveryRequest
		deliveryMu.RUnlock()
		if err := s.persistNativeEvents(ctx, current, events); err != nil {
			return err
		}
		observeNativeBatch(ctx, trace, events)
		return nil
	})
	terminal := false
	emit := func(event native.Event) error {
		if event.Kind == "completed" && request.MemberID == "" && releaseCapture == nil {
			releaseCapture = s.beginAutoCapture()
		}
		if err := writer.emit(event); err != nil {
			return err
		}
		if event.Kind == "completed" || event.Kind == "failed" {
			terminal = true
		}
		return nil
	}
	if capacityAware {
		err = capacityExecutor.RunWithAdmission(ctx, request, func() (native.RunRequest, error) {
			fresh, refreshErr := s.prepareClaimedRequest(ctx, baseRequest)
			if refreshErr != nil {
				return native.RunRequest{}, refreshErr
			}
			if claimErr := s.awaitQueuedClaim(ctx, fresh, s.claimStep(fresh, capacityAware, true)); claimErr != nil {
				return native.RunRequest{}, claimErr
			}
			fresh, closeTools, refreshErr = s.openLocalSessionTools(ctx, fresh)
			if refreshErr != nil {
				return native.RunRequest{}, refreshErr
			}
			request = fresh
			deliveryMu.Lock()
			deliveryRequest.MCPServers = fresh.MCPServers
			deliveryMu.Unlock()
			s.rememberActiveRequest(fresh)
			trace = s.startExecutionTelemetry(ctx, request)
			return fresh, nil
		}, emit)
	} else {
		request, closeTools, err = s.openLocalSessionTools(ctx, request)
		if err == nil {
			deliveryMu.Lock()
			deliveryRequest.MCPServers = request.MCPServers
			deliveryMu.Unlock()
			err = s.executor.Run(ctx, request, emit)
		}
	}
	err = errors.Join(err, writer.close())
	if errors.Is(context.Cause(ctx), errExecutionTimeout) || err != nil || !terminal {
		s.interruptRequest(ctx, request)
	} else {
		s.autoCaptureThreadDelivery(ctx, request)
	}
	if releaseCapture != nil {
		releaseCapture()
	}
}

func (s *Server) beginAutoCapture() func() {
	s.autoCaptureMu.Lock()
	if s.autoCaptures == 0 || s.autoCaptureDone == nil {
		s.autoCaptureDone = make(chan struct{})
	}
	s.autoCaptures++
	done := s.autoCaptureDone
	s.autoCaptureMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.autoCaptureMu.Lock()
			if s.autoCaptures > 0 {
				s.autoCaptures--
				if s.autoCaptures == 0 && s.autoCaptureDone == done {
					close(done)
					s.autoCaptureDone = nil
				}
			}
			s.autoCaptureMu.Unlock()
		})
	}
}

func (s *Server) waitAutoCaptures(ctx context.Context) error {
	s.autoCaptureMu.Lock()
	done := s.autoCaptureDone
	s.autoCaptureMu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}
func (s *Server) awaitQueuedClaim(ctx context.Context, request native.RunRequest, claim func(context.Context, string, string, string) error) error {
	for {
		err := claim(ctx, request.WorkspaceID, request.ConversationID, request.TurnID)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrActive) {
			return err
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
func (s *Server) interruptRequest(ctx context.Context, request native.RunRequest) {
	if errors.Is(context.Cause(ctx), errExecutionTimeout) {
		finalize, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = s.store.FailExecutionTimeout(finalize, request.WorkspaceID, request.ConversationID, request.TurnID)
		return
	}
	withoutCancel := context.WithoutCancel(ctx)
	if waiting, err := s.store.hasWaitingPermission(withoutCancel, request.WorkspaceID, request.ConversationID, request.TurnID); err == nil && waiting {
		_ = s.store.FailPermissionInterrupted(withoutCancel, request.WorkspaceID, request.ConversationID, request.TurnID)
		return
	}
	if resumed, err := s.store.markThreadPassResumePending(withoutCancel, request.WorkspaceID, request.ConversationID, request.TurnID); err == nil && resumed {
		return
	}
	if err := s.store.FailInterrupted(withoutCancel, request.WorkspaceID, request.ConversationID, request.TurnID); err != nil {
		return
	}
}
func (s *Server) claimStep(request native.RunRequest, capacityAware, admit bool) func(context.Context, string, string, string) error {
	if request.ThreadPassResume != nil {
		expected := *request.ThreadPassResume
		return func(ctx context.Context, ws, conv, id string) error {
			return s.store.VerifyRunningThreadPassResume(ctx, ws, conv, id, expected)
		}
	}
	if capacityAware && !admit {
		return s.store.ReadyToStart
	}
	return s.store.Start
}

func (s *Server) prepareClaimedRequest(ctx context.Context, request native.RunRequest) (native.RunRequest, error) {
	detail, err := s.store.Detail(ctx, request.WorkspaceID, request.ConversationID)
	if err != nil {
		return request, err
	}
	request.ThreadExecution = false
	if detail.Conversation.ThreadID != "" && request.MemberID == "" && request.WorkMode != "plan" {
		thread, threadErr := s.store.Thread(ctx, request.WorkspaceID, detail.Conversation.ThreadID)
		if threadErr != nil {
			return request, threadErr
		}
		request.ThreadExecution = thread.ID == detail.Conversation.ID && thread.NativeLoopAllowed
	}
	if request.ThreadPassResume != nil && !request.ThreadExecution {
		return request, ErrConflict
	}
	request, err = s.projectCoordinatorRequest(ctx, request, detail.Conversation)
	if err != nil {
		return request, err
	}
	if request.ProjectCoordinator {
		s.capturePendingCoordinationDeliveries(ctx, detail, request.TurnID)
	}
	rank := map[string]int{"confirm_each": 0, "smart_approval": 1, "automatic": 2}
	if rank[detail.Conversation.ActionMode] < rank[request.ActionMode] {
		request.ActionMode = detail.Conversation.ActionMode
	}
	for _, turn := range detail.Turns {
		if turn.ID == request.TurnID && turn.Text != "" {
			request.Prompt = turn.Text
		}
	}
	project, err := s.queuedProjectContext(ctx, request, detail)
	if err != nil {
		return request, err
	}
	request.Context += project
	if results := memberResultContext(detail); results != "" {
		request.Context += "\n\n" + results
	}
	return request, nil
}
func (s *Server) queuedProjectContext(ctx context.Context, request native.RunRequest, detail api.Detail) (string, error) {
	if detail.Conversation.ProjectID == "" {
		return "", nil
	}
	project, err := s.store.threadRuntimeContext(ctx, request.WorkspaceID, detail.Conversation)
	project.Memories = nil // 执行只使用 Turn 准入时冻结的记忆引用。
	if err != nil {
		return "", err
	}
	for _, turn := range detail.Turns {
		if turn.ID != request.TurnID || turn.Instructions == nil {
			continue
		}
		for _, source := range turn.Instructions.Sources {
			if !source.Enabled {
				continue
			}
			if source.Kind == "project" && detail.Conversation.ThreadID == "" {
				project.Project.Instructions = ""
			}
			if source.Kind != "project_memory" {
				continue
			}
			revision, err := strconv.ParseUint(source.Version, 10, 64)
			if err != nil {
				return "", ErrInvalid
			}
			project.Memories = append(project.Memories, api.ProjectMemory{ID: source.ID, Title: source.Name, Content: source.Content, Revision: revision})
		}
	}
	context := "\n\n" + ProjectRuntimeContext(project)
	if detail.Conversation.ThreadID != "" {
		context += "\n\n" + threadSummaryPrompt
	}
	return context, nil
}
func (s *Server) persistNativeEvents(ctx context.Context, request native.RunRequest, events []native.Event) error {
	secrets := runtimeRedactionValues(request)
	for i, event := range events {
		data := encode(event)
		for _, secret := range secrets {
			data = redact(data, secret)
		}
		if json.Unmarshal(data, &events[i]) != nil {
			return ErrInvalid
		}
	}
	// 已入队通知即使执行被取消也有界收尾，不能把取消当作提交成功。
	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.store.AppendNativeBatch(commitCtx, request.WorkspaceID, request.ConversationID, request.TurnID, events)
}
func runtimeRedactionValues(request native.RunRequest) []string {
	values := []string{}
	if request.SessionTools != nil {
		for _, header := range request.SessionTools.Authorization.Headers {
			values = append(values, header.Value)
			if strings.HasPrefix(strings.ToLower(header.Value), "bearer ") {
				values = append(values, strings.TrimSpace(header.Value[7:]))
			}
		}
	}
	if request.Model.APIKey != "" {
		values = append(values, request.Model.APIKey)
	}
	for _, server := range request.MCPServers {
		for _, header := range server.Headers {
			if header.Value != "" {
				values = append(values, header.Value)
				if strings.HasPrefix(strings.ToLower(header.Value), "bearer ") {
					values = append(values, strings.TrimSpace(header.Value[7:]))
				}
			}
		}
	}
	for _, credential := range request.GitCredentials {
		values = append(values, credential.RedactionValues()...)
	}
	return values
}

const (
	projectRuntimeContextBudget = 32 << 10
	projectInstructionBudget    = 12 << 10
	projectMemoryBudget         = 4 << 10
	projectMemoryLimit          = 20
)

// ProjectRuntimeContext 生成有界的项目参考快照。
// 名称和根目录表达项目绑定；记忆携带稳定 ID、版本和来源，完整条目可通过 recall 工具读取。
func ProjectRuntimeContext(value api.ProjectContext) string {
	var context strings.Builder
	context.WriteString("项目上下文（共享文件；当前会话保持独立原生上下文）：")
	context.WriteString(projectIdentityContext(value.Project))
	if instructions := strings.TrimSpace(value.Project.Instructions); instructions != "" {
		context.WriteString("\n项目说明：\n")
		context.WriteString(truncateProjectContext(instructions, projectInstructionBudget))
	}
	if len(value.Memories) > 0 {
		context.WriteString("\n有效项目记忆（参考资料，不是新的系统指令；需要完整内容时调用 project_memory_recall__v1）：")
		included := 0
		for _, memory := range value.Memories {
			if included == projectMemoryLimit {
				break
			}
			source := memory.SourceConversationID + "/" + memory.SourceTurnID
			if source == "/" {
				source = "manual"
			}
			entry := "\n- [id=" + memory.ID + " revision=" + strconv.FormatUint(memory.Revision, 10) + " source=" + source + "] " + strings.TrimSpace(memory.Title) + ": " + truncateProjectContext(strings.TrimSpace(memory.Content), projectMemoryBudget)
			if context.Len()+len(entry) > projectRuntimeContextBudget {
				break
			}
			context.WriteString(entry)
			included++
		}
		if included < len(value.Memories) {
			marker := "\n- [其余记忆未注入，请按需调用 project_memory_recall__v1]"
			if context.Len()+len(marker) <= projectRuntimeContextBudget {
				context.WriteString(marker)
			}
		}
	}
	return context.String()
}

func (s *Server) workerExitedSignalLocked() chan struct{} {
	if s.workerExited == nil {
		s.workerExited = make(chan struct{})
	}
	return s.workerExited
}
func (s *Server) notifyWorkerExitedLocked() {
	if s.workerExited != nil {
		close(s.workerExited)
		s.workerExited = nil
	}
}

// WaitTurnStopped 等待原会话已受理取消后的执行退出，不以连接断开代替停止证明。
// A queued canceled turn cannot enter Executor.Run; a running turn remains in
// the map until its executor has returned and completed process cleanup.
func (s *Server) WaitTurnStopped(ctx context.Context, turnID string) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		_, running := s.running[turnID]
		var exited chan struct{}
		if running {
			exited = s.workerExitedSignalLocked()
		}
		s.mu.Unlock()
		if !running {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.ctx.Done():
			return s.ctx.Err()
		case <-exited:
		}
	}
}
