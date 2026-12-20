package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestReconcileThreadPassResumesInjectsFreshCredentialsAndEnforcesPrincipalAccess(t *testing.T) {
	t.Parallel()
	pg, _, ws, user := newPostgresFixture(t, "thread-pass-resume")
	claim := api.ThreadPassResumeClaim{
		State: api.ThreadPassState{
			TurnID:          "turn-thread-1",
			ConversationID:  "thread-conv-1",
			WorkspaceID:     ws,
			CurrentPass:     2,
			CompletedPasses: 1,
			MaxPasses:       3,
			NativeSessionID: "native-1",
			LastTaskStatus:  "continue",
			ResumePending:   true,
			Fence:           9,
		},
		Conversation: api.Conversation{
			ID:                    "thread-conv-1",
			UserID:                user,
			WorkspaceID:           ws,
			Type:                  string(workspaceagent.ConversationTypeAgentSession),
			RuntimeID:             "codex",
			ThreadID:              "thread-conv-1",
			ActionMode:            string(workspaceagent.ActionModeAutomatic),
			ActionModeRevision:    1,
			EnvironmentGeneration: 1,
		},
		Turn: api.Turn{
			ID:             "turn-thread-1",
			ConversationID: "thread-conv-1",
			WorkspaceID:    ws,
			UserID:         user,
			MessageID:      "msg-1",
			Status:         "running",
			Revision:       3,
			RequestSHA256:  "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		},
		Message: api.Message{
			ID:             "msg-1",
			ConversationID: "thread-conv-1",
			TurnID:         "turn-thread-1",
			Role:           "user",
			Text:           "继续执行并自检",
		},
	}

	var startedOps []api.Request
	var cancelled []api.Request
	detailData, _ := json.Marshal(workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "thread-conv-1", UserID: user, WorkspaceID: ws, Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "codex", ActionMode: workspaceagent.ActionModeAutomatic},
		Turns:        []workspaceagent.Turn{{ID: "turn-thread-1", ConversationID: "thread-conv-1", WorkspaceID: ws, UserID: user, Status: workspaceagent.TurnRunning, Revision: 3}},
	})

	localRepo := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{
		PostgresRepository: pg,
		Prepare: func(_ context.Context, q workspaceagent.AcceptRequest) (native.RunRequest, error) {
			return native.RunRequest{
				WorkspaceID:       q.Conversation.WorkspaceID,
				ConversationID:    q.Conversation.ID,
				TurnID:            q.Turn.ID,
				RuntimeID:         q.Conversation.RuntimeID,
				RuntimeGeneration: 7,
				Prompt:            q.Message.Text,
				ActionMode:        string(workspaceagent.ActionModeAutomatic),
				Model:             native.Model{Protocol: "openai-responses", BaseURL: "https://gateway", APIKey: "fresh-ephemeral-key", ModelID: "m"},
			}, nil
		},
		Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
			switch q.Operation {
			case "locate", "binding":
				raw, _ := json.Marshal(claim.Conversation)
				return api.Response{Data: raw}, nil
			case "get":
				return api.Response{Data: detailData}, nil
			case api.OperationThreadPassResumeClaim:
				raw, _ := json.Marshal([]api.ThreadPassResumeClaim{claim})
				return api.Response{Data: raw}, nil
			case api.OperationThreadPassResumeStart:
				startedOps = append(startedOps, q)
				state := claim.State
				state.ResumePending = false
				state.ResumeCount = 1
				raw, _ := json.Marshal(state)
				return api.Response{Data: raw}, nil
			case "cancel":
				cancelled = append(cancelled, q)
				raw, _ := json.Marshal(map[string]any{"turn": workspaceagent.Turn{ID: q.TurnID, Status: "canceled"}})
				return api.Response{Data: raw}, nil
			default:
				return api.Response{}, errors.New("unexpected operation: " + q.Operation)
			}
		}),
	})
	service, _ := workspaceagent.New(localRepo)
	contexts, _ := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}})
	app, err := workspaceagent.NewApplication(service, contexts, workerModelResolver{})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 权限撤销的 Principal 禁止恢复并主动收敛取消原 Turn。
	revoked := identity.Principal{SubjectID: user, WorkspaceIDs: []string{"other-workspace"}}
	if err := app.ReconcileThreadPassResumes(t.Context(), revoked); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("expected ErrForbidden for revoked workspace access, got %v", err)
	}
	if len(startedOps) != 0 || len(cancelled) != 1 || cancelled[0].TurnID != claim.Turn.ID {
		t.Fatalf("revoked principal started or failed to cancel: started=%d cancelled=%+v", len(startedOps), cancelled)
	}

	// 2. 有效 Principal 复验后注入新鲜短租约凭据并发起 start。
	authorized := identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}
	if err := app.ReconcileThreadPassResumes(t.Context(), authorized); err != nil {
		t.Fatalf("unexpected error for authorized resume: %v", err)
	}
	if len(startedOps) != 1 {
		t.Fatalf("expected 1 start operation, got %d", len(startedOps))
	}
	var startPayload api.ThreadPassResumeStart
	if json.Unmarshal(startedOps[0].Value, &startPayload) != nil || startPayload.Fence != 9 {
		t.Fatalf("missing fence in start request: %s", startedOps[0].Value)
	}
	if startedOps[0].Native == nil || startedOps[0].Native.Model.APIKey != "fresh-ephemeral-key" {
		t.Fatalf("fresh credentials were not injected: %+v", startedOps[0].Native)
	}
}
