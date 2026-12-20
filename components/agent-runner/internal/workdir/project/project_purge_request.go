package project

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
)

func projectFileRequest(w http.ResponseWriter, r *http.Request) (sessionWorkspaceRequest, error) {
	query := r.URL.Query()
	target := sessionWorkspaceRequest{WorkspaceID: query.Get("workspaceId"), ProjectID: query.Get("projectId"), ConversationID: query.Get("conversationId")}
	if r.Method == http.MethodPost {
		content, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSessionFileEditBody))
		if err != nil {
			return target, err
		}
		r.Body = io.NopCloser(bytes.NewReader(content))
		target = sessionWorkspaceRequest{}
		if json.Unmarshal(content, &target) != nil {
			return target, conversations.ErrInvalid
		}
	}
	for _, id := range []string{target.WorkspaceID, target.ProjectID, target.ConversationID} {
		if id != "" && !validSessionIdentifier(id) {
			return target, conversations.ErrInvalid
		}
	}
	return target, nil
}

func projectFileRequestScope(ctx context.Context, store ConversationProjects, target sessionWorkspaceRequest) (projectPurgeScope, error) {
	scope := projectPurgeScope{workspace: target.WorkspaceID, project: target.ProjectID}
	if store != nil && target.ConversationID != "" {
		binding, err := store.Binding(ctx, target.WorkspaceID, target.ConversationID)
		if err != nil && !errors.Is(err, conversations.ErrNotFound) {
			return scope, err
		}
		if err == nil {
			if target.ProjectID != "" && target.ProjectID != binding.ProjectID {
				return scope, conversations.ErrConflict
			}
			scope.project = binding.ProjectID
		}
	}
	if scope.project == "" {
		scope.conversation = target.ConversationID
	}
	return scope, nil
}

// verifyProjectFileScope 防止尚未绑定的会话在 HTTP 准入后被绑定项目，进而使用另一个项目的目录。
func verifyProjectFileScope(ctx context.Context, workspace, project, conversation string) error {
	admitted, gated := ctx.Value(projectPurgeScopeKey{}).(projectPurgeScope)
	if !gated {
		return nil
	}
	actual := projectPurgeScope{workspace: workspace, project: project}
	if project == "" {
		actual.conversation = conversation
	}
	if actual != admitted {
		return conversations.ErrConflict
	}
	return nil
}
