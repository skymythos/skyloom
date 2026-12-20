package conversationworkspace

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	material "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/material/v1"
)

// ImportMaterial is an internal Agent preparation call; it is not exposed by the public file-edit API.
func (s *Service) ImportMaterial(ctx context.Context, p iam.Principal, value material.ImportRequest) (material.ImportResult, error) {
	if err := authorize(p, value.WorkspaceID, value.ConversationID); err != nil {
		return material.ImportResult{}, err
	}
	if len(value.ContentBase64) > MaxFileUploadBase64Length {
		return material.ImportResult{}, ErrInvalid
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return material.ImportResult{}, err
	}
	var result material.ImportResult
	_, err = s.request(ctx, p, http.MethodPost, "/internal/v1/session-workspaces/material-import", nil, bytes.NewReader(raw), &result)
	if err == nil && result.State != "created" && result.State != "present" {
		err = ErrUnavailable
	}
	return result, err
}

// PrepareFork prepares a forked session workspace and copies non-project inputs/artifacts best-effort on the runner.
func (s *Service) PrepareFork(ctx context.Context, p iam.Principal, workspaceID, conversationID, sourceConversationID string) (Binding, error) {
	if err := authorize(p, workspaceID, conversationID); err != nil {
		return Binding{}, err
	}
	if sourceConversationID != "" {
		if err := authorize(p, workspaceID, sourceConversationID); err != nil {
			return Binding{}, err
		}
	}
	body := map[string]string{"workspaceId": workspaceID, "conversationId": conversationID}
	if sourceConversationID != "" && sourceConversationID != conversationID {
		body["sourceConversationId"] = sourceConversationID
	}
	payload, _ := json.Marshal(body)
	var value struct {
		SchemaVersion int    `json:"schemaVersion"`
		Path          string `json:"path"`
	}
	generation, err := s.request(ctx, p, http.MethodPost, "/internal/v1/session-workspaces/prepare", nil, bytes.NewReader(payload), &value)
	if err != nil {
		return Binding{}, err
	}
	if value.SchemaVersion != 1 {
		return Binding{}, ErrUnavailable
	}
	if value.Path == "" {
		value.Path = path.Join("/workspace/sessions", workspaceID, conversationID)
	}
	return Binding{WorkspaceID: workspaceID, ConversationID: conversationID, Path: value.Path, EnvironmentGeneration: generation}, nil
}
