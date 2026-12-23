package application

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	executionenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/environment"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestCloudSandboxIgnoresLegacyEnableFlagAndDisablesAllMachineRoutes(t *testing.T) {
	t.Setenv("FUSION_NATIVE_MACHINES_ENABLED", "true")
	t.Setenv("FUSION_MACHINE_DOWNLOAD_DIR", "/missing-machine-downloads")
	c := testCollabLayer()
	c.workspace.conversations.service = &conversationworkspace.Service{}
	c.workspace.application = &workspaceagent.Application{}
	mux := http.NewServeMux()
	if err := configureCloudSandbox(mux, c); err != nil {
		t.Fatal(err)
	}
	paths := append([]string{"/api/v1/machines-list", "/api/v1/machines-create", "/api/v1/machines-reset", "/api/v1/machines-revoke", "/api/v1/machines-key"}, "/api/v1/machines/connect", "/api/v1/machines/status", "/api/v1/machines/call", "/downloads/fusion-machine/manifest.json",
		"/internal/memory/projects/list", "/internal/memory/projects/apply", "/internal/v1/agent-session-mcp/old")
	for _, path := range paths {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			response := httptest.NewRecorder()
			mux.ServeHTTP(response, httptest.NewRequest(method, path, nil))
			if response.Code != http.StatusGone {
				t.Fatalf("%s %s returned %d", method, path, response.Code)
			}
		}
	}
	if c.workspace.application.ValidateRuntimeTarget == nil || c.workspace.application.ValidateProjectTarget == nil {
		t.Fatal("cloud assembly did not preserve binding checks or enabled a machine")
	}
}

func TestCloudSandboxPreservesHistoricalMachineBinding(t *testing.T) {
	t.Parallel()
	bindings := &integrationBindings{values: map[string]executionenvironment.Binding{}}
	principal := iam.Principal{SubjectID: integrationOwner, WorkspaceIDs: []string{integrationWorkspace}}
	if err := bindings.Bind(t.Context(), principal.SubjectID, "project", "old-project", executionenvironment.Binding{WorkspaceID: integrationWorkspace, MachineID: integrationMachine}); err != nil {
		t.Fatal(err)
	}
	bridge := &cloudWorkspaceGuard{router: &executionenvironment.Router{Store: bindings}}
	request := api.Request{Operation: "accept", WorkspaceID: integrationWorkspace, Accept: &api.Accept{Conversation: api.Conversation{ID: "new-conversation", UserID: principal.SubjectID, WorkspaceID: integrationWorkspace, ProjectID: "old-project"}}}
	if err := bridge.ValidateConversation(t.Context(), principal, request); !errors.Is(err, conversationworkspace.ErrUnavailable) {
		t.Fatalf("old project routed to cloud: %v", err)
	}
	if _, bound, _ := bindings.Get(t.Context(), principal.SubjectID, "conversation", "new-conversation"); bound {
		t.Fatal("failed local accept wrote a new binding")
	}
	request.Accept.Conversation.ProjectID = "cloud-project"
	err := bridge.ValidateConversation(t.Context(), principal, request)
	if err != nil {
		t.Fatalf("cloud target err=%v", err)
	}
	if _, bound, _ := bindings.Get(t.Context(), principal.SubjectID, "conversation", "new-conversation"); !bound {
		t.Fatal("cloud conversation did not persist its binding")
	}
}
