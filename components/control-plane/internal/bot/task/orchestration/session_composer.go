package remotetask

import (
	"context"
	"encoding/json"
	"strings"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	queueapi "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

type sessionComposerReader interface {
	ReadSessionComposer(context.Context, runnerport.SessionComposerRequest) (json.RawMessage, error)
}

func (m *Manager) SetSessionComposerResolver(resolver taskcontract.SessionComposerResolver) error {
	if resolver == nil {
		return taskcontract.ErrSessionModelUnavailable
	}
	m.sessionComposer = resolver
	return nil
}

func (m *Manager) composerRoute(ctx context.Context, p iam.Principal, workspaceID, taskID string) (runnerport.Client, CreateRequest, error) {
	if p.SubjectID == "" || !p.CanAccessWorkspace(workspaceID) {
		return nil, CreateRequest{}, taskpolicy.ErrForbidden
	}
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if err := ownedComposerTask(record, exists, p, workspaceID); err != nil {
		return nil, CreateRequest{}, err
	}
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return nil, CreateRequest{}, err
	}
	route.mu.RLock()
	client, unavailable := route.runner, route.archived || route.lost || route.deleting
	route.mu.RUnlock()
	if unavailable || client == nil {
		return nil, CreateRequest{}, taskcontract.ErrSessionContinuationUnavailable
	}
	return client, record.Request, nil
}

func (m *Manager) ReadSessionComposer(ctx context.Context, p iam.Principal, q taskcontract.SessionComposerQuery) (json.RawMessage, error) {
	client, intent, err := m.composerRoute(ctx, p, q.WorkspaceID, q.TaskID)
	if err != nil {
		return nil, err
	}
	reader, ok := client.(sessionComposerReader)
	if !ok {
		return nil, taskcontract.ErrSessionContinuationUnavailable
	}
	var modelJSON json.RawMessage
	if q.Kind == "configuration" {
		model, _, err := m.composerModel(ctx, p, intent, q.TaskID, q.ModelRef)
		if err != nil {
			return nil, err
		}
		modelJSON, _ = runnerModelSelectionJSON(model)
	}
	return reader.ReadSessionComposer(ctx, runnerport.SessionComposerRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID}, WorkNodeID: q.WorkNodeID, ExpectedSessionID: q.SessionID, RequestedByUserID: p.SubjectID, Kind: q.Kind, ModelSelectionJSON: modelJSON})
}

func (m *Manager) SendComposerMessage(ctx context.Context, p iam.Principal, q taskcontract.SessionComposerMessage) (queueapi.SessionQueue, error) {
	client, intent, err := m.composerRoute(ctx, p, q.WorkspaceID, q.TaskID)
	if err != nil {
		return queueapi.SessionQueue{}, err
	}
	if !validComposerMessage(q) {
		return queueapi.SessionQueue{}, taskcontract.ErrSessionModelUnavailable
	}
	if !validTaskWorkspaceReferences(q) {
		return queueapi.SessionQueue{}, runnerport.ErrInvalidRequest
	}
	model, authorized, err := m.composerModel(iam.WithPrincipal(ctx, p), p, intent, q.TaskID, q.ModelRef)
	if err != nil {
		return queueapi.SessionQueue{}, err
	}
	model.Composer = q.Composer
	runtime, err := m.resolveComposer(authorized, p, q.WorkspaceID, q.MessageID, q.Composer)
	if err != nil {
		return queueapi.SessionQueue{}, err
	}
	runtime.MemberServer, err = m.openComposerMembers(authorized, p, q, model)
	if err != nil {
		return queueapi.SessionQueue{}, err
	}
	modelJSON, _ := runnerModelSelectionJSON(model)
	runtimeJSON, _ := json.Marshal(runtime)
	_, err = client.ApplyCommand(authorized, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID}, RequestedByUserID: p.SubjectID, IdempotencyKey: "session-composer:" + q.TaskID + ":" + q.MessageID, Command: runnerport.SessionModelMessageCommand{WorkNodeID: q.WorkNodeID, Message: q.Message, MessageID: q.MessageID, ExpectedSessionID: q.SessionID, ExpectedAttempt: q.ExpectedAttempt, ExpectedExecutionGeneration: q.ExpectedExecutionGeneration, ExpectedRuntimeGeneration: q.ExpectedRuntimeGeneration, ModelSelectionJSON: modelJSON, ComposerRuntimeJSON: runtimeJSON, Force: q.Force}})
	if err != nil {
		return queueapi.SessionQueue{}, mapRunnerPortError(err)
	}
	return m.readComposerQueue(ctx, p, q.WorkspaceID, q.TaskID, q.WorkNodeID)
}

func (m *Manager) resolveComposer(ctx context.Context, p iam.Principal, ws, id string, selection *native.ComposerSelection) (native.ComposerRuntime, error) {
	if selection == nil {
		return native.ComposerRuntime{}, nil
	}
	if m.sessionComposer == nil {
		return native.ComposerRuntime{}, taskcontract.ErrSessionModelUnavailable
	}
	return m.sessionComposer.ResolveSessionComposer(ctx, p, ws, id, selection)
}

func (m *Manager) readComposerQueue(ctx context.Context, p iam.Principal, ws, task, node string) (queueapi.SessionQueue, error) {
	raw, err := m.ReadSessionComposer(ctx, p, taskcontract.SessionComposerQuery{WorkspaceID: ws, TaskID: task, WorkNodeID: node, Kind: "queue"})
	if err != nil {
		return queueapi.SessionQueue{}, err
	}
	var state queueapi.SessionQueue
	if json.Unmarshal(raw, &state) != nil {
		return state, taskcontract.ErrSessionContinuationUnavailable
	}
	return state, nil
}

func (m *Manager) ControlSessionQueue(ctx context.Context, p iam.Principal, q taskcontract.SessionComposerControl) (queueapi.SessionQueue, error) {
	client, intent, err := m.composerRoute(ctx, p, q.WorkspaceID, q.TaskID)
	if err != nil {
		return queueapi.SessionQueue{}, err
	}
	authorized := iam.WithPrincipal(ctx, p)
	state, err := m.readComposerQueue(ctx, p, q.WorkspaceID, q.TaskID, q.WorkNodeID)
	if err != nil {
		return state, err
	}
	grants := map[string]native.ComposerRuntime{}
	if needsComposerGrants(q.Action) {
		if err = m.authorizePersonalTaskContinuation(authorized, q.WorkspaceID, q.TaskID); err != nil {
			return state, err
		}
		authorized, err = m.authorizeCreationIntent(authorized, intent)
		if err != nil {
			return state, err
		}
		if q.ExpectedCurrentSessionID != "" {
			state.SessionID = q.ExpectedCurrentSessionID
		}
		grants, err = m.composerGrants(authorized, p, state)
		if err != nil {
			return state, err
		}
	}
	controlJSON, _ := json.Marshal(q.SessionQueueControl)
	grantsJSON, _ := json.Marshal(grants)
	_, err = client.ApplyCommand(authorized, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: q.WorkspaceID, TaskID: q.TaskID}, RequestedByUserID: p.SubjectID, IdempotencyKey: operationKey("session-queue", q.TaskID), Command: runnerport.SessionQueueCommand{WorkNodeID: q.WorkNodeID, ControlJSON: controlJSON, ComposerRuntimeJSON: grantsJSON}})
	if err != nil {
		return state, mapRunnerPortError(err)
	}
	return m.readComposerQueue(ctx, p, q.WorkspaceID, q.TaskID, q.WorkNodeID)
}

func (m *Manager) composerGrants(ctx context.Context, p iam.Principal, state queueapi.SessionQueue) (map[string]native.ComposerRuntime, error) {
	grants := map[string]native.ComposerRuntime{}
	for _, item := range state.Items {
		if item.Status != "queued" {
			continue
		}
		var model taskcontract.ModelSelection
		if len(item.Model) > 0 && json.Unmarshal(item.Model, &model) != nil {
			return nil, taskcontract.ErrSessionModelUnavailable
		}
		value, err := m.resolveComposer(ctx, p, state.WorkspaceID, item.ID, model.Composer)
		if err != nil {
			return nil, err
		}
		value.MemberServer, err = m.openComposerMembers(ctx, p, taskcontract.SessionComposerMessage{WorkspaceID: state.WorkspaceID, TaskID: state.TaskID, WorkNodeID: state.WorkNodeID, SessionID: state.SessionID, MessageID: item.ID, Message: item.Text, Composer: model.Composer}, model)
		if err != nil {
			return nil, err
		}
		grants[item.ID] = value
	}
	return grants, nil
}

func (m *Manager) SetSessionMembersResolver(value taskcontract.SessionMembersResolver) error {
	if value == nil {
		return taskcontract.ErrSessionModelUnavailable
	}
	m.sessionMembers = value
	return nil
}

// AuthorizeSessionMember rechecks the owner, running message and native scope.
func (m *Manager) AuthorizeSessionMember(ctx context.Context, p iam.Principal, q taskcontract.SessionComposerMessage, text string) error {
	_, intent, err := m.composerRoute(ctx, p, q.WorkspaceID, q.TaskID)
	if err != nil {
		return err
	}
	if _, err = m.authorizeCreationIntent(iam.WithPrincipal(ctx, p), intent); err != nil {
		return err
	}
	state, err := m.readComposerQueue(ctx, p, q.WorkspaceID, q.TaskID, q.WorkNodeID)
	if err != nil {
		return err
	}
	if state.SessionID != q.SessionID || state.Paused {
		return taskcontract.ErrSessionChanged
	}
	for _, item := range state.Items {
		if item.ID == q.MessageID && item.Status == "running" && item.Text == text {
			return nil
		}
	}
	return taskcontract.ErrSessionChanged
}

func (m *Manager) SessionMemberContext(ctx context.Context, p iam.Principal, q taskcontract.SessionComposerMessage) (string, string, error) {
	_, intent, err := m.composerRoute(ctx, p, q.WorkspaceID, q.TaskID)
	if err != nil {
		return "", "", err
	}
	snapshot, err := m.Snapshot(ctx, q.WorkspaceID, q.TaskID)
	if err != nil {
		return "", "", err
	}
	for _, node := range snapshot.WorkNodes {
		if node.ID == q.WorkNodeID {
			return intent.ProjectID, node.Agent.Runtime.ID, nil
		}
	}
	return "", "", taskcontract.ErrTaskNotFound
}

func (m *Manager) openComposerMembers(ctx context.Context, p iam.Principal, q taskcontract.SessionComposerMessage, model ModelSelection) (*native.MCPServer, error) {
	if q.Composer == nil || len(q.Composer.Agents) == 0 {
		return nil, nil
	}
	if m.sessionMembers == nil {
		return nil, taskcontract.ErrSessionModelUnavailable
	}
	return m.sessionMembers.OpenSessionMembers(ctx, p, q, model)
}

func ownedComposerTask(record persistedRecord, exists bool, p iam.Principal, ws string) error {
	if !exists || record.WorkspaceID != ws {
		return ErrTaskNotFound
	}
	if record.Request.CreatedByUserID != p.SubjectID {
		return taskpolicy.ErrForbidden
	}
	return nil
}
func validComposerMessage(q taskcontract.SessionComposerMessage) bool {
	return q.SessionID != "" && q.MessageID != "" && len(q.MessageID) <= 128 && strings.TrimSpace(q.Message) != "" && len(q.Message) <= 32<<10
}
func needsComposerGrants(action string) bool {
	switch action {
	case "resume", "insert", "end_edit", "edit":
		return true
	default:
		return false
	}
}
