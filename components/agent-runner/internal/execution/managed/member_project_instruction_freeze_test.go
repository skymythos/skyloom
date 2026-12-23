package managed

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	recordstest "github.com/SkyMythos-ai/fusion-harness/libraries/testkit/records"

	conversations "github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/agentconversation"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
)

func TestMemberQueuedAndRetriedNativeRunsIgnoreLaterProjectInstructions(t *testing.T) {
	for _, tc := range []struct {
		name, frozenContext, originalProjectInstruction string
	}{
		{name: "empty frozen sources", frozenContext: "", originalProjectInstruction: ""},
		{name: "old frozen project rule", frozenContext: "冻结项目规则 v1：旧项目约定", originalProjectInstruction: "旧项目约定"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			root, err := filepath.EvalSymlinks(root)
			if err != nil {
				t.Fatal(err)
			}
			store, err := conversations.Open(filepath.Join(root, "conversations"), "user-1")
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			backend, err := recordstest.New(recordstest.Config{Root: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			store.SetProjectMemoryBackend(backend)
			request := managedEngineTestRequest()
			request.RuntimeID, request.ActionMode = "codex", "automatic"
			request.InstructionContext = tc.frozenContext
			project := api.Project{ID: "project-a", UserID: "user-1", WorkspaceID: request.WorkspaceID, Name: "项目 A", RootPath: filepath.Join(root, "project-a"), Instructions: tc.originalProjectInstruction}
			if err := os.MkdirAll(project.RootPath, 0o750); err != nil {
				t.Fatal(err)
			}
			marshal := func(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }
			created, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.create", WorkspaceID: request.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "project-create", Value: marshal(project)})
			if err != nil {
				t.Fatal(err)
			}
			project = created.(api.Project)
			if _, err = store.ProjectOperation(t.Context(), api.Request{Operation: "project.memory.upsert", WorkspaceID: request.WorkspaceID, ProjectID: project.ID, IdempotencyKey: "memory-create", Value: marshal(api.ProjectMemory{ID: "memory-a", ProjectID: project.ID, Title: "背景", Content: "可信项目记忆"})}); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			conversation := api.Conversation{ID: request.ConversationID, UserID: "user-1", WorkspaceID: request.WorkspaceID, ProjectID: project.ID, Type: "agent_session", Title: "成员冻结测试", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
			if _, err = store.Prepare(t.Context(), conversation); err != nil {
				t.Fatal(err)
			}
			message := api.Message{ID: "source-message", ConversationID: conversation.ID, TurnID: request.TurnID, Role: "user", Text: "可信项目记忆", CreatedAt: now}
			turn := api.Turn{ID: request.TurnID, ConversationID: conversation.ID, WorkspaceID: request.WorkspaceID, UserID: "user-1", MessageID: message.ID, RequestSHA256: strings.Repeat("a", 64), Model: json.RawMessage(`{"gatewayId":"test","modelId":"test"}`), Instructions: &api.InstructionSnapshot{CapturedAt: now}, CreatedAt: now}
			if _, _, err = store.Accept(t.Context(), api.Accept{Conversation: conversation, Message: message, Turn: turn, Job: json.RawMessage(`{}`), InitialEvent: api.Event{Type: "turn.accepted", Data: json.RawMessage(`{"status":"queued"}`)}}, "accepted"); err != nil {
				t.Fatal(err)
			}
			// Prepare 会绑定项目主会话并推进版本，后续修改必须使用权威版本。
			currentProject, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.get", WorkspaceID: request.WorkspaceID, ProjectID: project.ID})
			if err != nil {
				t.Fatal(err)
			}
			project = currentProject.(api.Project)
			updateProject := func(text, key string) {
				project.Instructions = text
				updated, err := store.ProjectOperation(t.Context(), api.Request{Operation: "project.update", WorkspaceID: request.WorkspaceID, ProjectID: project.ID, IdempotencyKey: key, ExpectedRevision: project.Revision, Value: marshal(project)})
				if err != nil {
					t.Fatal(err)
				}
				project = updated.(api.Project)
			}
			var inputs []agentbotv1.RunRequest
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var input agentbotv1.RunRequest
				if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
					t.Error(err)
					return
				}
				inputs = append(inputs, input)
				_ = json.NewEncoder(w).Encode(agentbotv1.Event{Kind: "message", Text: "成员检查完成"})
				_ = json.NewEncoder(w).Encode(agentbotv1.Event{Kind: "completed"})
			})
			engine := newTestMemberEngine(NewSupervisorManagedEngine("user-1", root, nil), handler, 7)
			engine.conversations = store
			defer engine.Close()
			workspace := filepath.Join(root, "sessions", request.WorkspaceID, request.ConversationID)
			for index, latest := range []string{"排队后新增项目指令", "重试前再次修改项目指令"} {
				updateProject(latest, "update-"+string(rune('a'+index)))
				result := runMemberFixture(t, engine, request, workspace, "member-run-"+string(rune('a'+index)))
				if result.State != managedrole.StateCompleted {
					t.Fatalf("member run = %+v", result)
				}
				input := inputs[index]
				if strings.Contains(input.Context, latest) || !strings.Contains(input.Context, "可信项目记忆") || input.Prompt != request.Instruction {
					t.Fatalf("live project instruction leaked on run %d: prompt=%q context=%q", index, input.Prompt, input.Context)
				}
				if tc.frozenContext != "" && !strings.Contains(input.Context, tc.frozenContext) {
					t.Fatalf("frozen project rule lost: %q", input.Context)
				}
			}
		})
	}
}
