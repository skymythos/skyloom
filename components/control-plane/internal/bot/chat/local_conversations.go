package workspaceagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	userquestionv1 "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrAgentServerUnavailable = errors.New("AgentBot development server unavailable")

type LocalConversationTransport interface {
	CallAgentConversation(context.Context, string, api.Request) (api.Response, error)
}

func (r *LocalConversationRepository) ListUserQuestions(ctx context.Context, user, workspaceID, conversationID string) ([]userquestionv1.Question, error) {
	if r.usePGAuthority() {
		return []userquestionv1.Question{}, nil
	}
	var out []userquestionv1.Question
	err := r.call(ctx, user, api.Request{Operation: "question.list", WorkspaceID: workspaceID, ConversationID: conversationID}, &out)
	return out, err
}

func (r *LocalConversationRepository) CreateUserQuestion(ctx context.Context, user string, request userquestionv1.CreateRequest) (userquestionv1.Question, error) {
	return r.mutateUserQuestion(ctx, user, request.WorkspaceID, request.ConversationID, "question.create", request)
}

func (r *LocalConversationRepository) ReturnUserQuestion(ctx context.Context, user, workspaceID, conversationID string, request userquestionv1.ReturnRequest) (userquestionv1.Question, error) {
	return r.mutateUserQuestion(ctx, user, workspaceID, conversationID, "question.returned", request)
}

func (r *LocalConversationRepository) InterruptUserQuestion(ctx context.Context, user, workspaceID, conversationID string, request userquestionv1.InterruptRequest) (userquestionv1.Question, error) {
	return r.mutateUserQuestion(ctx, user, workspaceID, conversationID, "question.interrupt", request)
}

func (r *LocalConversationRepository) HeartbeatUserQuestion(ctx context.Context, user, workspaceID, conversationID string, request userquestionv1.HeartbeatRequest) (userquestionv1.Question, error) {
	return r.mutateUserQuestion(ctx, user, workspaceID, conversationID, "question.heartbeat", request)
}

func (r *LocalConversationRepository) mutateUserQuestion(ctx context.Context, user, workspaceID, conversationID, operation string, request any) (userquestionv1.Question, error) {
	var out userquestionv1.Question
	value, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	err = r.call(ctx, user, api.Request{Operation: operation, WorkspaceID: workspaceID, ConversationID: conversationID, Value: value}, &out)
	return out, err
}

func (r *LocalConversationRepository) GetUserQuestion(ctx context.Context, user, workspaceID, conversationID, questionID string) (userquestionv1.Question, error) {
	var out userquestionv1.Question
	value, err := json.Marshal(struct {
		QuestionID string `json:"questionId"`
	}{QuestionID: questionID})
	if err != nil {
		return out, err
	}
	err = r.call(ctx, user, api.Request{Operation: "question.get", WorkspaceID: workspaceID, ConversationID: conversationID, Value: value}, &out)
	return out, err
}

func (r *LocalConversationRepository) RespondUserQuestion(ctx context.Context, user, workspaceID, conversationID string, request userquestionv1.RespondRequest) (userquestionv1.Question, error) {
	var out userquestionv1.Question
	value, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	err = r.call(ctx, user, api.Request{Operation: "question.respond", WorkspaceID: workspaceID, ConversationID: conversationID, Value: value}, &out)
	return out, err
}

func (r *LocalConversationRepository) DeliverUserQuestion(ctx context.Context, user, workspaceID, conversationID string, request userquestionv1.DeliverRequest) (userquestionv1.Question, error) {
	var out userquestionv1.Question
	value, err := json.Marshal(request)
	if err != nil {
		return out, err
	}
	err = r.call(ctx, user, api.Request{Operation: "question.delivery", WorkspaceID: workspaceID, ConversationID: conversationID, Value: value}, &out)
	return out, err
}

type LocalConversationRepository struct {
	personalChat  *personalChat
	cloneDispatch func(repositoryCloneRecord)
	*PostgresRepository
	transport         LocalConversationTransport
	prepare           func(context.Context, AcceptRequest) (native.RunRequest, error)
	threadWork        ThreadWorkAdmission
	pgAuthority       conversationpg.Store
	pgPool            *pgxpool.Pool
	pgHubOnce         sync.Once
	pgHub             *pgEventHub
	cloudExecutor     CloudTurnExecutor
	pgAuthorityLookup func(string) (string, bool)
	cloudActive       sync.Map
	// IMOrigins 返回已经在同一 Runner 会话上执行过的 IM 会话。为空表示不标注来源。
	IMOrigins func(context.Context, string, string) (map[string]struct{}, error)
	// GroupExecutions 返回群执行容器身份；普通个人会话列表不将其重复列为聊天入口。
	GroupExecutions func(context.Context, string, string) (map[string]struct{}, error)
}

// LocalConversationRepositoryConfig 将远端调用和执行准备固定在构造期。
type LocalConversationRepositoryConfig struct {
	Repository        *PostgresRepository
	Transport         LocalConversationTransport
	Prepare           func(context.Context, AcceptRequest) (native.RunRequest, error)
	PGAuthority       conversationpg.Store
	PGPool            *pgxpool.Pool
	CloudExecutor     CloudTurnExecutor
	PGAuthorityLookup func(string) (string, bool)
}

// NewLocalConversationRepository 返回可立即接受本地 Turn 的仓储。
// 缺少存储、传输或准备能力时返回 ErrInvalid，避免启动后再回填 Worker 方法。
func NewLocalConversationRepository(config LocalConversationRepositoryConfig) (*LocalConversationRepository, error) {
	if config.Repository == nil || config.Transport == nil || config.Prepare == nil {
		return nil, ErrInvalid
	}
	return &LocalConversationRepository{
		PostgresRepository: config.Repository,
		transport:          config.Transport,
		prepare:            config.Prepare,
		pgAuthority:        config.PGAuthority,
		pgPool:             config.PGPool,
		cloudExecutor:      config.CloudExecutor,
		pgAuthorityLookup:  config.PGAuthorityLookup,
	}, nil
}

// Close releases background resources held by the repository, including the shared PG LISTEN hub.
func (r *LocalConversationRepository) Close() error {
	if r != nil && r.pgHub != nil {
		r.pgHub.close()
	}
	return nil
}

func convertLocal(in, out any) error {
	for _, fn := range []func(any, any) (bool, error){
		convertLocalCore,
		convertLocalTurnsAndEvents,
		convertLocalComposite,
		convertLocalSlices,
	} {
		if handled, err := fn(in, out); handled {
			return err
		}
	}
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func mapAssign[S, D any](out any, src S, fn func(S) D) (bool, error) {
	dst, ok := out.(*D)
	if !ok {
		return false, nil
	}
	*dst = fn(src)
	return true, nil
}

func mapAssignErr[S, D any](out any, src S, fn func(S) (D, error)) (bool, error) {
	dst, ok := out.(*D)
	if !ok {
		return false, nil
	}
	v, err := fn(src)
	*dst = v
	return true, err
}

func convertLocalCore(in, out any) (bool, error) {
	switch src := in.(type) {
	case Conversation:
		return mapAssign(out, src, conversationToAPI)
	case api.Conversation:
		return mapAssign(out, src, conversationFromAPI)
	case Message:
		return mapAssignErr(out, src, messageToAPI)
	case api.Message:
		return mapAssignErr(out, src, messageFromAPI)
	default:
		return false, nil
	}
}

func convertLocalTurnsAndEvents(in, out any) (bool, error) {
	switch src := in.(type) {
	case Turn:
		return mapAssignErr(out, src, turnToAPI)
	case api.Turn:
		return mapAssignErr(out, src, turnFromAPI)
	case Event:
		return mapAssign(out, src, eventToAPI)
	case api.Event:
		return mapAssign(out, src, eventFromAPI)
	default:
		return false, nil
	}
}

func convertLocalComposite(in, out any) (bool, error) {
	switch src := in.(type) {
	case AcceptRequest:
		return mapAssignErr(out, src, acceptRequestToAPI)
	case Acceptance:
		return mapAssignErr(out, src, acceptanceToAPI)
	case ConversationDetail:
		return mapAssignErr(out, src, detailToAPI)
	default:
		return false, nil
	}
}

func convertLocalSlices(in, out any) (bool, error) {
	switch src := in.(type) {
	case []api.Conversation:
		return mapAssign(out, src, func(s []api.Conversation) []Conversation { return mapSlice(s, conversationFromAPI) })
	case []Turn:
		return mapAssignErr(out, src, func(s []Turn) ([]api.Turn, error) { return mapSliceErr(s, turnToAPI) })
	case []api.Turn:
		return mapAssignErr(out, src, func(s []api.Turn) ([]Turn, error) { return mapSliceErr(s, turnFromAPI) })
	case []Event:
		return mapAssign(out, src, func(s []Event) []api.Event { return mapSlice(s, eventToAPI) })
	case []api.Event:
		return mapAssign(out, src, func(s []api.Event) []Event { return mapSlice(s, eventFromAPI) })
	default:
		return false, nil
	}
}

func mapSlice[S, D any](src []S, fn func(S) D) []D {
	if src == nil {
		return nil
	}
	dst := make([]D, len(src))
	for i, item := range src {
		dst[i] = fn(item)
	}
	return dst
}

func mapSliceErr[S, D any](src []S, fn func(S) (D, error)) ([]D, error) {
	if src == nil {
		return nil, nil
	}
	out := make([]D, len(src))
	for i, item := range src {
		v, err := fn(item)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

func cloneLocalTimePtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func messageAgentToAPI(in *MessageAgent) *api.MessageAgent {
	if in == nil {
		return nil
	}
	return &api.MessageAgent{
		Kind:         in.Kind,
		AgentAssetID: in.AgentAssetID,
		SessionID:    in.SessionID,
		DisplayName:  in.DisplayName,
	}
}

func messageAgentFromAPI(in *api.MessageAgent) *MessageAgent {
	if in == nil {
		return nil
	}
	return &MessageAgent{
		Kind:         in.Kind,
		AgentAssetID: in.AgentAssetID,
		SessionID:    in.SessionID,
		DisplayName:  in.DisplayName,
	}
}

func messageToAPI(in Message) (api.Message, error) {
	var skillRefs json.RawMessage
	if len(in.SkillReferences) > 0 {
		raw, err := json.Marshal(in.SkillReferences)
		if err != nil {
			return api.Message{}, err
		}
		skillRefs = raw
	}
	return api.Message{
		MessageReference: in.MessageReference,
		InputID:          in.InputID,
		NativeSequence:   in.NativeSequence,
		MainInput:        in.MainInput,
		ThreadReferences: slices.Clone(in.ThreadReferences),
		TurnID:           in.TurnID,
		SkillReferences:  skillRefs,
		ID:               in.ID,
		Ordinal:          in.Ordinal,
		ConversationID:   in.ConversationID,
		Role:             in.Role,
		Text:             in.Text,
		Content:          slices.Clone(in.Content),
		ContentRevision:  in.ContentRevision,
		Action:           in.Action,
		Sender:           messageAgentToAPI(in.Sender),
		Recipient:        messageAgentToAPI(in.Recipient),
		CreatedAt:        in.CreatedAt,
		DeliveredAt:      cloneLocalTimePtr(in.DeliveredAt),
	}, nil
}

func messageFromAPI(in api.Message) (Message, error) {
	var skillRefs []SkillReference
	if len(in.SkillReferences) > 0 && string(in.SkillReferences) != "null" {
		if err := json.Unmarshal(in.SkillReferences, &skillRefs); err != nil {
			return Message{}, err
		}
	}
	return Message{
		MessageReference: in.MessageReference,
		InputID:          in.InputID,
		NativeSequence:   in.NativeSequence,
		MainInput:        in.MainInput,
		ThreadReferences: slices.Clone(in.ThreadReferences),
		TurnID:           in.TurnID,
		SkillReferences:  skillRefs,
		ID:               in.ID,
		Ordinal:          in.Ordinal,
		ConversationID:   in.ConversationID,
		Role:             in.Role,
		Text:             in.Text,
		Content:          slices.Clone(in.Content),
		ContentRevision:  in.ContentRevision,
		Action:           in.Action,
		Sender:           messageAgentFromAPI(in.Sender),
		Recipient:        messageAgentFromAPI(in.Recipient),
		CreatedAt:        in.CreatedAt,
		DeliveredAt:      cloneLocalTimePtr(in.DeliveredAt),
	}, nil
}

func unmarshalOptionalJSON(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func encodeTurnExtras(in Turn) (modelRaw, mcpRaw, designRaw, skillRaw json.RawMessage, err error) {
	if modelRaw, err = json.Marshal(in.Model); err != nil {
		return nil, nil, nil, nil, err
	}
	if in.MCPSelection != nil {
		if mcpRaw, err = json.Marshal(in.MCPSelection); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	if in.DesignSession != nil {
		if designRaw, err = json.Marshal(in.DesignSession); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	if len(in.SkillReferences) > 0 {
		if skillRaw, err = json.Marshal(in.SkillReferences); err != nil {
			return nil, nil, nil, nil, err
		}
	}
	return modelRaw, mcpRaw, designRaw, skillRaw, nil
}

func turnToAPI(in Turn) (api.Turn, error) {
	modelRaw, mcpRaw, designRaw, skillRaw, err := encodeTurnExtras(in)
	if err != nil {
		return api.Turn{}, err
	}
	return api.Turn{
		MainInputStop: in.MainInputStop, ThreadSourceMessageID: in.ThreadSourceMessageID, ThreadSourceTurnID: in.ThreadSourceTurnID,
		MCPSelection: mcpRaw, QueuePriority: in.QueuePriority, Thinking: in.Thinking,
		WorkRootID: in.WorkRootID, CollaborationRootTurnID: in.CollaborationRootTurnID, Instructions: in.Instructions,
		ID: in.ID, ConversationID: in.ConversationID, WorkspaceID: in.WorkspaceID, UserID: in.UserID,
		MessageID: in.MessageID, Text: in.Text, SkillReferences: skillRaw, RetrySourceTurnID: in.RetrySourceTurnID,
		PersonalMemorySnapshotID: in.PersonalMemorySnapshotID, PersonalMemorySnapshotSHA256: in.PersonalMemorySnapshotSHA256,
		RequestSHA256: in.RequestSHA256, Model: modelRaw, DesignSession: designRaw,
		WorkMode: string(in.WorkMode), Status: string(in.Status), Revision: in.Revision,
		NextEventSequence: in.NextEventSequence, CreatedAt: in.CreatedAt, UpdatedAt: in.UpdatedAt,
		CompletedAt: cloneLocalTimePtr(in.CompletedAt), FailureCode: in.FailureCode, FailureMessage: in.FailureMessage,
	}, nil
}

func turnFromAPI(in api.Turn) (Turn, error) {
	out := Turn{
		MainInputStop:                in.MainInputStop,
		ThreadSourceMessageID:        in.ThreadSourceMessageID,
		ThreadSourceTurnID:           in.ThreadSourceTurnID,
		QueuePriority:                in.QueuePriority,
		Thinking:                     in.Thinking,
		WorkRootID:                   in.WorkRootID,
		CollaborationRootTurnID:      in.CollaborationRootTurnID,
		Instructions:                 in.Instructions,
		ID:                           in.ID,
		ConversationID:               in.ConversationID,
		WorkspaceID:                  in.WorkspaceID,
		UserID:                       in.UserID,
		MessageID:                    in.MessageID,
		Text:                         in.Text,
		RetrySourceTurnID:            in.RetrySourceTurnID,
		PersonalMemorySnapshotID:     in.PersonalMemorySnapshotID,
		PersonalMemorySnapshotSHA256: in.PersonalMemorySnapshotSHA256,
		RequestSHA256:                in.RequestSHA256,
		WorkMode:                     WorkMode(in.WorkMode),
		Status:                       TurnStatus(in.Status),
		Revision:                     in.Revision,
		NextEventSequence:            in.NextEventSequence,
		CreatedAt:                    in.CreatedAt,
		UpdatedAt:                    in.UpdatedAt,
		CompletedAt:                  cloneLocalTimePtr(in.CompletedAt),
		FailureCode:                  in.FailureCode,
		FailureMessage:               in.FailureMessage,
	}
	if err := unmarshalOptionalJSON(in.Model, &out.Model); err != nil {
		return Turn{}, err
	}
	if err := unmarshalOptionalJSON(in.MCPSelection, &out.MCPSelection); err != nil {
		return Turn{}, err
	}
	if err := unmarshalOptionalJSON(in.DesignSession, &out.DesignSession); err != nil {
		return Turn{}, err
	}
	if err := unmarshalOptionalJSON(in.SkillReferences, &out.SkillReferences); err != nil {
		return Turn{}, err
	}
	return out, nil
}

func eventToAPI(in Event) api.Event {
	return api.Event{
		Cursor:     in.Cursor,
		TurnID:     in.TurnID,
		Sequence:   in.Sequence,
		Type:       string(in.Type),
		Data:       bytes.Clone(in.Data),
		OccurredAt: in.OccurredAt,
	}
}

func eventFromAPI(in api.Event) Event {
	return Event{
		Cursor:     in.Cursor,
		TurnID:     in.TurnID,
		Sequence:   in.Sequence,
		Type:       EventType(in.Type),
		Data:       bytes.Clone(in.Data),
		OccurredAt: in.OccurredAt,
	}
}

func acceptRequestToAPI(in AcceptRequest) (api.Accept, error) {
	msg, err := messageToAPI(in.Message)
	if err != nil {
		return api.Accept{}, err
	}
	turn, err := turnToAPI(in.Turn)
	if err != nil {
		return api.Accept{}, err
	}
	jobRaw, err := json.Marshal(in.Job)
	if err != nil {
		return api.Accept{}, err
	}
	return api.Accept{
		ActionMode:         string(in.ActionMode),
		Conversation:       conversationToAPI(in.Conversation),
		CreateConversation: in.CreateConversation,
		Message:            msg,
		Turn:               turn,
		Job:                jobRaw,
		InitialEvent:       eventToAPI(in.InitialEvent),
	}, nil
}

func acceptanceToAPI(in Acceptance) (api.Accept, error) {
	msg, err := messageToAPI(in.Message)
	if err != nil {
		return api.Accept{}, err
	}
	turn, err := turnToAPI(in.Turn)
	if err != nil {
		return api.Accept{}, err
	}
	jobRaw, err := json.Marshal(in.Job)
	if err != nil {
		return api.Accept{}, err
	}
	return api.Accept{
		Conversation: conversationToAPI(in.Conversation),
		Message:      msg,
		Turn:         turn,
		Job:          jobRaw,
	}, nil
}

func detailToAPI(in ConversationDetail) (api.Detail, error) {
	msgs, err := mapSliceErr(in.Messages, messageToAPI)
	if err != nil {
		return api.Detail{}, err
	}
	turns, err := mapSliceErr(in.Turns, turnToAPI)
	if err != nil {
		return api.Detail{}, err
	}
	proposals, err := mapSliceErr(in.Proposals, func(p ActionProposal) (json.RawMessage, error) {
		return json.Marshal(p)
	})
	if err != nil {
		return api.Detail{}, err
	}
	return api.Detail{
		History:             in.History,
		HistoryObservations: in.HistoryObservations,
		Queue:               in.Queue,
		Conversation:        conversationToAPI(in.Conversation),
		Messages:            msgs,
		Turns:               turns,
		Events:              mapSlice(in.Events, eventToAPI),
		Proposals:           proposals,
	}, nil
}
func (r *LocalConversationRepository) call(ctx context.Context, user string, q api.Request, out any) error {
	return callLocalConversation(ctx, r.transport, user, q, out)
}

func (r *LocalConversationRepository) Accept(ctx context.Context, q AcceptRequest) (Acceptance, error) {
	if q.Conversation.Type != ConversationTypeAgentSession {
		return r.PostgresRepository.Accept(ctx, q)
	}
	if !q.CreateConversation {
		c, e := r.GetConversationBinding(ctx, q.Conversation.UserID, q.Conversation.ID)
		if e != nil {
			return Acceptance{}, e
		}
		if c.Type != ConversationTypeAgentSession || c.WorkspaceID != q.Conversation.WorkspaceID {
			return Acceptance{}, ErrConflict
		}
		q.Conversation = c
	}
	if q.ActionMode != "" {
		q.Conversation.ActionMode = q.ActionMode
	}
	if q.Turn.Model.Source == PersonalChatModelSource {
		return r.acceptPersonalChat(ctx, q)
	}
	if r.usePGAuthority() {
		return r.acceptPGConversation(ctx, q)
	}
	var a Acceptance
	if r.prepare == nil {
		return a, ErrAgentServerUnavailable
	}
	prepared, err := r.prepare(ctx, q)
	if err != nil {
		return a, err
	}
	r.applyThreadRequestCapabilities(q.Conversation, &prepared)
	var request api.Accept
	if err = convertLocal(q, &request); err != nil {
		return a, err
	}
	request.ThreadSourceTurnID, request.ThreadSourceMessageID = threadSourceTurnID(ctx), threadSourceMessageID(ctx)
	if binding, ok := ctx.Value(dispatchTurnBindingKey{}).(dispatchTurnBinding); ok {
		request.ThreadWorkItemID = binding.workItemID
		request.ThreadOperationRevision = binding.revision
	}
	if claim, ok := ctx.Value(runnerDispatchClaimKey{}).(api.ProjectDispatchClaim); ok {
		request.ProjectDispatch = &claim
	}
	if err = r.prepareUserThreadContinuation(ctx, q, &request); err != nil {
		return a, err
	}
	// A collaboration receipt is generated only by the internal reconciler. It
	// must stay distinguishable from user input in the local transcript, while
	// still creating a normal executable Turn for the main Agent.
	if batchID := collaborationContinuationBatchID(ctx); batchID != "" {
		request.CollaborationBatchID = batchID
		request.Message.Role = "system"
		request.Message.Action = "collaboration_receipt"
	}
	rpc := api.Request{Operation: "accept", WorkspaceID: q.Conversation.WorkspaceID, IdempotencyKey: q.Job.IdempotencyKey, Accept: &request, Native: &prepared}
	if main, _ := ctx.Value(mainInputContextKey{}).(bool); main {
		rpc.Operation, rpc.ConversationID = api.OperationMainInputAccept, q.Conversation.ID
	}
	if group, shared := sharedGroupContext(ctx); shared {
		if group.OwnerID != q.Conversation.UserID || group.WorkspaceID != q.Conversation.WorkspaceID || group.ConversationID != q.Conversation.ID {
			return a, ErrForbidden
		}
		rpc.GroupContext = &api.GroupContextOperation{Binding: group.Binding, GroupChatID: group.Snapshot.GroupChatID, SnapshotID: group.Snapshot.SnapshotID}
	}
	ctx, ticket, err := r.admitThreadWork(ctx, q, request.ThreadSourceTurnID)
	if err != nil {
		return a, err
	}
	err = r.call(ctx, q.Conversation.UserID, rpc, &a)
	return a, errors.Join(err, r.recordThreadWorkAcceptance(ctx, ticket, a, err))
}

// PendingCollaboration returns only receipt batches that the local Runner has
// made stable. The operation is owner-scoped, so it intentionally has no
// WorkspaceID on the request.
func (r *LocalConversationRepository) PendingCollaboration(ctx context.Context, user string) ([]api.CollaborationBatch, error) {
	var batches []api.CollaborationBatch
	if err := r.call(ctx, user, api.Request{Operation: "collaboration.pending"}, &batches); err != nil {
		return nil, err
	}
	return batches, nil
}
func (r *LocalConversationRepository) AcknowledgeCollaboration(ctx context.Context, user, ws, conv string, ack api.CollaborationAcknowledgement) error {
	value, err := json.Marshal(ack)
	if err != nil {
		return err
	}
	return r.call(ctx, user, api.Request{Operation: "collaboration.acknowledge", WorkspaceID: ws, ConversationID: conv, Value: value}, nil)
}

func (r *LocalConversationRepository) FinalizeCollaboration(ctx context.Context, user, ws, conv string, final api.CollaborationFinalization) error {
	value, err := json.Marshal(final)
	if err != nil {
		return err
	}
	return r.call(ctx, user, api.Request{Operation: "collaboration.finalize", WorkspaceID: ws, ConversationID: conv, Value: value}, nil)
}

func (r *LocalConversationRepository) HasPendingCollaboration(ctx context.Context, user, ws, conv string) (bool, error) {
	var pending bool
	err := r.call(ctx, user, api.Request{Operation: "collaboration.has-pending", WorkspaceID: ws, ConversationID: conv}, &pending)
	return pending, err
}
func (r *LocalConversationRepository) FindAcceptance(ctx context.Context, ws, user, key string, kind ConversationType) (Acceptance, error) {
	if !ValidConversationType(kind) {
		return Acceptance{}, ErrInvalid
	}
	if hostedInControlPlane(kind) {
		return r.PostgresRepository.FindAcceptance(ctx, ws, user, key, kind)
	}
	if r.usePGAuthority() {
		return r.findPGAcceptance(ctx, ws, user, key)
	}
	var a Acceptance
	err := r.call(ctx, user, api.Request{Operation: "find", WorkspaceID: ws, IdempotencyKey: key}, &a)

	return a, err
}

func (r *LocalConversationRepository) PrepareConversation(ctx context.Context, conversation Conversation) (Conversation, error) {
	if conversation.Type != ConversationTypeAgentSession {
		return Conversation{}, ErrInvalid
	}
	if r.usePGAuthority() {
		return r.preparePGConversation(ctx, conversation)
	}
	var prepared api.Conversation
	if err := r.call(ctx, conversation.UserID, api.Request{Operation: "prepare", WorkspaceID: conversation.WorkspaceID, Value: encodeConversation(conversation)}, &prepared); err != nil {
		return Conversation{}, err
	}
	var result Conversation
	if err := convertLocal(prepared, &result); err != nil {
		return Conversation{}, err
	}
	return result, nil
}

func encodeConversation(conversation Conversation) json.RawMessage {
	encoded, _ := json.Marshal(conversation)
	return encoded
}
func (r *LocalConversationRepository) ListConversations(ctx context.Context, user, ws string, kind ConversationType) ([]Conversation, error) {
	if hostedInControlPlane(kind) {
		return r.PostgresRepository.ListConversations(ctx, user, ws, kind)
	}
	var out []Conversation
	var err error
	if r.usePGAuthority() {
		out, err = r.listPGConversations(ctx, user, ws)
	} else {
		err = r.call(ctx, user, api.Request{Operation: "list", WorkspaceID: ws}, &out)
	}
	if err != nil {
		return nil, err
	}
	if kind == "" {
		hosted, err := r.PostgresRepository.ListConversations(ctx, user, ws, "")
		if err != nil {
			return nil, err
		}
		for _, conversation := range hosted {
			if hostedInControlPlane(conversation.Type) {
				out = append(out, conversation)
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	}
	if err := r.markIMOrigins(ctx, user, ws, out); err != nil {
		return nil, err
	}
	return out, nil
}

// FilterPersonalConversations 隐藏群执行容器的重复入口；原 ListConversations 保留给经验来源枚举。
func (r *LocalConversationRepository) FilterPersonalConversations(ctx context.Context, owner, workspace string, items []Conversation) ([]Conversation, error) {
	if r.GroupExecutions == nil || len(items) == 0 {
		return items, nil
	}
	groups, err := r.GroupExecutions(ctx, owner, workspace)
	if err != nil {
		return nil, err
	}
	out := make([]Conversation, 0, len(items))
	for _, item := range items {
		if _, group := groups[item.ID]; !group {
			out = append(out, item)
		}
	}
	return out, nil
}

func (r *LocalConversationRepository) GetConversationBinding(ctx context.Context, user, id string) (Conversation, error) {
	if r.usePGAuthority() {
		if conv, err := r.getPGConversationBinding(ctx, user, id); err == nil {
			return conv, nil
		} else if !errors.Is(err, ErrNotFound) {
			return Conversation{}, err
		}
	}
	old, err := r.PostgresRepository.GetConversationBinding(ctx, user, id)
	if err == nil && hostedInControlPlane(old.Type) {
		return old, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		if r.usePGAuthority() && errors.Is(err, ErrInvalid) {
			return Conversation{}, ErrNotFound
		}
		return Conversation{}, err
	}
	if r.usePGAuthority() {
		return Conversation{}, ErrNotFound
	}
	var out Conversation
	err = r.call(ctx, user, api.Request{Operation: "locate", ConversationID: id}, &out)
	return out, err
}
func (r *LocalConversationRepository) GetConversation(ctx context.Context, user, ws, id string) (ConversationDetail, error) {
	binding, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return ConversationDetail{}, err
	}
	if binding.WorkspaceID != ws {
		return ConversationDetail{}, ErrNotFound
	}
	if hostedInControlPlane(binding.Type) {
		return r.PostgresRepository.GetConversation(ctx, user, ws, id)
	}
	var detail ConversationDetail
	if r.usePGAuthority() {
		detail, err = r.getPGConversationDetail(ctx, user, ws, id)
	} else {
		err = r.call(ctx, user, api.Request{Operation: "get", WorkspaceID: ws, ConversationID: id}, &detail)
	}
	if err != nil {
		return ConversationDetail{}, err
	}
	for _, turn := range detail.Turns {
		r.resumePersonalChat(ctx, Acceptance{Turn: turn})
	}
	marked := []Conversation{detail.Conversation}
	if err = r.markIMOrigins(ctx, user, ws, marked); err != nil {
		return ConversationDetail{}, err
	}
	detail.Conversation = marked[0]
	return detail, nil
}

func (r *LocalConversationRepository) markIMOrigins(ctx context.Context, user, workspace string, items []Conversation) error {
	if r == nil || r.IMOrigins == nil || workspace == "" || len(items) == 0 {
		return nil
	}
	origins, err := r.IMOrigins(ctx, user, workspace)
	if err != nil {
		return err
	}
	for i := range items {
		if _, ok := origins[items[i].ID]; ok {
			items[i].OriginChannel = "im"
		}
	}
	return nil
}
func (r *LocalConversationRepository) RenameConversation(ctx context.Context, user, ws, id, title string, now time.Time) (Conversation, error) {
	c, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return c, err
	}
	if c.WorkspaceID != ws {
		return Conversation{}, ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.RenameConversation(ctx, user, ws, id, title, now)
	}
	if r.usePGAuthority() {
		return r.renamePGConversation(ctx, user, ws, id, title, now)
	}
	var out Conversation
	err = r.call(ctx, user, api.Request{Operation: "rename", WorkspaceID: ws, ConversationID: id, Title: title}, &out)
	return out, err
}
func (r *LocalConversationRepository) DeleteConversation(ctx context.Context, user, ws, id string, now time.Time) error {
	c, err := r.GetConversationBinding(ctx, user, id)
	if errors.Is(err, ErrNotFound) {
		if r.usePGAuthority() {
			return nil
		}
		// 删除状态可能已经提交而附属停止尚未完成；普通 locate 不读取墓碑。
		// 重试仍由传输验证 owner/Workspace，并由 Runner 核对同范围墓碑。
		return r.call(ctx, user, api.Request{Operation: "delete", WorkspaceID: ws, ConversationID: id}, nil)
	}
	if err != nil {
		return err
	}
	if c.WorkspaceID != ws {
		return ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.DeleteConversation(ctx, user, ws, id, now)
	}
	if r.usePGAuthority() {
		return r.deletePGConversation(ctx, user, ws, id, now)
	}
	return r.call(ctx, user, api.Request{Operation: "delete", WorkspaceID: ws, ConversationID: id}, nil)
}
func (r *LocalConversationRepository) Cancel(ctx context.Context, user, ws, id, turn string, revision uint64, now time.Time) (Turn, Event, error) {
	c, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return Turn{}, Event{}, err
	}
	if c.WorkspaceID != ws {
		return Turn{}, Event{}, ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.Cancel(ctx, user, ws, id, turn, revision, now)
	}
	if r.usePGAuthority() {
		return r.cancelPGTurn(ctx, user, ws, id, turn, revision, now)
	}
	var out struct {
		Turn  Turn
		Event Event
	}
	operation := "cancel"
	if main, _ := ctx.Value(mainTurnStopContextKey{}).(bool); main {
		operation = api.OperationMainTurnStop
	}
	err = r.call(ctx, user, api.Request{Operation: operation, WorkspaceID: ws, ConversationID: id, TurnID: turn, ExpectedRevision: revision}, &out)
	if err == nil && r.personalChat != nil {
		if cancel, ok := r.personalChat.active.Load(turn); ok {
			cancel.(context.CancelFunc)()
		}
	}
	return out.Turn, out.Event, err
}
func (r *LocalConversationRepository) SubscribeEvents(ctx context.Context, user, ws, id string, after uint64) (EventSubscription, error) {
	c, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return EventSubscription{}, err
	}
	if c.WorkspaceID != ws {
		return EventSubscription{}, ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.SubscribeEvents(ctx, user, ws, id, after)
	}
	if r.usePGAuthority() {
		return r.subscribePGEvents(ctx, user, ws, id, after)
	}
	return r.subscribeLocalEvents(ctx, user, ws, id, after)
}
func (r *LocalConversationRepository) GetTurnActionMode(ctx context.Context, user, workspace, conversation, turn string) (ActionMode, error) {
	binding, err := r.GetConversationBinding(ctx, user, conversation)
	if err != nil {
		return "", err
	}
	if binding.WorkspaceID != workspace {
		return "", ErrNotFound
	}
	if hostedInControlPlane(binding.Type) {
		return r.PostgresRepository.GetTurnActionMode(ctx, user, workspace, conversation, turn)
	}
	if r.usePGAuthority() {
		return binding.ActionMode, nil
	}
	var mode ActionMode
	err = r.call(ctx, user, api.Request{Operation: "turn.action_mode", WorkspaceID: workspace, ConversationID: conversation, TurnID: turn}, &mode)
	return mode, err
}

func (r *LocalConversationRepository) UpdateConversationActionMode(ctx context.Context, user, ws, id string, mode ActionMode, revision uint64) (Conversation, error) {
	c, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return c, err
	}
	if c.WorkspaceID != ws {
		return Conversation{}, ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.UpdateConversationActionMode(ctx, user, ws, id, mode, revision)
	}
	if r.usePGAuthority() {
		return r.updatePGActionMode(ctx, user, ws, id, mode, revision)
	}
	var out Conversation
	err = r.call(ctx, user, api.Request{Operation: "action_mode", WorkspaceID: ws, ConversationID: id, ActionMode: string(mode), ExpectedRevision: revision}, &out)
	return out, err
}

func (r *LocalConversationRepository) CleanContext(ctx context.Context, user, ws, id, key string, now time.Time) error {
	c, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return err
	}
	if c.WorkspaceID != ws {
		return ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.CleanContext(ctx, user, ws, id, key, now)
	}
	return r.call(ctx, user, api.Request{Operation: "context.clean", WorkspaceID: ws, ConversationID: id, IdempotencyKey: key}, nil)
}
func (r *LocalConversationRepository) ForkConversation(ctx context.Context, c Conversation, m []Message) (Conversation, error) {
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.ForkConversation(ctx, c, m)
	}
	if r.usePGAuthority() {
		return r.forkPGConversation(ctx, c, m)
	}
	b, _ := json.Marshal(struct {
		Child    Conversation
		Messages []Message
	}{c, m})
	var out Conversation
	err := r.call(ctx, c.UserID, api.Request{Operation: "context.fork", WorkspaceID: c.WorkspaceID, Value: b}, &out)
	return out, err
}
func (r *LocalConversationRepository) EditQueuedMessage(ctx context.Context, user, ws, id, turn, text string, revision uint64, now time.Time) (Turn, error) {
	c, err := r.GetConversationBinding(ctx, user, id)
	if err != nil {
		return Turn{}, err
	}
	if c.WorkspaceID != ws {
		return Turn{}, ErrNotFound
	}
	if hostedInControlPlane(c.Type) {
		return r.PostgresRepository.EditQueuedMessage(ctx, user, ws, id, turn, text, revision, now)
	}
	var out Turn
	err = r.call(ctx, user, api.Request{Operation: "message.edit", WorkspaceID: ws, ConversationID: id, TurnID: turn, Text: text, ExpectedRevision: revision}, &out)
	return out, err
}

func (r *LocalConversationRepository) AppendLocalEvent(ctx context.Context, user, ws, conv, turn string, event Event) error {
	if r.usePGAuthority() {
		event.TurnID = turn
		_, err := r.appendPGEvent(ctx, user, conv, event)
		return err
	}
	b, _ := json.Marshal(event)
	return r.call(ctx, user, api.Request{Operation: "event.append", WorkspaceID: ws, ConversationID: conv, TurnID: turn, Value: b}, nil)
}

func (r *LocalConversationRepository) RespondLocalPermission(ctx context.Context, user string, value native.PermissionResponse) error {
	_, err := r.RespondLocalPermissionResolution(ctx, user, value)
	return err
}

func (r *LocalConversationRepository) RespondLocalPermissionResolution(ctx context.Context, user string, value native.PermissionResponse) (api.PermissionResolution, error) {
	var out api.PermissionResolution
	err := r.call(ctx, user, api.Request{Operation: "permission", WorkspaceID: value.WorkspaceID, ConversationID: value.ConversationID, Permission: &value}, &out)
	return out, err
}
