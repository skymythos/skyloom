package skybot

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safego"
)

type PrincipalResolver func(context.Context, string) (identity.Principal, error)

type RemoteConnectorBridge struct {
	app        *workspaceagent.Application
	principals PrincipalResolver
	connectors *localconnector.Service
}

func RegisterRemoteConnectorBridge(raw any, app *workspaceagent.Application, principals PrincipalResolver) error {
	connectors, ok := raw.(*localconnector.Service)
	if !ok || connectors == nil || app == nil || principals == nil {
		return nil
	}
	return connectors.SetRemoteBridge(&RemoteConnectorBridge{
		app:        app,
		principals: principals,
		connectors: connectors,
	})
}

type remoteRPCHandler func(*RemoteConnectorBridge, context.Context, identity.Principal, json.RawMessage) (json.RawMessage, error)

var remoteRPCRoutes = map[string]remoteRPCHandler{
	"remote.status": func(b *RemoteConnectorBridge, ctx context.Context, principal identity.Principal, _ json.RawMessage) (json.RawMessage, error) {
		return b.handleStatus(ctx, principal)
	},
	"remote.chat.list":               (*RemoteConnectorBridge).handleChatList,
	"remote.chat.get":                (*RemoteConnectorBridge).handleChatGet,
	"remote.chat.send":               (*RemoteConnectorBridge).handleChatSend,
	"remote.chat.cancel":             (*RemoteConnectorBridge).handleChatCancel,
	"remote.chat.rename":             (*RemoteConnectorBridge).handleChatRename,
	"remote.chat.delete":             (*RemoteConnectorBridge).handleChatDelete,
	"remote.chat.approval":           (*RemoteConnectorBridge).handleChatApproval,
	"remote.projects.list":           (*RemoteConnectorBridge).handleProjectsList,
	"remote.projects.create":         (*RemoteConnectorBridge).handleProjectsCreate,
	"remote.projects.threads.list":   (*RemoteConnectorBridge).handleProjectThreadsList,
	"remote.projects.threads.create": (*RemoteConnectorBridge).handleProjectThreadsCreate,
	"remote.mcp.proxy":               (*RemoteConnectorBridge).handleMCPProxy,
}

func (b *RemoteConnectorBridge) HandleRemoteRPC(ctx context.Context, userID, method string, params json.RawMessage) (json.RawMessage, error) {
	if b == nil || b.app == nil || b.principals == nil {
		return nil, localconnector.ErrRemoteBridgeUnavailable
	}
	handler, ok := remoteRPCRoutes[method]
	if !ok {
		return nil, localconnector.ErrUnsupportedMethod
	}
	principal, err := b.principals(ctx, strings.TrimSpace(userID))
	if err != nil {
		return nil, mapBridgeError(err)
	}
	return handler(b, ctx, principal, params)
}

type remoteSubscribeParams struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	AfterCursor    uint64 `json:"afterCursor"`
}

func (b *RemoteConnectorBridge) SubscribeRemoteEvents(ctx context.Context, userID string, params json.RawMessage) ([]localconnector.RemoteWorkspaceEvent, <-chan localconnector.RemoteWorkspaceEvent, func(), error) {
	if b == nil || b.app == nil || b.principals == nil {
		return nil, nil, nil, localconnector.ErrRemoteBridgeUnavailable
	}
	var in remoteSubscribeParams
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.ConversationID) == "" {
		return nil, nil, nil, localconnector.ErrInvalid
	}
	principal, err := b.principals(ctx, strings.TrimSpace(userID))
	if err != nil {
		return nil, nil, nil, mapBridgeError(err)
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, nil, nil, err
	}
	return b.openRemoteEventStream(ctx, principal.SubjectID, workspaceID, strings.TrimSpace(in.ConversationID), in.AfterCursor)
}

func (b *RemoteConnectorBridge) openRemoteEventStream(ctx context.Context, subjectID, workspaceID, conversationID string, afterCursor uint64) ([]localconnector.RemoteWorkspaceEvent, <-chan localconnector.RemoteWorkspaceEvent, func(), error) {
	subCtx, cancel := context.WithCancel(ctx)
	sub, err := b.app.SubscribeEvents(subCtx, subjectID, workspaceID, conversationID, afterCursor)
	if err != nil {
		cancel()
		return nil, nil, nil, mapBridgeError(err)
	}
	backlog := make([]localconnector.RemoteWorkspaceEvent, 0, len(sub.Backlog))
	for _, ev := range sub.Backlog {
		backlog = append(backlog, toRemoteEvent(workspaceID, sub.ID, ev))
	}
	out := make(chan localconnector.RemoteWorkspaceEvent, 32)
	go safego.Run("skybot.remote_connector_events", func() {
		relayRemoteEvents(subCtx, workspaceID, sub.ID, sub.Events, out)
	})
	return backlog, out, cancel, nil
}

func relayRemoteEvents(ctx context.Context, workspaceID, conversationID string, events <-chan workspaceagent.Event, out chan<- localconnector.RemoteWorkspaceEvent) {
	defer close(out)
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			select {
			case out <- toRemoteEvent(workspaceID, conversationID, ev):
			case <-ctx.Done():
				return
			}
		}
	}
}

func (b *RemoteConnectorBridge) handleStatus(ctx context.Context, principal identity.Principal) (json.RawMessage, error) {
	workspaceID, _ := resolveRemoteWorkspace(principal, "")
	var status localconnector.Status
	if b.connectors != nil {
		st, err := b.connectors.Status(ctx, principal.SubjectID)
		if err != nil {
			return nil, mapBridgeError(err)
		}
		status = st
	}
	return json.Marshal(struct {
		Status      localconnector.Status `json:"status"`
		WorkspaceID string                `json:"workspaceId"`
		SubjectID   string                `json:"subjectId"`
		DisplayName string                `json:"displayName,omitempty"`
		Email       string                `json:"email,omitempty"`
	}{
		Status:      status,
		WorkspaceID: workspaceID,
		SubjectID:   principal.SubjectID,
		DisplayName: principal.DisplayName,
		Email:       principal.Email,
	})
}

func (b *RemoteConnectorBridge) handleChatList(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID string `json:"workspaceId"`
		Page        int    `json:"page"`
		Size        int    `json:"size"`
		ProjectID   string `json:"projectId"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	page := max(in.Page, 1)
	size := in.Size
	if size < 1 || size > 100 {
		size = 40
	}
	result, err := b.app.ListPersonalConversationsPage(ctx, principal, workspaceID, workspaceagent.ConversationTypeAgentSession, page, size)
	if err != nil {
		return nil, mapBridgeError(err)
	}
	items := result.Items
	if pid := strings.TrimSpace(in.ProjectID); pid != "" {
		filtered := make([]workspaceagent.Conversation, 0, len(items))
		for _, item := range items {
			if item.ProjectID == pid {
				filtered = append(filtered, item)
			}
		}
		items = filtered
	}
	return json.Marshal(struct {
		WorkspaceID string                        `json:"workspaceId"`
		Total       int                           `json:"total"`
		Page        int                           `json:"page"`
		Size        int                           `json:"size"`
		HasMore     bool                          `json:"hasMore"`
		Items       []workspaceagent.Conversation `json:"items"`
	}{
		WorkspaceID: workspaceID,
		Total:       result.Total,
		Page:        page,
		Size:        size,
		HasMore:     page*size < result.Total,
		Items:       items,
	})
}

func (b *RemoteConnectorBridge) handleChatGet(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.ConversationID) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	detail, err := b.app.GetConversation(ctx, principal, workspaceID, strings.TrimSpace(in.ConversationID))
	if err != nil {
		return nil, mapBridgeError(err)
	}
	return json.Marshal(detail)
}

func (b *RemoteConnectorBridge) handleChatSend(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID        string                           `json:"workspaceId"`
		ConversationID     string                           `json:"conversationId"`
		Text               string                           `json:"text"`
		IdempotencyKey     string                           `json:"idempotencyKey"`
		ProjectID          string                           `json:"projectId"`
		ProjectRole        string                           `json:"projectRole"`
		RuntimeID          string                           `json:"runtimeId"`
		ModelRef           *workspaceagent.ModelRef         `json:"modelRef,omitempty"`
		ActionMode         workspaceagent.ActionMode        `json:"actionMode,omitempty"`
		WorkMode           workspaceagent.WorkMode          `json:"workMode,omitempty"`
		QuestionResponse   *workspaceagent.QuestionResponse `json:"questionResponse,omitempty"`
		ApprovedToolGrants []agentbotv1.ApprovedToolGrant   `json:"approvedToolGrants,omitempty"`
		RetryTurnID        string                           `json:"retryTurnId,omitempty"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(in.IdempotencyKey)
	if key == "" {
		key = fmt.Sprintf("connector-%d", time.Now().UTC().UnixNano())
	}
	req := workspaceagent.SubmitTurnRequest{
		WorkspaceID:        workspaceID,
		ConversationID:     strings.TrimSpace(in.ConversationID),
		Text:               in.Text,
		IdempotencyKey:     key,
		ProjectID:          strings.TrimSpace(in.ProjectID),
		ProjectRole:        strings.TrimSpace(in.ProjectRole),
		RuntimeID:          strings.TrimSpace(in.RuntimeID),
		ModelRef:           in.ModelRef,
		ActionMode:         in.ActionMode,
		WorkMode:           in.WorkMode,
		ConversationType:   workspaceagent.ConversationTypeAgentSession,
		QuestionResponse:   in.QuestionResponse,
		ApprovedToolGrants: in.ApprovedToolGrants,
		RetryTurnID:        strings.TrimSpace(in.RetryTurnID),
	}
	var accepted workspaceagent.Acceptance
	if req.ProjectRole == "main" {
		req.UserThreadContinuation = false
		accepted, err = b.app.SubmitMainInput(ctx, principal, req)
	} else {
		req.UserThreadContinuation = true
		accepted, err = b.app.SubmitTurn(ctx, principal, req)
	}
	if err != nil {
		return nil, mapBridgeError(err)
	}
	return json.Marshal(accepted)
}

func (b *RemoteConnectorBridge) handleChatCancel(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID      string `json:"workspaceId"`
		ConversationID   string `json:"conversationId"`
		TurnID           string `json:"turnId"`
		ExpectedRevision uint64 `json:"expectedRevision"`
		IsMain           bool   `json:"isMain"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.ConversationID) == "" || strings.TrimSpace(in.TurnID) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	req := workspaceagent.CancelTurnRequest{
		WorkspaceID:      workspaceID,
		ConversationID:   strings.TrimSpace(in.ConversationID),
		TurnID:           strings.TrimSpace(in.TurnID),
		ExpectedRevision: in.ExpectedRevision,
	}
	var (
		turn workspaceagent.Turn
		ev   workspaceagent.Event
	)
	if in.IsMain {
		turn, ev, err = b.app.CancelMainTurn(ctx, principal, req)
	} else {
		turn, ev, err = b.app.CancelTurn(ctx, principal, req)
	}
	if err != nil {
		return nil, mapBridgeError(err)
	}
	return json.Marshal(struct {
		Turn  workspaceagent.Turn  `json:"turn"`
		Event workspaceagent.Event `json:"event"`
	}{Turn: turn, Event: ev})
}

func (b *RemoteConnectorBridge) handleChatRename(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId"`
		Title          string `json:"title"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.ConversationID) == "" || strings.TrimSpace(in.Title) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	conv, err := b.app.RenameConversation(ctx, principal, workspaceagent.RenameConversationRequest{
		WorkspaceID:    workspaceID,
		ConversationID: strings.TrimSpace(in.ConversationID),
		Title:          strings.TrimSpace(in.Title),
	})
	if err != nil {
		return nil, mapBridgeError(err)
	}
	return json.Marshal(conv)
}

func (b *RemoteConnectorBridge) handleChatDelete(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID    string `json:"workspaceId"`
		ConversationID string `json:"conversationId"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.ConversationID) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if err := b.app.DeleteConversation(ctx, principal, workspaceagent.DeleteConversationRequest{
		WorkspaceID:    workspaceID,
		ConversationID: strings.TrimSpace(in.ConversationID),
	}); err != nil {
		return nil, mapBridgeError(err)
	}
	return json.RawMessage(`{"deleted":true}`), nil
}

func (b *RemoteConnectorBridge) handleChatApproval(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID      string                          `json:"workspaceId"`
		ProposalID       string                          `json:"proposalId"`
		Decision         workspaceagent.ProposalDecision `json:"decision"`
		ExpectedRevision uint64                          `json:"expectedRevision"`
		IdempotencyKey   string                          `json:"idempotencyKey"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.ProposalID) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	key := strings.TrimSpace(in.IdempotencyKey)
	if key == "" {
		key = fmt.Sprintf("connector-proposal-%d", time.Now().UTC().UnixNano())
	}
	proposal, err := b.app.DecideProposal(ctx, principal, workspaceagent.DecideProposalRequest{
		WorkspaceID:      workspaceID,
		ProposalID:       strings.TrimSpace(in.ProposalID),
		Decision:         in.Decision,
		ExpectedRevision: in.ExpectedRevision,
		IdempotencyKey:   key,
	})
	if err != nil {
		return nil, mapBridgeError(err)
	}
	return json.Marshal(proposal)
}
