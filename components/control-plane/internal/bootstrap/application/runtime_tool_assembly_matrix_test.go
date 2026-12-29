package application

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/runtimebridge"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

type matrixSnapshotReader struct{ sha string }

func (r matrixSnapshotReader) CreateSnapshot(context.Context, iam.Principal, personalmemory.CreateSnapshotRequest) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{ID: "snapshot", SHA256: r.sha}, nil
}

func (r matrixSnapshotReader) GetSnapshot(context.Context, iam.Principal, string) (personalmemory.Snapshot, error) {
	return personalmemory.Snapshot{ID: "snapshot", SHA256: r.sha}, nil
}

type matrixCollabService struct{}

func (matrixCollabService) Discover(context.Context, iam.Principal, string, string) ([]collaboration.AgentSummary, error) {
	return nil, nil
}
func (matrixCollabService) RecommendByMainAgent(context.Context, iam.Principal, collaboration.RecommendRequest) (collaboration.Recommendation, error) {
	return collaboration.Recommendation{}, nil
}
func (matrixCollabService) Delegate(context.Context, iam.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	return collaboration.InvocationResult{}, nil
}
func (matrixCollabService) Poll(context.Context, iam.Principal, collaboration.InvocationRequest) (collaboration.InvocationResult, error) {
	return collaboration.InvocationResult{}, nil
}

type matrixCapBridge struct {
	servers []string
	tools   []agentruntime.RuntimeTool
}

func (b *matrixCapBridge) Open(_ context.Context, _ iam.Principal, scope, _, _ string, tools []agentruntime.RuntimeTool) (native.MCPServer, func(), error) {
	b.servers = append(b.servers, scope)
	b.tools = append(b.tools, tools...)
	return native.MCPServer{Name: "skymythos-platform"}, func() {}, nil
}

func assertUniqueValidTools(t *testing.T, entrypoint string, tools []agentruntime.RuntimeTool, required ...string) {
	t.Helper()
	seen := make(map[string]bool, len(tools))
	for _, tool := range tools {
		name := tool.Definition().ProviderName()
		if seen[name] {
			t.Fatalf("%s exposed duplicate tool %s", entrypoint, name)
		}
		if strings.HasPrefix(name, "fusion_") {
			t.Fatalf("%s exposed legacy fusion_ tool %s", entrypoint, name)
		}
		seen[name] = true
	}
	for _, want := range required {
		if !seen[want] {
			t.Fatalf("%s missing expected tool %s (got %v)", entrypoint, want, mapKeys(seen))
		}
	}
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestProductionRuntimeToolAssemblyMatrixHasNoDuplicatesOrLegacyFusionPrefixes(t *testing.T) {
	t.Parallel()
	t.Run("skybot-local-capabilities", verifySkybotLocalCapabilitiesAssembly)
	t.Run("web-platform-assistant", verifyWebAssistantAssembly)
	t.Run("im-platform-assistant", verifyIMAssistantAssembly)
	t.Run("role-auto-coordinator", verifyRoleAutoCoordinatorAssembly)
}

func verifySkybotLocalCapabilitiesAssembly(t *testing.T) {
	t.Helper()
	f := newNativeToolsFixture(t)
	ws := f.principal.WorkspaceIDs[0]
	proposals, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	collabTools, err := runtimebridge.New(matrixCollabService{})
	if err != nil {
		t.Fatal(err)
	}
	consoleOps := &consoleAssetOperations{bridge: f.operations.platformOperationBridge, proposals: proposals}
	nativeOps := newNativePlatformOperationTools(consoleOps, f.principals, f.operations, &stubSkybotCapMgr{})
	sources, err := chatInstructionResolver{personal: f.identity, skills: systemSkillsFixture{}}.ResolveInstructions(t.Context(), f.principal, ws, workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatal(err)
	}
	repo := &localNativeTestRepo{MemoryRepository: chattest.NewMemoryRepository()}
	accepted := newRunningLocalTurn(t, repo, ws, f.principal.SubjectID, sources)
	bridge := &matrixCapBridge{}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repo, Runtime: &platformAssistantRuntimeFixture{}, Principals: f.principals,
		PersonalMemory: matrixSnapshotReader{sha: strings.Repeat("a", 64)}, Models: stubWorkspaceModels{},
		SessionCapabilities: bridge, Proposals: proposals, CollaborationTools: collabTools,
		AssistantOperations: nativeOps, WorkerID: "matrix-skybot",
	})
	if err != nil {
		t.Fatal(err)
	}
	servers, _, closeCap, err := worker.LocalCapabilities(t.Context(), f.principal,
		native.RunRequest{WorkspaceID: ws, ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID},
		api.Accept{
			Conversation: api.Conversation{ID: accepted.Conversation.ID, UserID: f.principal.SubjectID, WorkspaceID: ws, Type: string(workspaceagent.ConversationTypeAgentSession), AgentBotID: "assistant"},
			Turn:         api.Turn{ID: accepted.Turn.ID, UserID: f.principal.SubjectID, WorkspaceID: ws, ConversationID: accepted.Conversation.ID, Status: "running", Instructions: accepted.Turn.Instructions},
		},
	)
	if err != nil {
		t.Fatalf("LocalCapabilities failed: %v", err)
	}
	defer closeCap()
	for _, server := range servers {
		if strings.HasPrefix(server.Name, "fusion-") {
			t.Fatalf("legacy fusion- MCP server exposed: %s", server.Name)
		}
	}
	assertUniqueValidTools(t, "skybot-local-capabilities", bridge.tools,
		"skymythos_ask_user__v1", "skymythos_ui_present__v1",
		"skybot_capability_search__v1", "role_agent_members__v1", "platform_operations_search__v1",
	)
	for _, tool := range bridge.tools {
		if tool.Definition().ProviderName() == "system_skill_read__v1" {
			t.Fatal("skybot-local-capabilities without installed skills must not expose system_skill_read__v1 after platform-docs removal")
		}
	}
}

func verifyWebAssistantAssembly(t *testing.T) {
	t.Helper()
	f := newNativeToolsFixture(t)
	ws := f.principal.WorkspaceIDs[0]
	proposals, err := workspaceagent.NewProposalService(chattest.NewMemoryProposalRepository())
	if err != nil {
		t.Fatal(err)
	}
	consoleOps := &consoleAssetOperations{bridge: f.operations.platformOperationBridge, proposals: proposals}
	sources, err := chatInstructionResolver{personal: f.identity, skills: systemSkillsFixture{}}.ResolveInstructions(t.Context(), f.principal, ws, workspaceagent.ConversationTypeAssistantChat)
	if err != nil {
		t.Fatal(err)
	}
	repo := chattest.NewMemoryRepository()
	service, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 64)
	if _, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: ws, UserID: f.principal.SubjectID, Text: "列出操作", IdempotencyKey: "matrix-web",
		ConversationType:         workspaceagent.ConversationTypeAssistantChat,
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: sha,
		Model:        workspaceagent.ModelLock{ProviderID: "platform", GatewayID: "managed", GatewayRevision: 1, CredentialRevision: 1, ModelID: "gpt", LogicalModel: "gpt", Protocol: "openai-responses", BaseURL: "https://models.example"},
		Instructions: &workspaceagent.InstructionSnapshot{CapturedAt: time.Now().UTC(), Sources: sources},
	}); err != nil {
		t.Fatal(err)
	}
	runtime := &platformAssistantRuntimeFixture{result: agentruntime.RuntimeResult{Text: "ok"}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		Repository: repo, Runtime: runtime, Principals: f.principals,
		PersonalMemory: matrixSnapshotReader{sha: sha},
		Models: platformAssistantModelsFixture{
			model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: "https://models.example", APIKey: "secret", Model: "gpt", Capabilities: modelv1.Capabilities{ContextWindowTokens: 128000, MaxOutputTokens: 1024}},
		},
		Proposals: proposals, AssistantOperations: newNativePlatformOperationTools(consoleOps, f.principals, f.operations),
		WorkerID: "matrix-web-assistant", LeaseTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	processed, err := worker.ProcessOne(t.Context())
	if err != nil || !processed || !runtime.called {
		t.Fatalf("web assistant ProcessOne processed=%v called=%v err=%v", processed, runtime.called, err)
	}
	assertUniqueValidTools(t, "web-platform-assistant", runtime.request.AdditionalTools,
		"system_skill_read__v1", "skymythos_ui_present__v1", "platform_operations_search__v1", "prepare_employee_create__v1",
	)
}

func verifyIMAssistantAssembly(t *testing.T) {
	t.Helper()
	assistant, _, _ := newAssistantFixture(t, &platformAssistantRuntimeFixture{})
	tools, err := assistant.tools("user-1", "workspace-a", "req-1")
	if err != nil {
		t.Fatal(err)
	}
	assertUniqueValidTools(t, "im-platform-assistant", tools,
		"platform_operations_search__v1", "platform_operation_describe__v1", "platform_operation_invoke__v1",
	)
	for _, tool := range tools {
		if tool.Definition().ProviderName() == "system_skill_read__v1" {
			t.Fatal("im-platform-assistant must not expose system_skill_read__v1 after platform-docs removal")
		}
	}
	for _, def := range platformOperationToolDefinitions() {
		if def.ProviderName() == "system_skill_read__v1" {
			t.Fatal("shared platformOperationToolDefinitions must not include system_skill_read")
		}
	}
}

func verifyRoleAutoCoordinatorAssembly(t *testing.T) {
	t.Helper()
	runtime := &roleAutoRuntime{learning: &employeelearning.Service{}}
	tools, err := runtime.tools(iam.Principal{SubjectID: "u1", WorkspaceIDs: []string{"w1"}}, collaborationrun.Root{ID: "r1", WorkspaceID: "w1"}, collaborationrun.CoordinatorActivation{InvocationID: "inv1"})
	if err != nil {
		t.Fatal(err)
	}
	assertUniqueValidTools(t, "role-auto-coordinator", tools,
		"skymythos_role_members__v1", "skymythos_role_delegate__v1", "skymythos_role_search__v1",
		"skymythos_role_ensure_member__v1", "skymythos_employee_methods__v1", "skymythos_employee_apply_method__v1",
	)
}
