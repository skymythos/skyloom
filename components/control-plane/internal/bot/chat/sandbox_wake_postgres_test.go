package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
)

func TestSandboxWakeStorePostgresFIFOAndAssistantOnly(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "sandbox-wake-store")
	pg.AssistantOnly = true

	store, err := workspaceagent.NewSandboxWakeStore(pg.PoolForTest())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

	first := newTestWakeRecord("wake-1", user, ws, "chat-a", "msg-1", "k1", true, now)
	first.ChannelBotName = "  「Yolo」\n"
	second := newTestWakeRecord("wake-2", user, ws, "chat-a", "msg-2", "k2", false, now.Add(time.Second))
	third := newTestWakeRecord("wake-3", user, ws, "chat-b", "msg-3", "k3", true, now.Add(2*time.Second))

	for _, rec := range []workspaceagent.WakeIntakeRecord{first, second, third} {
		if _, err := store.InsertIntake(t.Context(), rec); err != nil {
			t.Fatalf("insert %s: %v", rec.ID, err)
		}
	}
	dup, err := store.InsertIntake(t.Context(), first)
	if err != nil || dup.ID != first.ID || dup.ChannelBotName != "Yolo" {
		t.Fatalf("idempotent insert = (%#v, %v)", dup, err)
	}
	byKey, err := store.FindIntakeByIdempotency(t.Context(), user, ws, "k1")
	if err != nil || byKey.ChannelBotName != "Yolo" {
		t.Fatalf("FindIntakeByIdempotency = (%#v, %v)", byKey, err)
	}
	byConv, err := store.ListConversationIntakes(t.Context(), user, ws, "chat-a")
	if err != nil || len(byConv) != 2 || byConv[0].ChannelBotName != "Yolo" || byConv[1].ChannelBotName != "" {
		t.Fatalf("ListConversationIntakes = (%#v, %v)", byConv, err)
	}
	conflict := first
	conflict.RequestSHA256 = "different-digest"
	if _, err := store.InsertIntake(t.Context(), conflict); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("expected ErrIdempotencyConflict, got %v", err)
	}

	var leaked int
	if err := pg.PoolForTest().QueryRow(t.Context(), `SELECT count(*) FROM workspace_chat_conversations`).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatalf("leaked workspace_chat_conversations rows=%d err=%v", leaked, err)
	}

	claimed1, ok, err := store.ClaimNextPending(t.Context(), now.Add(5*time.Second))
	if err != nil || !ok || claimed1.ID != "wake-1" || claimed1.ChannelBotName != "Yolo" {
		t.Fatalf("claim 1 = (%s, %q, %v, %v)", claimed1.ID, claimed1.ChannelBotName, ok, err)
	}
	claimed2, ok, err := store.ClaimNextPending(t.Context(), now.Add(5*time.Second))
	if err != nil || !ok || claimed2.ID != "wake-3" || claimed2.ChannelBotName != "" {
		t.Fatalf("claim 2 = (%s, %q, %v, %v)", claimed2.ID, claimed2.ChannelBotName, ok, err)
	}
	if _, ok, err := store.ClaimNextPending(t.Context(), now.Add(5*time.Second)); err != nil || ok {
		t.Fatalf("expected no claim while chat-a head handing_off, ok=%v err=%v", ok, err)
	}
	if err := store.MarkHandedOff(t.Context(), claimed1.ID, now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	claimed3, ok, err := store.ClaimNextPending(t.Context(), now.Add(6*time.Second))
	if err != nil || !ok || claimed3.ID != "wake-2" {
		t.Fatalf("claim 3 after handoff = (%s, %v, %v)", claimed3.ID, ok, err)
	}

	if err := store.SaveCachedConversations(t.Context(), user, ws, []workspaceagent.Conversation{{ID: "chat-hist", UserID: user, WorkspaceID: ws, Type: workspaceagent.ConversationTypeAgentSession, Title: "历史会话", UpdatedAt: now}}, now); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertCachedConversations(t.Context(), user, ws, []workspaceagent.Conversation{{ID: "chat-prepared-1", UserID: user, WorkspaceID: ws, ProjectID: "proj-1", ProjectRole: "main", Type: workspaceagent.ConversationTypeAgentSession, Title: "新会话", UpdatedAt: now.Add(time.Second)}}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	cached, ok, err := store.LoadCachedConversations(t.Context(), user, ws)
	if err != nil || !ok || len(cached) != 2 || cached[0].ID != "chat-prepared-1" || cached[1].ID != "chat-hist" {
		t.Fatalf("cached conversations after upsert = (%#v, %v, %v)", cached, ok, err)
	}
	if err := store.RemoveCachedConversations(t.Context(), user, ws, []string{"chat-hist"}, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	cached, ok, err = store.LoadCachedConversations(t.Context(), user, ws)
	if err != nil || !ok || len(cached) != 1 || cached[0].ID != "chat-prepared-1" {
		t.Fatalf("cached conversations after remove = (%#v, %v, %v)", cached, ok, err)
	}
	if err := store.SaveCachedProjects(t.Context(), user, ws, json.RawMessage(`[{"id":"proj-1","name":"P1"}]`), now); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertCachedProject(t.Context(), user, ws, json.RawMessage(`{"id":"proj-2","name":"P2","archived":false}`), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertCachedProject(t.Context(), user, ws, json.RawMessage(`{"id":"proj-2","name":"P2","archived":true}`), now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	projects, ok, err := store.LoadCachedProjects(t.Context(), user, ws)
	if err != nil || !ok || !cachedProjectStatesMatch(projects, map[string]bool{"proj-1": false, "proj-2": true}) {
		t.Fatalf("cached projects = (%s, %v, %v)", string(projects), ok, err)
	}
	if err := store.RemoveCachedProject(t.Context(), user, ws, "proj-1", now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	projects, ok, err = store.LoadCachedProjects(t.Context(), user, ws)
	if err != nil || !ok || !cachedProjectStatesMatch(projects, map[string]bool{"proj-2": true}) {
		t.Fatalf("cached projects after remove = (%s, %v, %v)", string(projects), ok, err)
	}
	if err := store.SaveCachedProjectThreads(t.Context(), user, ws, "proj-1", json.RawMessage(`[{"id":"th-1","workspaceId":"`+ws+`","projectId":"proj-1","parentConversationId":"chat-prepared-1","kind":"discussion","name":"disc","title":"讨论1","objective":"do-not-store","state":"active","repositories":[],"revision":1}]`), now); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertCachedProjectThread(t.Context(), user, ws, "proj-1", json.RawMessage(`{"id":"th-2","workspaceId":"`+ws+`","projectId":"proj-1","parentConversationId":"chat-prepared-1","kind":"discussion","name":"disc2","title":"讨论2","objective":"secret-2","state":"active","repositories":[],"revision":1}`), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := store.RenameCachedProjectThread(t.Context(), user, ws, "proj-1", "th-2", "讨论2已改名", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	threads, ok, err := store.LoadCachedProjectThreads(t.Context(), user, ws, "proj-1")
	if err != nil || !ok || !strings.Contains(string(threads), "th-1") || !strings.Contains(string(threads), "讨论2已改名") || strings.Contains(string(threads), "do-not-store") || strings.Contains(string(threads), "secret-2") {
		t.Fatalf("cached project threads = (%s, %v, %v)", string(threads), ok, err)
	}
	if err := store.RemoveCachedProjectThreads(t.Context(), user, ws, "proj-1", now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.LoadCachedProjectThreads(t.Context(), user, ws, "proj-1"); err != nil || ok {
		t.Fatalf("expected removed project threads, ok=%v err=%v", ok, err)
	}
	_ = context.Background()
}

type wakeBotNameInstructionResolver struct{}

func (wakeBotNameInstructionResolver) ResolveInstructions(ctx context.Context, _ identity.Principal, _ string, _ workspaceagent.ConversationType) ([]workspaceagent.InstructionSource, error) {
	name := workspaceagent.ChannelBotDisplayNameFromContext(ctx)
	if name == "" {
		name = "SkyBot"
	}
	return []workspaceagent.InstructionSource{{
		Kind:    "employee_identity",
		ID:      "root",
		Name:    name,
		Version: "1",
		Enabled: true,
		Content: "你是当前用户的长期员工「" + name + "」",
	}}, nil
}

func TestSandboxWakePostgresHandoffPreservesChannelBotNameInInstructions(t *testing.T) {
	pg, _, ws, user := newPostgresFixture(t, "sandbox-wake-handoff")
	store, err := workspaceagent.NewSandboxWakeStore(pg.PoolForTest())
	if err != nil {
		t.Fatal(err)
	}
	repo := newColdAwareMemoryRepo()
	turns, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	contexts, err := workspaceagent.NewContextAssembler(&fakePersonalMemoryService{snapshot: personalmemory.Snapshot{ID: "snap-wake-bot", SHA256: snapshotSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	app, err := workspaceagent.NewApplication(turns, contexts, wakeStubModelResolver{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.SetAgentSessionResolver(workspaceagent.BuiltinAgentSessionResolver{}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetConversationWorkspace(wakeStubConversationWorkspace{}); err != nil {
		t.Fatal(err)
	}
	if err := app.SetInstructionResolver(wakeBotNameInstructionResolver{}); err != nil {
		t.Fatal(err)
	}
	coord := &wakeStubCoordinator{}
	principals := wakeStubPrincipalResolver{principal: identity.Principal{SubjectID: user, WorkspaceIDs: []string{ws}}}
	worker := workspaceagent.NewSandboxWakeWorkerForTest(app, store, principals, coord)
	if err := app.SetSandboxWake(coord, store, worker.Trigger); err != nil {
		t.Fatal(err)
	}

	coord.setColdStopped()
	repo.setOnline(false)
	submitCtx := workspaceagent.WithChannelBotDisplayName(identity.WithPrincipal(t.Context(), principals.principal), "Yolo")
	accepted, err := app.SubmitTurn(submitCtx, principals.principal, workspaceagent.SubmitTurnRequest{
		WorkspaceID:      ws,
		Text:             "你是谁",
		IdempotencyKey:   "wake-bot-name-k1",
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		RuntimeID:        "pi",
	})
	if err != nil || accepted.Turn.Status != workspaceagent.TurnQueued {
		t.Fatalf("cold SubmitTurn = (%#v, %v)", accepted, err)
	}

	coord.setReady(true)
	repo.setOnline(true)
	// 后台投递上下文不携带渠道机器人名称，必须从 PostgreSQL 恢复。
	worker.DrainReadyForTest(t.Context())

	detail, err := turns.GetConversation(t.Context(), user, ws, accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 || detail.Turns[0].Instructions == nil {
		t.Fatalf("GetConversation = (%#v, %v)", detail, err)
	}
	var gotSource *workspaceagent.InstructionSource
	for i := range detail.Turns[0].Instructions.Sources {
		src := &detail.Turns[0].Instructions.Sources[i]
		if src.Kind == "employee_identity" {
			gotSource = src
			break
		}
	}
	if gotSource == nil || gotSource.Name != "Yolo" || !strings.Contains(gotSource.Content, "「Yolo」") || strings.Contains(gotSource.Content, "SkyBot") {
		t.Fatalf("frozen employee_identity = %#v, want Yolo without SkyBot fallback", gotSource)
	}
}

func cachedProjectStatesMatch(raw json.RawMessage, expected map[string]bool) bool {
	var values []struct {
		ID       string `json:"id"`
		Archived bool   `json:"archived"`
	}
	if json.Unmarshal(raw, &values) != nil || len(values) != len(expected) {
		return false
	}
	for _, value := range values {
		if archived, ok := expected[value.ID]; !ok || archived != value.Archived {
			return false
		}
		delete(expected, value.ID)
	}
	return len(expected) == 0
}
