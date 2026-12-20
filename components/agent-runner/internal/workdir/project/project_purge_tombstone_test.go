package project

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestProjectPurgeRejectsLatePreparationOfErasedConversation(t *testing.T) {
	t.Parallel()
	s, p, root := projectPurgeAdmissionFixture(t)
	gate := &ProjectPurgeGate{}
	s.SetProjectPurgeWorkspace(&ProjectPurger{Root: root, Gate: gate, Quiesce: func(context.Context, conversations.ProjectPurgePlan) (func(), error) { return func() {}, nil }, PurgeNative: func(context.Context, string, string) error { return nil }, PurgeIDE: func(context.Context, string, string) error { return nil }})
	if _, err := s.ProjectOperation(t.Context(), api.Request{Operation: "project.purge", WorkspaceID: p.WorkspaceID, ProjectID: p.ID, ExpectedRevision: p.Revision, IdempotencyKey: "purge", Value: json.RawMessage(`{"confirmName":"project"}`)}); err != nil {
		t.Fatal(err)
	}
	handler := gate.Handler(NewProjectSessionWorkspaceHandler(root, "owner", ProjectDirectoryResolverForStore(s, root)), s)
	for _, id := range []string{"main", "new-conversation"} {
		request := httptest.NewRequest("POST", "/internal/v1/session-workspaces/prepare", strings.NewReader(`{"workspaceId":"workspace","conversationId":"`+id+`"}`))
		request.Header.Set("X-Forwarded-User", "owner")
		request.Header.Set("X-Fusion-Runtime-Generation", "1")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if id == "main" && response.Code == 200 || id != "main" && response.Code != 200 {
			t.Fatalf("%s prepare returned %d: %s", id, response.Code, response.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(root, "sessions", p.WorkspaceID, "main")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("purged session directory recreated: %v", err)
	}
	if _, err := s.Prepare(t.Context(), api.Conversation{ID: "main", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", RuntimeID: "pi", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 1}); err == nil {
		t.Fatal("purged conversation ID recreated as a standalone session")
	}
}
