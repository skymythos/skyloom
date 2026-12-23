package workspaceagent_test

import (
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"testing"
	"time"
)

func TestSubmitTurnAcceptsMainProjectRoleRetryOnLegacyMainConversation(t *testing.T) {
	f := newThreadToolFixture(t)
	initial, err := f.app.SubmitTurn(t.Context(), f.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:    f.turn.WorkspaceID,
		ConversationID: f.turn.ConversationID,
		ProjectID:      "project-a",
		Text:           "需要优化 personal-development",
		IdempotencyKey: "seed-turn",
		ModelRef:       &workspaceagent.ModelRef{GatewayID: testModelLock.GatewayID, Model: testModelLock.LogicalModel},
	})
	if err != nil {
		t.Fatalf("seed SubmitTurn: %v", err)
	}
	lease, err := f.repo.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatalf("claim seed turn: %v", err)
	}
	lease, _, err = f.repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatalf("checkpoint seed turn: %v", err)
	}
	if _, _, err = f.repo.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}, FailureCode: "fixture"}); err != nil {
		t.Fatalf("fail seed turn: %v", err)
	}

	retryReq := workspaceagent.SubmitTurnRequest{
		WorkspaceID:    f.turn.WorkspaceID,
		ConversationID: f.turn.ConversationID,
		ProjectID:      "project-a",
		ProjectRole:    "main",
		RetryTurnID:    initial.Turn.ID,
		Text:           "需要优化 personal-development",
		IdempotencyKey: "retry-main-role",
		ModelRef:       &workspaceagent.ModelRef{GatewayID: testModelLock.GatewayID, Model: testModelLock.LogicalModel},
	}
	retried, err := f.app.SubmitTurn(t.Context(), f.principal, retryReq)
	if err != nil {
		t.Fatalf("retry with main role on legacy empty-role main conversation failed: %v", err)
	}
	if retried.Conversation.ProjectRole != "" || retried.Turn.RetrySourceTurnID != initial.Turn.ID {
		t.Fatalf("unexpected retry acceptance: convRole=%q retrySource=%q", retried.Conversation.ProjectRole, retried.Turn.RetrySourceTurnID)
	}

	replayed, err := f.app.SubmitTurn(t.Context(), f.principal, retryReq)
	if err != nil || replayed.Turn.ID != retried.Turn.ID || replayed.Message.ID != retried.Message.ID {
		t.Fatalf("replay with main role failed: %+v %v", replayed, err)
	}

	changed := retryReq
	changed.Text = "篡改重试文本"
	if _, err := f.app.SubmitTurn(t.Context(), f.principal, changed); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed replay text err=%v, want ErrIdempotencyConflict", err)
	}

	f.repo.Mu.Lock()
	f.repo.project.MainConversationID = "another-main"
	f.repo.Mu.Unlock()
	if _, err := f.app.SubmitTurn(t.Context(), f.principal, retryReq); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("non-main replay with main role err=%v, want ErrIdempotencyConflict", err)
	}
}

func TestSubmitTurnRejectsMainProjectRoleOnNonMainConversations(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *threadToolFixture) string
	}{
		{
			name: "wrong main conversation id",
			setup: func(f *threadToolFixture) string {
				f.repo.Mu.Lock()
				defer f.repo.Mu.Unlock()
				f.repo.project.MainConversationID = "another-main"
				return "main"
			},
		},
		{
			name: "thread conversation",
			setup: func(f *threadToolFixture) string {
				return "thread-a"
			},
		},
		{
			name: "discussion conversation",
			setup: func(f *threadToolFixture) string {
				discussion := workspaceagent.Conversation{
					ID:                    "discussion-conv",
					WorkspaceID:           "workspace-a",
					ProjectID:             "project-a",
					ProjectRole:           "discussion",
					UserID:                f.principal.SubjectID,
					Type:                  workspaceagent.ConversationTypeAgentSession,
					RuntimeID:             "codex",
					ActionMode:            workspaceagent.ActionModeAutomatic,
					ActionModeRevision:    1,
					AgentBotID:            "assistant",
					AgentBotRevision:      1,
					EnvironmentGeneration: 7,
				}
				if _, err := f.repo.PrepareConversation(t.Context(), discussion); err != nil {
					t.Fatal(err)
				}
				return discussion.ID
			},
		},
		{
			name: "quick chat without project",
			setup: func(f *threadToolFixture) string {
				quick := workspaceagent.Conversation{
					ID:                    "quick",
					WorkspaceID:           "workspace-a",
					UserID:                f.principal.SubjectID,
					Type:                  workspaceagent.ConversationTypeAgentSession,
					RuntimeID:             "codex",
					ActionMode:            workspaceagent.ActionModeAutomatic,
					ActionModeRevision:    1,
					AgentBotID:            "assistant",
					AgentBotRevision:      1,
					EnvironmentGeneration: 7,
				}
				if _, err := f.repo.PrepareConversation(t.Context(), quick); err != nil {
					t.Fatal(err)
				}
				return quick.ID
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newThreadToolFixture(t)
			convID := tc.setup(f)
			_, err := f.app.SubmitTurn(t.Context(), f.principal, workspaceagent.SubmitTurnRequest{
				WorkspaceID:    "workspace-a",
				ConversationID: convID,
				ProjectID:      "project-a",
				ProjectRole:    "main",
				Text:           "越权使用 main",
				IdempotencyKey: "reject-" + tc.name,
				ModelRef:       &workspaceagent.ModelRef{GatewayID: testModelLock.GatewayID, Model: testModelLock.LogicalModel},
			})
			if !errors.Is(err, workspaceagent.ErrConflict) {
				t.Fatalf("got err=%v, want ErrConflict", err)
			}
		})
	}

	if workspaceagent.CanBeLegacyProjectMain(workspaceagent.Conversation{}, "user-a") {
		t.Fatal("empty conversation must not qualify as legacy project main")
	}
	if got := workspaceagent.MapLegacyMainLookupError(workspaceagent.ErrNotFound); !errors.Is(got, workspaceagent.ErrConflict) {
		t.Fatalf("mapLegacyMainLookupError(ErrNotFound)=%v, want ErrConflict", got)
	}
	boom := errors.New("boom")
	if got := workspaceagent.MapLegacyMainLookupError(boom); !errors.Is(got, boom) {
		t.Fatalf("mapLegacyMainLookupError=%v, want %v", got, boom)
	}
	if got := workspaceagent.MapReplayRoleError(boom); !errors.Is(got, boom) {
		t.Fatalf("mapReplayRoleError=%v, want %v", got, boom)
	}
}

func TestPrepareConversationMainProjectRoleReplayCompatibility(t *testing.T) {
	f := newThreadToolFixture(t)
	_ = f.app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{})

	legacyReq := workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "workspace-a",
		ProjectID:      "project-a",
		IdempotencyKey: "prepare-legacy-main",
		RuntimeID:      "codex",
	}
	legacyDetail, err := f.app.PrepareConversation(t.Context(), f.principal, legacyReq)
	if err != nil || legacyDetail.Conversation.ProjectRole != "" {
		t.Fatalf("prepare legacy main: %+v %v", legacyDetail, err)
	}

	f.repo.Mu.Lock()
	f.repo.project.MainConversationID = legacyDetail.Conversation.ID
	f.repo.Mu.Unlock()

	withMainRole := legacyReq
	withMainRole.ProjectRole = "main"
	replayed, err := f.app.PrepareConversation(t.Context(), f.principal, withMainRole)
	if err != nil || replayed.Conversation.ID != legacyDetail.Conversation.ID {
		t.Fatalf("prepare replay with main role: %+v %v", replayed, err)
	}

	f.repo.Mu.Lock()
	f.repo.project.MainConversationID = "other-main"
	f.repo.Mu.Unlock()
	if _, err := f.app.PrepareConversation(t.Context(), f.principal, withMainRole); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("non-main replay with main role err=%v, want ErrConflict", err)
	}

	explicitMainReq := workspaceagent.PrepareConversationRequest{
		WorkspaceID:    "workspace-a",
		ProjectID:      "project-a",
		ProjectRole:    "main",
		IdempotencyKey: "prepare-explicit-main",
		RuntimeID:      "codex",
	}
	explicitDetail, err := f.app.PrepareConversation(t.Context(), f.principal, explicitMainReq)
	if err != nil || explicitDetail.Conversation.ProjectRole != "main" {
		t.Fatalf("prepare explicit main: %+v %v", explicitDetail, err)
	}
	emptyRoleReplay := explicitMainReq
	emptyRoleReplay.ProjectRole = ""
	if _, err := f.app.PrepareConversation(t.Context(), f.principal, emptyRoleReplay); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("explicit main replayed with empty role err=%v, want ErrConflict", err)
	}
}
