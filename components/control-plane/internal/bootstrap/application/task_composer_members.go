package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	task "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"sync"
	"time"
	"unicode/utf8"
)

type taskMemberScope interface {
	AuthorizeSessionMember(context.Context, iam.Principal, task.SessionComposerMessage, string) error
	SessionMemberContext(context.Context, iam.Principal, task.SessionComposerMessage) (string, string, error)
}
type taskMemberConversations interface {
	PrepareConversation(context.Context, iam.Principal, chat.PrepareConversationRequest) (chat.ConversationDetail, error)
}
type taskMemberRoles interface {
	PrepareDirectMember(context.Context, iam.Principal, collaboration.DirectDispatchRequest, *collaboration.ExecutionBinding) (collaboration.Session, error)
	DispatchDirect(context.Context, iam.Principal, collaboration.DirectDispatchRequest) (collaboration.DirectDispatchResult, error)
	LookupInvocation(context.Context, iam.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error)
	ReconcileInvocationState(context.Context, string, collaboration.InvocationRequest) (collaboration.ReconcileState, error)
}
type taskMemberBridge struct {
	scope         taskMemberScope
	conversations taskMemberConversations
	roles         taskMemberRoles
	bridge        chat.AgentSessionCapabilityBridge
	principals    interface {
		ResolveActivePrincipal(context.Context, string) (iam.Principal, error)
	}
	mu     sync.Mutex
	grants map[string]*taskMemberGrant
}
type taskMemberGrant struct {
	server       native.MCPServer
	ctx          context.Context
	cancel       context.CancelFunc
	close        func()
	conversation string
	sessions     []collaboration.Session
	mu           sync.Mutex
	invocations  map[string]collaboration.InvocationResult
}
type taskMemberReply struct {
	Status  string             `json:"status"`
	Members []taskMemberResult `json:"members"`
}
type taskMemberResult struct {
	AgentID        string                      `json:"agentId"`
	Name           string                      `json:"name"`
	ConversationID string                      `json:"conversationId"`
	SessionID      string                      `json:"sessionId"`
	InvocationID   string                      `json:"invocationId"`
	ExecutionID    string                      `json:"executionId,omitempty"`
	Status         collaboration.SessionStatus `json:"status"`
	Text           string                      `json:"text"`
}

func taskMemberKey(p iam.Principal, q task.SessionComposerMessage) string {
	digest := sha256.Sum256([]byte(p.SubjectID + "\x00" + q.TaskID + "\x00" + q.WorkNodeID + "\x00" + q.SessionID + "\x00" + q.MessageID))
	return "task-members-" + hex.EncodeToString(digest[:16])
}

func (b *taskMemberBridge) OpenSessionMembers(ctx context.Context, p iam.Principal, q task.SessionComposerMessage, model task.ModelSelection) (*native.MCPServer, error) {
	if b.bridge == nil || q.Composer == nil || len(q.Composer.Agents) == 0 {
		return nil, task.ErrSessionModelUnavailable
	}
	key := taskMemberKey(p, q)
	b.mu.Lock()
	defer b.mu.Unlock()
	if cached := b.grants[key]; cached != nil && cached.ctx.Err() == nil {
		value := cached.server
		return &value, nil
	}
	grant, err := b.prepareMemberGrant(ctx, p, q, model, key)
	if err != nil {
		return nil, err
	}
	if b.grants == nil {
		b.grants = map[string]*taskMemberGrant{}
	}
	b.grants[key] = grant
	value := grant.server
	return &value, nil
}

func (b *taskMemberBridge) prepareMemberGrant(ctx context.Context, p iam.Principal, q task.SessionComposerMessage, model task.ModelSelection, key string) (*taskMemberGrant, error) {
	project, runtimeID, err := b.scope.SessionMemberContext(ctx, p, q)
	if err != nil {
		return nil, err
	}
	conversation, err := b.conversations.PrepareConversation(ctx, p, chat.PrepareConversationRequest{WorkspaceID: q.WorkspaceID, ProjectID: project, RuntimeID: runtimeID, ActionMode: chat.ActionMode(q.Composer.ActionMode), LocalCLI: model.LocalCLI, IdempotencyKey: key})
	if err != nil {
		return nil, err
	}
	grantCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 24*time.Hour)
	grant := &taskMemberGrant{ctx: grantCtx, cancel: cancel, conversation: conversation.Conversation.ID, invocations: map[string]collaboration.InvocationResult{}}
	for _, ref := range q.Composer.Agents {
		session, err := b.roles.PrepareDirectMember(ctx, p, collaboration.DirectDispatchRequest{WorkspaceID: q.WorkspaceID, ConversationID: grant.conversation, AgentAssetID: ref.ID, ReleaseVersion: ref.Version, IdempotencyKey: key + ":" + ref.ID}, nil)
		if err != nil {
			cancel()
			return nil, err
		}
		grant.sessions = append(grant.sessions, session)
	}
	tools, err := b.memberTools(p, q, grant)
	if err != nil {
		cancel()
		return nil, err
	}
	grant.server, grant.close, err = b.bridge.Open(grantCtx, p, key, q.MessageID, q.WorkspaceID, tools)
	if err != nil {
		cancel()
		return nil, err
	}
	context.AfterFunc(grantCtx, func() {
		grant.close()
		b.mu.Lock()
		if b.grants[key] == grant {
			delete(b.grants, key)
		}
		b.mu.Unlock()
	})
	return grant, nil
}

func (b *taskMemberBridge) memberTools(p iam.Principal, q task.SessionComposerMessage, g *taskMemberGrant) ([]agentruntime.RuntimeTool, error) {
	def := agentruntime.RuntimeToolDefinition{Kind: agentruntime.RuntimeToolCommand, Name: "skymythos_task_members", Version: "v1", Description: "派发当前任务明确选择的独立成员，并读取或取消同一次派发。主 WorkNode Agent 保持固定。", InputSchema: json.RawMessage(`{"type":"object","required":["messageId","text","action"],"properties":{"messageId":{"type":"string","maxLength":128},"text":{"type":"string","maxLength":32768},"action":{"type":"string","enum":["start","observe","cancel"]}},"additionalProperties":false}`), OutputSchema: json.RawMessage(`{"type":"object","required":["status","members"],"properties":{"status":{"type":"string"},"members":{"type":"array","items":{"type":"object"}}},"additionalProperties":false}`), Timeout: 2 * time.Minute, MaxOutputBytes: 128 << 10}
	return agentruntime.NewRuntimeTools([]agentruntime.RuntimeToolDefinition{def}, agentruntime.RuntimeToolExecutorFunc(func(ctx context.Context, call agentruntime.RuntimeToolCall) (json.RawMessage, error) {
		var input struct {
			MessageID string `json:"messageId"`
			Text      string `json:"text"`
			Action    string `json:"action"`
		}
		if json.Unmarshal(call.Arguments, &input) != nil || input.MessageID != q.MessageID {
			return nil, task.ErrSessionChanged
		}
		live := p
		if input.Action != "cancel" {
			var err error
			live, err = b.principals.ResolveActivePrincipal(ctx, p.SubjectID)
			if err != nil {
				return nil, err
			}

			if err = b.scope.AuthorizeSessionMember(ctx, live, q, input.Text); err != nil {
				return nil, err
			}
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		return b.callMembers(iam.WithPrincipal(ctx, live), live, q, g, input.Action, input.Text)
	}))
}

func (b *taskMemberBridge) callMembers(ctx context.Context, p iam.Principal, q task.SessionComposerMessage, g *taskMemberGrant, action, text string) (json.RawMessage, error) {
	reply := taskMemberReply{Status: "ready", Members: []taskMemberResult{}}
	for _, session := range g.sessions {
		idKey := q.MessageID + ":" + session.Agent.AssetID
		turn, invocation := collaboration.DirectInvocationIDs(p.SubjectID, q.WorkspaceID, g.conversation, idKey)
		request := collaboration.InvocationRequest{WorkspaceID: q.WorkspaceID, ConversationID: g.conversation, SessionID: session.ID, TurnID: turn, InvocationID: invocation}
		result, err := b.invokeTaskMember(ctx, p, q, g, session, request, idKey, action, text)
		if err != nil && !errors.Is(err, collaboration.ErrExecutionUnavailable) {
			return nil, err
		}
		if errors.Is(err, collaboration.ErrExecutionUnavailable) {
			result = g.invocations[session.ID]
			result.Status = collaboration.SessionWorking
		}
		if result.Status == collaboration.SessionWorking {
			reply.Status = "working"
		}
		if len(result.Text) > 16<<10 {
			result.Text = memberTextPrefix(result.Text, 16<<10)
		}
		reply.Members = append(reply.Members, taskMemberResult{AgentID: session.Agent.AssetID, Name: session.Agent.DisplayName, ConversationID: g.conversation, SessionID: session.ID, InvocationID: invocation, ExecutionID: result.ExecutionID, Status: result.Status, Text: result.Text})
	}
	return json.Marshal(reply)
}

func (b *taskMemberBridge) invokeTaskMember(ctx context.Context, p iam.Principal, q task.SessionComposerMessage, g *taskMemberGrant, session collaboration.Session, request collaboration.InvocationRequest, idKey, action, text string) (collaboration.InvocationResult, error) {
	var result collaboration.InvocationResult
	var err error
	switch action {
	case "start":
		dispatched, e := b.roles.DispatchDirect(ctx, p, collaboration.DirectDispatchRequest{WorkspaceID: q.WorkspaceID, ConversationID: g.conversation, SessionID: session.ID, AgentAssetID: session.Agent.AssetID, ReleaseVersion: session.Agent.ReleaseVersion, ActionMode: q.Composer.ActionMode, Instruction: "任务 " + q.TaskID + "，WorkNode " + q.WorkNodeID + " 的独立成员派发：\n" + text, IdempotencyKey: idKey, WorkIntent: "discussion"})
		result, err = dispatched.Invocation, e
		if result.InvocationID != "" {
			g.invocations[session.ID] = result
		}
	case "observe":
		result, err = b.roles.LookupInvocation(ctx, p, request)
	case "cancel":
		_, err = b.roles.ReconcileInvocationState(ctx, p.SubjectID, request)
		result = g.invocations[session.ID]
	default:
		return result, task.ErrSessionModelUnavailable
	}
	return result, err
}

func memberTextPrefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	text = text[:limit]
	for !utf8.ValidString(text) {
		text = text[:len(text)-1]
	}
	return text
}
