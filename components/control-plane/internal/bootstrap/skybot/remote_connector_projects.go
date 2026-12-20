package skybot

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"context"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/localconnector"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func (b *RemoteConnectorBridge) handleProjectsList(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID string `json:"workspaceId"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	raw, err := b.app.ProjectOperation(ctx, principal, api.Request{
		Operation:   "project.list",
		WorkspaceID: workspaceID,
		Status:      "all",
	})
	if err != nil {
		return nil, mapBridgeError(err)
	}
	if len(raw) == 0 {
		raw = json.RawMessage(`[]`)
	}
	return json.Marshal(struct {
		WorkspaceID string          `json:"workspaceId"`
		Items       json.RawMessage `json:"items"`
	}{WorkspaceID: workspaceID, Items: raw})
}

func (b *RemoteConnectorBridge) handleProjectsCreate(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID      string                      `json:"workspaceId"`
		Name             string                      `json:"name"`
		Kind             string                      `json:"kind"`
		Instructions     string                      `json:"instructions"`
		Repositories     []api.RepositoryBinding     `json:"repositories,omitempty"`
		LocalDirectories []api.LocalDirectoryBinding `json:"localDirectories,omitempty"`
		IdempotencyKey   string                      `json:"idempotencyKey"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.Name) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "project"
	}
	key := strings.TrimSpace(in.IdempotencyKey)
	if key == "" {
		key = fmt.Sprintf("connector-proj-%d", time.Now().UTC().UnixNano())
	}
	projectID := workspaceagent.ProjectResourceID(principal.SubjectID, workspaceID, "", key)
	value, err := json.Marshal(api.Project{
		ID:               projectID,
		UserID:           principal.SubjectID,
		WorkspaceID:      workspaceID,
		Name:             strings.TrimSpace(in.Name),
		Kind:             kind,
		Repositories:     in.Repositories,
		LocalDirectories: in.LocalDirectories,
		Instructions:     in.Instructions,
	})
	if err != nil {
		return nil, localconnector.ErrInvalid
	}
	raw, err := b.app.ProjectOperation(ctx, principal, api.Request{
		Operation:      "project.create",
		WorkspaceID:    workspaceID,
		ProjectID:      projectID,
		IdempotencyKey: key,
		Value:          value,
	})
	if err != nil {
		return nil, mapBridgeError(err)
	}
	return raw, nil
}

func (b *RemoteConnectorBridge) handleProjectThreadsList(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID string `json:"workspaceId"`
		ProjectID   string `json:"projectId"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil || strings.TrimSpace(in.ProjectID) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	raw, err := b.app.ProjectOperation(ctx, principal, api.Request{
		Operation:   "project.thread.list",
		WorkspaceID: workspaceID,
		ProjectID:   strings.TrimSpace(in.ProjectID),
		Status:      "all",
	})
	if err != nil {
		return nil, mapBridgeError(err)
	}
	if len(raw) == 0 {
		raw = json.RawMessage(`[]`)
	}
	return json.Marshal(struct {
		WorkspaceID string          `json:"workspaceId"`
		ProjectID   string          `json:"projectId"`
		Items       json.RawMessage `json:"items"`
	}{WorkspaceID: workspaceID, ProjectID: strings.TrimSpace(in.ProjectID), Items: raw})
}

func (b *RemoteConnectorBridge) handleProjectThreadsCreate(ctx context.Context, principal identity.Principal, params json.RawMessage) (json.RawMessage, error) {
	var in struct {
		WorkspaceID          string              `json:"workspaceId"`
		ProjectID            string              `json:"projectId"`
		ParentConversationID string              `json:"parentConversationId"`
		Title                string              `json:"title"`
		Objective            string              `json:"objective"`
		Repositories         []string            `json:"repositories"`
		RuntimeID            string              `json:"runtimeId,omitempty"`
		ModelRef             *api.ThreadModelRef `json:"modelRef,omitempty"`
		IdempotencyKey       string              `json:"idempotencyKey"`
	}
	if err := unmarshalOptionalJSON(params, &in); err != nil {
		return nil, localconnector.ErrInvalid
	}
	if strings.TrimSpace(in.ProjectID) == "" || strings.TrimSpace(in.ParentConversationID) == "" || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Objective) == "" {
		return nil, localconnector.ErrInvalid
	}
	workspaceID, err := resolveRemoteWorkspace(principal, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	repos := in.Repositories
	if repos == nil {
		repos = []string{}
	}
	value, err := json.Marshal(api.ThreadCreate{
		ParentConversationID: strings.TrimSpace(in.ParentConversationID),
		Title:                strings.TrimSpace(in.Title),
		Objective:            strings.TrimSpace(in.Objective),
		Repositories:         repos,
		RuntimeID:            strings.TrimSpace(in.RuntimeID),
		ModelRef:             in.ModelRef,
	})
	if err != nil {
		return nil, localconnector.ErrInvalid
	}
	key := strings.TrimSpace(in.IdempotencyKey)
	if key == "" {
		key = fmt.Sprintf("connector-thread-%d", time.Now().UTC().UnixNano())
	}
	return b.app.ProjectOperation(ctx, principal, api.Request{
		Operation:      "project.thread.create",
		WorkspaceID:    workspaceID,
		ProjectID:      strings.TrimSpace(in.ProjectID),
		IdempotencyKey: key,
		Value:          value,
	})
}

func resolveRemoteWorkspace(principal identity.Principal, requested string) (string, error) {
	trimmed := strings.TrimSpace(requested)
	if trimmed == "" {
		if len(principal.WorkspaceIDs) == 0 {
			return "", localconnector.ErrRemoteForbidden
		}
		trimmed = strings.TrimSpace(principal.WorkspaceIDs[0])
	}
	if principal.SubjectID == "" || trimmed == "" || !principal.CanAccessWorkspace(trimmed) {
		return "", localconnector.ErrRemoteForbidden
	}
	return trimmed, nil
}

func unmarshalOptionalJSON(raw json.RawMessage, dst any) error {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

func toRemoteEvent(workspaceID, conversationID string, ev workspaceagent.Event) localconnector.RemoteWorkspaceEvent {
	return localconnector.RemoteWorkspaceEvent{
		ConversationID: conversationID,
		WorkspaceID:    workspaceID,
		Cursor:         ev.Cursor,
		TurnID:         ev.TurnID,
		Sequence:       ev.Sequence,
		Type:           string(ev.Type),
		Data:           ev.Data,
	}
}

func mapBridgeError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, workspaceagent.ErrForbidden):
		return fmt.Errorf("%w: %w", localconnector.ErrRemoteForbidden, err)
	case errors.Is(err, workspaceagent.ErrInvalid):
		return fmt.Errorf("%w: %w", localconnector.ErrInvalid, err)
	case errors.Is(err, workspaceagent.ErrNotFound):
		return fmt.Errorf("%w: %w", localconnector.ErrNotFound, err)
	case errors.Is(err, workspaceagent.ErrConflict):
		return fmt.Errorf("%w: %w", localconnector.ErrRemoteConflict, err)
	case errors.Is(err, workspaceagent.ErrCapabilityUnavailable), errors.Is(err, workspaceagent.ErrAgentServerUnavailable):
		return fmt.Errorf("%w: %w", localconnector.ErrRemoteBridgeUnavailable, err)
	default:
		return err
	}
}
