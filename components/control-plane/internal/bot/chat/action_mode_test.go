package workspaceagent_test

import (
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	"sync"
	"testing"
)

func TestEffectiveActionModeUsesMostRestrictiveBoundary(t *testing.T) {
	cases := []struct {
		requested workspaceagent.ActionMode
		maximum   workspaceagent.ActionMode
		want      workspaceagent.ActionMode
	}{
		{workspaceagent.ActionModeConfirmEach, workspaceagent.ActionModeAutomatic, workspaceagent.ActionModeConfirmEach},
		{workspaceagent.ActionModeSmartApproval, workspaceagent.ActionModeSmartApproval, workspaceagent.ActionModeSmartApproval},
		{workspaceagent.ActionModeAutomatic, workspaceagent.ActionModeSmartApproval, workspaceagent.ActionModeSmartApproval},
	}
	for _, test := range cases {
		if got := workspaceagent.EffectiveActionMode(test.requested, test.maximum); got != test.want {
			t.Fatalf("EffectiveActionMode(%q, %q) = %q, want %q", test.requested, test.maximum, got, test.want)
		}
	}
}

func TestActionModeServicePersistsDefaultsAndConversationOverrideWithCAS(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, err := workspaceagent.NewActionModeService(repository)
	if err != nil {
		t.Fatal(err)
	}
	repository.Conversations["conversation-a"] = workspaceagent.Conversation{ID: "conversation-a", UserID: "user-a", WorkspaceID: "workspace-a", ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1}

	settings, err := service.Settings(t.Context(), "user-a", "workspace-a", "conversation-a")
	if err != nil || settings.UserDefault.Mode != workspaceagent.ActionModeSmartApproval || settings.WorkspaceMaximum.Mode != workspaceagent.ActionModeAutomatic || settings.EffectiveMode != workspaceagent.ActionModeSmartApproval {
		t.Fatalf("default Settings() = %#v, %v", settings, err)
	}
	settings, err = service.Update(t.Context(), "user-a", workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", Scope: workspaceagent.ActionModeScopeWorkspaceMaximum, Mode: workspaceagent.ActionModeConfirmEach, ExpectedRevision: 0})
	if err != nil || settings.EffectiveMode != workspaceagent.ActionModeConfirmEach || !settings.LimitedByWorkspace {
		t.Fatalf("workspace Update() = %#v, %v", settings, err)
	}
	settings, err = service.Update(t.Context(), "user-a", workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Scope: workspaceagent.ActionModeScopeConversation, Mode: workspaceagent.ActionModeAutomatic, ExpectedRevision: 1})
	if err != nil || settings.Conversation == nil || settings.Conversation.Revision != 2 || settings.EffectiveMode != workspaceagent.ActionModeConfirmEach {
		t.Fatalf("conversation Update() = %#v, %v", settings, err)
	}
	_, err = service.Update(t.Context(), "user-a", workspaceagent.UpdateActionModeRequest{WorkspaceID: "workspace-a", ConversationID: "conversation-a", Scope: workspaceagent.ActionModeScopeConversation, Mode: workspaceagent.ActionModeSmartApproval, ExpectedRevision: 1})
	if !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("stale Update() error = %v, want conflict", err)
	}
}

func TestMessageActionModeCommitsWithAcceptance(t *testing.T) {
	t.Run("memory", func(t *testing.T) { checkMessageActionMode(t, chattest.NewMemoryRepository(), "workspace-a", "user-a") })
	t.Run("postgres", func(t *testing.T) {
		repo, _, workspace, user := newPostgresFixture(t, "message-mode")
		checkMessageActionMode(t, repo, workspace, user)
	})
}

func checkMessageActionMode(t *testing.T, repo interface {
	workspaceagent.Repository
	workspaceagent.ActionModeRepository
}, workspace, user string) {
	t.Helper()
	service, _ := workspaceagent.New(repo)
	modes, _ := workspaceagent.NewActionModeService(repo)
	q := workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAssistantChat, ActionMode: workspaceagent.ActionModeConfirmEach}
	first, err := service.StartTurn(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetTurnActionMode(t.Context(), "00000000-0000-4000-8000-000000000099", workspace, first.Conversation.ID, first.Turn.ID); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign turn mode: %v", err)
	}
	q.ConversationID, q.IdempotencyKey, q.Text, q.ActionMode = first.Conversation.ID, "second", "second", workspaceagent.ActionModeAutomatic
	second, err := service.StartTurn(t.Context(), q)
	if err != nil || second.Conversation.ActionMode != workspaceagent.ActionModeAutomatic || second.Conversation.ActionModeRevision != 2 {
		t.Fatalf("second: %+v %v", second, err)
	}
	settings, err := modes.SettingsForTurn(t.Context(), user, workspace, q.ConversationID, first.Turn.ID)
	if err != nil || settings.EffectiveMode != workspaceagent.ActionModeConfirmEach {
		t.Fatalf("queued first gained permission: %+v %v", settings, err)
	}
	q.ActionMode = workspaceagent.ActionModeSmartApproval
	if _, err = service.StartTurn(t.Context(), q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("same key changed mode: %v", err)
	}
	q.ActionMode = workspaceagent.ActionModeAutomatic
	if replay, err := service.StartTurn(t.Context(), q); err != nil || replay.Turn.ID != second.Turn.ID {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	q.IdempotencyKey, q.RetryTurnID, q.ActionMode = "rejected", first.Turn.ID, workspaceagent.ActionModeConfirmEach
	if _, err = service.StartTurn(t.Context(), q); !errors.Is(err, workspaceagent.ErrConflict) {
		t.Fatalf("invalid retry: %v", err)
	}
	q.IdempotencyKey, q.RetryTurnID, q.ActionMode = "inherited", "", ""
	inherited, err := service.StartTurn(t.Context(), q)
	if err != nil || inherited.Conversation.ActionMode != workspaceagent.ActionModeAutomatic || inherited.Conversation.ActionModeRevision != 2 || workspaceagent.AcceptedActionModeForTest(inherited.Events[0]) != workspaceagent.ActionModeAutomatic {
		t.Fatalf("failed request or omitted mode changed policy: %+v %v", inherited, err)
	}
	if _, err = repo.UpdateWorkspaceActionMode(t.Context(), workspace, workspaceagent.ActionModeSmartApproval, 0); err != nil {
		t.Fatal(err)
	}
	settings, err = modes.SettingsForTurn(t.Context(), user, workspace, q.ConversationID, second.Turn.ID)
	if err != nil || settings.EffectiveMode != workspaceagent.ActionModeSmartApproval || !settings.LimitedByWorkspace {
		t.Fatalf("workspace cap: %+v %v", settings, err)
	}
	if err = workspaceagent.ValidateSubmissionReplay(t.Context(), user, workspaceagent.SubmitTurnRequest{WorkspaceID: workspace, ConversationID: first.Conversation.ID, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: first.Message.Text, ActionMode: workspaceagent.ActionModeConfirmEach, WorkMode: workspaceagent.WorkModeDefault}, workspaceagent.Acceptance{Conversation: second.Conversation, Turn: first.Turn, Message: first.Message, Events: first.Events}, false); err != nil {
		t.Fatalf("historical mode replay: %v", err)
	}
}

func TestLegacyActionModeAcceptanceReplays(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		repo := chattest.NewMemoryRepository()
		checkLegacyActionModeReplay(t, repo, "workspace-a", "user-a", func(a workspaceagent.Acceptance) {
			key := chattest.AcceptanceKey(a.Job.WorkspaceID, a.Job.UserID, a.Job.IdempotencyKey)
			repo.Mu.Lock()
			legacy := repo.Acceptances[key]
			legacy.Events[0].Data = []byte(`{"status":"queued"}`)
			repo.Acceptances[key] = legacy
			repo.Mu.Unlock()
		})
	})
	t.Run("postgres", func(t *testing.T) {
		repo, pool, workspace, user := newPostgresFixture(t, "legacy-mode")
		checkLegacyActionModeReplay(t, repo, workspace, user, func(a workspaceagent.Acceptance) {
			if _, err := pool.Exec(t.Context(), `UPDATE workspace_agent_events SET payload='{"status":"queued"}' WHERE turn_id=$1 AND type='turn.accepted'`, a.Turn.ID); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func checkLegacyActionModeReplay(t *testing.T, repo workspaceagent.Repository, workspace, user string, removeSnapshot func(workspaceagent.Acceptance)) {
	t.Helper()
	service, _ := workspaceagent.New(repo)
	q := workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, Text: "legacy", IdempotencyKey: "legacy", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAssistantChat, ActionMode: workspaceagent.ActionModeConfirmEach}
	a, err := service.StartTurn(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	if oldDigest := workspaceagent.RequestDigest(workspace, user, "", q.Text, "", "", "", workspaceagent.ConversationTypeAssistantChat, "", workspaceagent.WorkModeDefault, nil, nil); a.Turn.RequestSHA256 != oldDigest {
		t.Fatalf("changed legacy digest: %s != %s", a.Turn.RequestSHA256, oldDigest)
	}
	removeSnapshot(a)
	if replay, err := service.StartTurn(t.Context(), q); err != nil || replay.Turn.ID != a.Turn.ID {
		t.Fatalf("legacy replay: %+v %v", replay, err)
	}
	q.ActionMode = workspaceagent.ActionModeAutomatic
	if _, err := service.StartTurn(t.Context(), q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("legacy changed mode: %v", err)
	}
}

func TestApplicationMessageActionModeAndRejectedPermissions(t *testing.T) {
	app, _, repo, principal := questionApplication(t)
	first, err := app.SubmitTurn(t.Context(), principal, workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", Text: "first", IdempotencyKey: "mode-first", ActionMode: workspaceagent.ActionModeSmartApproval})
	if err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.SubmitTurnRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, Text: "next", IdempotencyKey: "mode-second", ActionMode: workspaceagent.ActionModeAutomatic}
	second, err := app.SubmitTurn(t.Context(), principal, q)
	if err != nil || second.Conversation.ActionMode != workspaceagent.ActionModeAutomatic {
		t.Fatalf("existing mode change: %+v %v", second, err)
	}
	q.ActionMode = workspaceagent.ActionModeConfirmEach
	if _, err = app.SubmitTurn(t.Context(), principal, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("changed replay: %v", err)
	}
	q.IdempotencyKey, q.WorkspaceID = "forbidden", "workspace-other"
	if _, err = app.SubmitTurn(t.Context(), principal, q); !errors.Is(err, workspaceagent.ErrForbidden) {
		t.Fatalf("permission: %v", err)
	}
	c, err := repo.GetConversationBinding(t.Context(), principal.SubjectID, first.Conversation.ID)
	if err != nil || c.ActionMode != workspaceagent.ActionModeAutomatic || c.ActionModeRevision != 2 {
		t.Fatalf("rejection mutated mode: %+v %v", c, err)
	}
}

func TestConcurrentMessageActionModesShareIdempotency(t *testing.T) {
	t.Run("memory", func(t *testing.T) {
		checkConcurrentMessageActionModes(t, chattest.NewMemoryRepository(), "workspace-a", "user-a")
	})
	t.Run("postgres", func(t *testing.T) {
		repo, _, workspace, user := newPostgresFixture(t, "mode-race")
		checkConcurrentMessageActionModes(t, repo, workspace, user)
	})
}

func checkConcurrentMessageActionModes(t *testing.T, repo workspaceagent.Repository, workspace, user string) {
	t.Helper()
	service, _ := workspaceagent.New(repo)
	q := workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, Text: "first", IdempotencyKey: "first", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock, ConversationType: workspaceagent.ConversationTypeAssistantChat, ActionMode: workspaceagent.ActionModeConfirmEach}
	first, err := service.StartTurn(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	q.ConversationID, q.IdempotencyKey = first.Conversation.ID, "same-key"
	type result struct {
		accepted workspaceagent.Acceptance
		err      error
	}
	results, start := make(chan result, 2), make(chan struct{})
	var wg sync.WaitGroup
	for _, mode := range []workspaceagent.ActionMode{workspaceagent.ActionModeAutomatic, workspaceagent.ActionModeSmartApproval} {
		wg.Go(func() {
			candidate := q
			candidate.ActionMode = mode
			<-start
			a, err := service.StartTurn(t.Context(), candidate)
			results <- result{a, err}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	var winner workspaceagent.Acceptance
	conflicts := 0
	for got := range results {
		if errors.Is(got.err, workspaceagent.ErrIdempotencyConflict) {
			conflicts++
			continue
		}
		if got.err != nil {
			t.Fatal(got.err)
		}
		winner = got.accepted
	}
	detail, err := repo.GetConversation(t.Context(), user, workspace, first.Conversation.ID)
	if err != nil || conflicts != 1 || len(detail.Turns) != 2 || detail.Conversation.ActionMode != winner.Conversation.ActionMode || detail.Conversation.ActionModeRevision != 2 {
		t.Fatalf("concurrent outcome: conflicts=%d winner=%+v detail=%+v %v", conflicts, winner.Conversation, detail, err)
	}
}
