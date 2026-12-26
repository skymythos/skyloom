package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/conversationpg"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

type failingLocalTransport struct {
	t *testing.T
}

func (f failingLocalTransport) CallAgentConversation(_ context.Context, _ string, req api.Request) (api.Response, error) {
	f.t.Errorf("unexpected legacy sandbox RPC in PG-authority mode: op=%s", req.Operation)
	return api.Response{}, workspaceagent.ErrAgentServerUnavailable
}

type stubCloudExecutor struct {
	mu      sync.Mutex
	started chan struct{}
	release chan struct{}
	calls   []workspaceagent.CloudTurnRequest
	reply   string
}

func (s *stubCloudExecutor) ExecuteCloudTurn(ctx context.Context, req workspaceagent.CloudTurnRequest) (workspaceagent.CloudTurnResult, error) {
	s.mu.Lock()
	s.calls = append(s.calls, req)
	s.mu.Unlock()
	if s.started != nil {
		select {
		case <-s.started:
		default:
			close(s.started)
		}
	}
	if req.OnEvent != nil {
		req.OnEvent(ctx, workspaceagent.EventToolActivity, json.RawMessage(`{"kind":"chunk","payload":"working"}`))
	}
	if s.release != nil {
		select {
		case <-s.release:
		case <-ctx.Done():
			return workspaceagent.CloudTurnResult{}, ctx.Err()
		}
	}
	return workspaceagent.CloudTurnResult{ReplyText: s.reply, SandboxID: "sb-cloud-1"}, nil
}

func newTestPGAuthorityRepo(t *testing.T, store conversationpg.Store, exec workspaceagent.CloudTurnExecutor) *workspaceagent.LocalConversationRepository {
	t.Helper()
	repo, err := workspaceagent.NewLocalConversationRepository(workspaceagent.LocalConversationRepositoryConfig{
		Repository:        &workspaceagent.PostgresRepository{},
		Transport:         failingLocalTransport{t: t},
		PGAuthority:       store,
		CloudExecutor:     exec,
		PGAuthorityLookup: func(string) (string, bool) { return "true", true },
		Prepare: func(_ context.Context, q workspaceagent.AcceptRequest) (native.RunRequest, error) {
			return native.RunRequest{
				WorkspaceID:    q.Conversation.WorkspaceID,
				ConversationID: q.Conversation.ID,
				TurnID:         q.Turn.ID,
				RuntimeID:      q.Conversation.RuntimeID,
				Prompt:         q.Message.Text,
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewLocalConversationRepository: %v", err)
	}
	return repo
}

func TestPGAuthorityConversationLifecycleAndConcurrentLock(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	pgStore := conversationpg.NewMemoryStore(blobs)
	exec := &stubCloudExecutor{
		started: make(chan struct{}),
		release: make(chan struct{}),
		reply:   "cloud reply ok",
	}
	repo := newTestPGAuthorityRepo(t, pgStore, exec)

	ctx := t.Context()
	bigUserText := "diagnose " + strings.Repeat("A", conversationpg.InlinePayloadLimitBytes+256)
	now := time.Now().UTC()
	accepted, err := repo.Accept(ctx, workspaceagent.AcceptRequest{
		CreateConversation: true,
		Conversation: workspaceagent.Conversation{
			ID: "conv-pg-1", UserID: "u-1", WorkspaceID: "ws-1",
			Type: workspaceagent.ConversationTypeAgentSession, Title: "Cloud Test", RuntimeID: "claude",
		},
		Message: workspaceagent.Message{ID: "msg-1", ConversationID: "conv-pg-1", Role: "user", Text: bigUserText, CreatedAt: now},
		Turn:    workspaceagent.Turn{ID: "turn-1", ConversationID: "conv-pg-1", WorkspaceID: "ws-1", UserID: "u-1", Status: workspaceagent.TurnQueued},
		Job:     workspaceagent.Job{IdempotencyKey: "idem-1"},
	})
	if err != nil {
		t.Fatalf("Accept failed: %v", err)
	}
	if accepted.Conversation.ID != "conv-pg-1" || len(accepted.Events) != 1 {
		t.Fatalf("unexpected acceptance: %+v", accepted)
	}
	<-exec.started

	// Concurrent second turn while turn-1 is running must be rejected by PG lock semantics.
	_, err = repo.Accept(ctx, workspaceagent.AcceptRequest{
		Conversation: workspaceagent.Conversation{
			ID: "conv-pg-1", UserID: "u-1", WorkspaceID: "ws-1",
			Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "claude",
		},
		Message: workspaceagent.Message{ID: "msg-2", ConversationID: "conv-pg-1", Role: "user", Text: "parallel"},
		Turn:    workspaceagent.Turn{ID: "turn-2", ConversationID: "conv-pg-1", WorkspaceID: "ws-1", UserID: "u-1", Status: workspaceagent.TurnQueued},
		Job:     workspaceagent.Job{IdempotencyKey: "idem-2"},
	})
	if !errors.Is(err, workspaceagent.ErrTurnActive) {
		t.Fatalf("concurrent Accept error = %v, want ErrTurnActive", err)
	}

	// Subscribe live events before releasing execution.
	subCtx, cancelSub := context.WithTimeout(ctx, 5*time.Second)
	defer cancelSub()
	sub, err := repo.SubscribeEvents(subCtx, "u-1", "ws-1", "conv-pg-1", 0)
	if err != nil {
		t.Fatalf("SubscribeEvents: %v", err)
	}
	close(exec.release)

	gotSucceeded := false
	for _, ev := range sub.Backlog {
		if ev.Type == workspaceagent.EventTurnSucceeded {
			gotSucceeded = true
		}
	}
	for !gotSucceeded {
		select {
		case ev, ok := <-sub.Events:
			if !ok {
				t.Fatal("event channel closed before turn.succeeded")
			}
			if ev.Type == workspaceagent.EventTurnSucceeded {
				gotSucceeded = true
			}
		case <-subCtx.Done():
			t.Fatal("timed out waiting for turn.succeeded")
		}
	}

	detail, err := repo.GetConversation(ctx, "u-1", "ws-1", "conv-pg-1")
	if err != nil {
		t.Fatalf("GetConversation: %v", err)
	}
	if len(detail.Messages) != 2 || detail.Messages[0].Text != bigUserText || detail.Messages[1].Text != "cloud reply ok" {
		t.Fatalf("unexpected hydrated messages: count=%d reply=%q", len(detail.Messages), detail.Messages[len(detail.Messages)-1].Text)
	}
	if detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("turn status = %s, want succeeded", detail.Turns[0].Status)
	}
}

func TestPGAuthorityOpensMigratedLegacyBundleAndProposals(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	pgStore := conversationpg.NewMemoryStore(blobs)
	mig, err := conversationpg.NewMigrator(pgStore)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	ctx := t.Context()
	if _, err := mig.RunCutover(ctx, conversationpg.ExportBundle{
		UserID: "u-legacy", WorkspaceID: "ws-1", Generation: 1,
		JournalReplayed: true, RecoverCompleted: true,
		Conversations: []conversationpg.Conversation{{ID: "c-migrated", Document: json.RawMessage(`{"title":"Legacy Migrated Session"}`)}},
		Messages:      []conversationpg.Message{{ID: "m-old-1", ConversationID: "c-migrated", Ordinal: 1, Document: json.RawMessage(`{"role":"user","text":"old question"}`)}},
		Turns:         []conversationpg.Turn{{ID: "t-old-1", ConversationID: "c-migrated", Status: "completed"}},
		Events:        []conversationpg.Event{{ID: "e-old-1", ConversationID: "c-migrated", TurnID: "t-old-1", Seq: 1, Kind: "turn.succeeded"}},
	}, false); err != nil {
		t.Fatalf("RunCutover: %v", err)
	}

	repo := newTestPGAuthorityRepo(t, pgStore, &stubCloudExecutor{reply: "post-migration reply"})
	list, err := repo.ListConversations(ctx, "u-legacy", "ws-1", workspaceagent.ConversationTypeAgentSession)
	if err != nil || len(list) != 1 || list[0].Title != "Legacy Migrated Session" {
		t.Fatalf("ListConversations migrated = %+v, err=%v", list, err)
	}
	detail, err := repo.GetConversation(ctx, "u-legacy", "ws-1", "c-migrated")
	if err != nil || len(detail.Messages) != 1 || detail.Messages[0].Text != "old question" || detail.Turns[0].Status != workspaceagent.TurnSucceeded {
		t.Fatalf("GetConversation migrated = %+v, err=%v", detail, err)
	}

	// Proposals on PG-authority conversations must also avoid legacy sandbox RPC.
	created, err := repo.CreateProposal(ctx, workspaceagent.ActionProposal{
		ID: "prop-1", ConversationID: "c-migrated", TurnID: "t-old-1",
		WorkspaceID: "ws-1", UserID: "u-legacy", Kind: workspaceagent.ActionSkybotScheduleUpsert,
		Summary: "Daily check", Status: workspaceagent.ProposalPending, Revision: 1,
	})
	if err != nil || created.ID != "prop-1" {
		t.Fatalf("CreateProposal = %+v, err=%v", created, err)
	}
	decided, fresh, err := repo.DecideProposal(ctx, "u-legacy", "ws-1", "prop-1", workspaceagent.ProposalApprove, 1, "dec-1", time.Now().UTC())
	if err != nil || !fresh || decided.Status != workspaceagent.ProposalApproved {
		t.Fatalf("DecideProposal = %+v, fresh=%v, err=%v", decided, fresh, err)
	}
}

func TestPGAuthorityPageProjectsAndAuxiliaryZeroLegacyRPC(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	pgStore := conversationpg.NewMemoryStore(blobs)
	mig, err := conversationpg.NewMigrator(pgStore)
	if err != nil {
		t.Fatalf("NewMigrator: %v", err)
	}
	ctx := t.Context()
	if _, err := mig.RunCutover(ctx, conversationpg.ExportBundle{
		UserID: "u-pg", WorkspaceID: "ws-1", Generation: 1,
		JournalReplayed: true, RecoverCompleted: true,
		Conversations: []conversationpg.Conversation{{ID: "c-page", Document: json.RawMessage(`{"title":"Paged Session"}`)}},
		Messages: []conversationpg.Message{
			{ID: "m-1", ConversationID: "c-page", Ordinal: 1, Document: json.RawMessage(`{"role":"user","text":"first","recipient":{"kind":"role_agent","agentAssetId":"emp-1","sessionId":"rs-1","displayName":"Ops"}}`)},
			{ID: "m-2", ConversationID: "c-page", Ordinal: 2, Document: json.RawMessage(`{"role":"assistant","text":"second"}`)},
		},
		Turns:  []conversationpg.Turn{{ID: "t-1", ConversationID: "c-page", Status: "completed"}},
		Events: []conversationpg.Event{{ID: "e-1", ConversationID: "c-page", TurnID: "t-1", Seq: 1, Kind: "turn.succeeded"}},
	}, false); err != nil {
		t.Fatalf("RunCutover: %v", err)
	}

	repo := newTestPGAuthorityRepo(t, pgStore, &stubCloudExecutor{reply: "ok"})
	page, err := repo.GetConversationPage(ctx, "u-pg", "ws-1", "c-page", api.HistoryQuery{Limit: 1})
	if err != nil {
		t.Fatalf("GetConversationPage: %v", err)
	}
	if len(page.Messages) != 1 || page.Messages[0].ID != "m-2" || page.Messages[0].Ordinal != 2 || page.History == nil || !page.History.HasOlderMessages || !page.History.EventsComplete {
		t.Fatalf("unexpected conversation page: msgs=%+v history=%+v", page.Messages, page.History)
	}
	if page.Conversation.StickyRecipient == nil || page.Conversation.StickyRecipient.SessionID != "rs-1" || page.Conversation.StickyRecipient.AgentAssetID != "emp-1" {
		t.Fatalf("expected StickyRecipient from earlier page user message, got %+v", page.Conversation.StickyRecipient)
	}
	forked, err := repo.ForkConversation(ctx, workspaceagent.Conversation{
		ID: "c-fork-pg", UserID: "u-pg", WorkspaceID: "ws-1", Type: workspaceagent.ConversationTypeAgentSession,
		ParentConversationID: "c-page", ParentMessageID: "m-2", Title: "Fork", CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}, []workspaceagent.Message{{ID: "c-fork-pg-0", Role: "user", Text: "first", CreatedAt: time.Now().UTC()}})
	if err != nil || forked.ID != "c-fork-pg" {
		t.Fatalf("forkPGConversation: forked=%+v err=%v", forked, err)
	}
	forkDetail, err := repo.GetConversation(ctx, "u-pg", "ws-1", "c-fork-pg")
	if err != nil || len(forkDetail.Messages) != 1 || forkDetail.Messages[0].Ordinal != 1 {
		t.Fatalf("forkDetail: %+v err=%v", forkDetail, err)
	}
	evPage, err := repo.GetConversationEventHistory(ctx, "u-pg", "ws-1", "c-page", api.EventHistoryQuery{ThroughCursor: 1})
	if err != nil || len(evPage.Events) != 1 {
		t.Fatalf("GetConversationEventHistory = %+v, err=%v", evPage, err)
	}
	projectsRaw, err := repo.CallProject(ctx, "u-pg", api.Request{Operation: "project.list", WorkspaceID: "ws-1"})
	if err != nil || string(projectsRaw) != "[]" {
		t.Fatalf("CallProject(project.list) = %s, err=%v", string(projectsRaw), err)
	}
	questions, err := repo.ListUserQuestions(ctx, "u-pg", "ws-1", "c-page")
	if err != nil || len(questions) != 0 {
		t.Fatalf("ListUserQuestions = %+v, err=%v", questions, err)
	}
	clones, err := repo.ListRepositoryClones(ctx, "u-pg", "ws-1", "c-page")
	if err != nil || len(clones) != 0 {
		t.Fatalf("ListRepositoryClones = %+v, err=%v", clones, err)
	}
	inbox, err := repo.ListInbox(ctx, "u-pg", "ws-1", api.InboxQuery{Source: "skybot"})
	if err != nil || len(inbox.Sources) != 1 || inbox.Sources[0].Status != "ready" {
		t.Fatalf("ListInbox = %+v, err=%v", inbox, err)
	}
	recalls, err := repo.ListRecallTurns(ctx, "u-pg", api.RecallTurnQuery{WorkspaceID: "ws-1", EmployeeID: "emp-1", Limit: 5})
	if err != nil || len(recalls.Items) != 0 {
		t.Fatalf("ListRecallTurns = %+v, err=%v", recalls, err)
	}
}

func TestPGAuthorityListAndDetailProjectStatus(t *testing.T) {
	t.Parallel()
	pgStore := conversationpg.NewMemoryStore(transcriptstore.NewMemoryBlobSink())
	repo := newTestPGAuthorityRepo(t, pgStore, &stubCloudExecutor{reply: "ok"})
	ctx := t.Context()
	base := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		id         string
		turnStatus string
		proposal   bool
		wantActive int
		wantLast   string
		wantState  string
	}{
		{id: "c-queued", turnStatus: "queued", wantActive: 1, wantLast: "queued", wantState: "queued"},
		{id: "c-running", turnStatus: "running", wantActive: 1, wantLast: "running", wantState: "running"},
		{id: "c-wait", turnStatus: "waiting_question", wantActive: 1, wantLast: "queued", wantState: "waiting_input"},
		{id: "c-perm", turnStatus: "waiting_permission", wantActive: 1, wantLast: "queued", wantState: "awaiting_approval"},
		{id: "c-prop", turnStatus: "succeeded", proposal: true, wantActive: 0, wantLast: "succeeded", wantState: "awaiting_approval"},
		{id: "c-failed", turnStatus: "failed", wantActive: 0, wantLast: "failed", wantState: "failed"},
		{id: "c-canceled", turnStatus: "canceled", wantActive: 0, wantLast: "canceled", wantState: "canceled"},
		{id: "c-done", turnStatus: "succeeded", wantActive: 0, wantLast: "succeeded", wantState: ""},
	}
	for i, tc := range cases {
		updated := base.Add(time.Duration(i) * time.Minute)
		if _, err := repo.PreparePGConversationForTest(ctx, workspaceagent.Conversation{
			ID: tc.id, UserID: "u-stat", WorkspaceID: "ws-1", Type: workspaceagent.ConversationTypeAgentSession,
			Title: tc.id, CreatedAt: base, UpdatedAt: updated,
		}); err != nil {
			t.Fatalf("prepare %s: %v", tc.id, err)
		}
		turnDoc, _ := json.Marshal(workspaceagent.Turn{
			ID: "turn-" + tc.id, ConversationID: tc.id, WorkspaceID: "ws-1", UserID: "u-stat",
			Status: workspaceagent.TurnStatus(tc.turnStatus), CreatedAt: updated, UpdatedAt: updated,
		})
		if err := pgStore.UpsertTurn(ctx, conversationpg.Turn{
			UserID: "u-stat", WorkspaceID: "ws-1", ConversationID: tc.id,
			ID: "turn-" + tc.id, Status: tc.turnStatus, Document: turnDoc, UpdatedAt: updated,
		}); err != nil {
			t.Fatalf("upsert turn %s: %v", tc.id, err)
		}
		if !tc.proposal {
			continue
		}
		if _, err := repo.CreateProposal(ctx, workspaceagent.ActionProposal{
			ID: "prop-" + tc.id, ConversationID: tc.id, TurnID: "turn-" + tc.id,
			WorkspaceID: "ws-1", UserID: "u-stat", Kind: workspaceagent.ActionSkybotScheduleUpsert,
			Summary: "Pending", Status: workspaceagent.ProposalPending, Revision: 1,
		}); err != nil {
			t.Fatalf("create proposal %s: %v", tc.id, err)
		}
	}

	listed, err := repo.ListConversations(ctx, "u-stat", "ws-1", workspaceagent.ConversationTypeAgentSession)
	if err != nil {
		t.Fatalf("ListConversations: %v", err)
	}
	byID := make(map[string]workspaceagent.Conversation, len(listed))
	for _, item := range listed {
		byID[item.ID] = item
	}
	for _, tc := range cases {
		got, ok := byID[tc.id]
		if !ok {
			t.Fatalf("missing %s in ListConversations", tc.id)
		}
		if got.RunningTurnCount != tc.wantActive || got.ExecutionState != tc.wantState {
			t.Fatalf("list %s: running=%d state=%q, want running=%d state=%q", tc.id, got.RunningTurnCount, got.ExecutionState, tc.wantActive, tc.wantState)
		}
		if tc.turnStatus != "waiting_question" && tc.turnStatus != "waiting_permission" && got.LastTurnStatus != tc.wantLast {
			t.Fatalf("list %s: lastTurnStatus=%q want %q", tc.id, got.LastTurnStatus, tc.wantLast)
		}
		detail, err := repo.GetConversation(ctx, "u-stat", "ws-1", tc.id)
		if err != nil {
			t.Fatalf("GetConversation %s: %v", tc.id, err)
		}
		if detail.Conversation.RunningTurnCount != tc.wantActive || detail.Conversation.LastTurnStatus != tc.wantLast || detail.Conversation.ExecutionState != tc.wantState {
			t.Fatalf("detail %s: %+v want active=%d last=%q state=%q", tc.id, detail.Conversation, tc.wantActive, tc.wantLast, tc.wantState)
		}
		rawConv, err := pgStore.GetConversation(ctx, "u-stat", tc.id)
		if err != nil {
			t.Fatalf("GetConversation raw %s: %v", tc.id, err)
		}
		var persisted map[string]any
		if err := json.Unmarshal(rawConv.Document, &persisted); err != nil {
			t.Fatalf("unmarshal raw %s: %v", tc.id, err)
		}
		if persisted["executionState"] != nil || persisted["lastTurnStatus"] != nil {
			t.Fatalf("derived status persisted in document for %s: %s", tc.id, string(rawConv.Document))
		}
	}
}

func TestPGAuthorityPreparedConversationAutoTitlesFromFirstUserMessage(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	pgStore := conversationpg.NewMemoryStore(blobs)
	exec := &stubCloudExecutor{reply: "ok"}
	repo := newTestPGAuthorityRepo(t, pgStore, exec)
	ctx := t.Context()
	now := time.Now().UTC()

	prepared, err := repo.PrepareConversation(ctx, workspaceagent.Conversation{
		ID: "conv-pg-title", UserID: "u-title", WorkspaceID: "ws-1",
		Type: workspaceagent.ConversationTypeAgentSession, Title: "新会话",
		RuntimeID: "claude", CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("PrepareConversation: %v", err)
	}
	if prepared.Title != "新会话" {
		t.Fatalf("prepared title = %q, want 新会话", prepared.Title)
	}

	first, err := repo.Accept(ctx, workspaceagent.AcceptRequest{
		Conversation: workspaceagent.Conversation{
			ID: "conv-pg-title", UserID: "u-title", WorkspaceID: "ws-1",
			Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "claude",
		},
		Message: workspaceagent.Message{ID: "msg-t1", ConversationID: "conv-pg-title", Role: "user", Text: "我想把飞书平台的报警接入 SkyBot", CreatedAt: now},
		Turn:    workspaceagent.Turn{ID: "turn-t1", ConversationID: "conv-pg-title", WorkspaceID: "ws-1", UserID: "u-title", Status: workspaceagent.TurnQueued},
		Job:     workspaceagent.Job{IdempotencyKey: "idem-title-1"},
	})
	if err != nil {
		t.Fatalf("first Accept: %v", err)
	}
	wantTitle := "我想把飞书平台的报警接入 SkyBot"
	if first.Conversation.Title != wantTitle {
		t.Fatalf("first accepted title = %q, want %q", first.Conversation.Title, wantTitle)
	}
	detail, err := repo.GetConversation(ctx, "u-title", "ws-1", "conv-pg-title")
	if err != nil || detail.Conversation.Title != wantTitle {
		t.Fatalf("persisted title = %q, err=%v", detail.Conversation.Title, err)
	}

	// Second turn must preserve existing non-default title.
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		d, _ := repo.GetConversation(ctx, "u-title", "ws-1", "conv-pg-title")
		if len(d.Turns) > 0 && d.Turns[0].Status == workspaceagent.TurnSucceeded {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	second, err := repo.Accept(ctx, workspaceagent.AcceptRequest{
		Conversation: workspaceagent.Conversation{
			ID: "conv-pg-title", UserID: "u-title", WorkspaceID: "ws-1",
			Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "claude",
		},
		Message: workspaceagent.Message{ID: "msg-t2", ConversationID: "conv-pg-title", Role: "user", Text: "第二条追问不应覆盖原标题", CreatedAt: now.Add(time.Second)},
		Turn:    workspaceagent.Turn{ID: "turn-t2", ConversationID: "conv-pg-title", WorkspaceID: "ws-1", UserID: "u-title", Status: workspaceagent.TurnQueued},
		Job:     workspaceagent.Job{IdempotencyKey: "idem-title-2"},
	})
	if err != nil {
		t.Fatalf("second Accept: %v", err)
	}
	if second.Conversation.Title != wantTitle {
		t.Fatalf("second accepted overwrote title = %q, want %q", second.Conversation.Title, wantTitle)
	}
}

func TestPGAuthorityOrdinalDeleteCancellationAndMemberFallback(t *testing.T) {
	t.Parallel()
	blobs := transcriptstore.NewMemoryBlobSink()
	pgStore := conversationpg.NewMemoryStore(blobs)
	exec := &stubCloudExecutor{
		started: make(chan struct{}),
		release: make(chan struct{}),
		reply:   "late reply",
	}
	repo := newTestPGAuthorityRepo(t, pgStore, exec)
	ctx := t.Context()
	now := time.Now().UTC()

	// Seed a gap in message ordinals to verify max+1 avoids collisions.
	if err := pgStore.UpsertConversation(ctx, conversationpg.Conversation{
		UserID: "u-ord", WorkspaceID: "ws-1", ID: "conv-ord",
		Document: json.RawMessage(`{"id":"conv-ord","userId":"u-ord","workspaceId":"ws-1","type":"agent_session","title":"Existing"}`), UpdatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}
	if err := pgStore.UpsertMessage(ctx, conversationpg.Message{
		UserID: "u-ord", ID: "m-gap", ConversationID: "conv-ord", Ordinal: 5,
		Document: json.RawMessage(`{"id":"m-gap","conversationId":"conv-ord","role":"user","text":"older"}`), CreatedAt: now,
	}); err != nil {
		t.Fatal(err)
	}

	accepted, err := repo.Accept(ctx, workspaceagent.AcceptRequest{
		Conversation: workspaceagent.Conversation{ID: "conv-ord", UserID: "u-ord", WorkspaceID: "ws-1", Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: "claude"},
		Message:      workspaceagent.Message{ID: "m-new", ConversationID: "conv-ord", Role: "user", Text: "hello", CreatedAt: now.Add(time.Second)},
		Turn:         workspaceagent.Turn{ID: "t-new", ConversationID: "conv-ord", WorkspaceID: "ws-1", UserID: "u-ord", MessageID: "m-new", Status: workspaceagent.TurnQueued},
		Job:          workspaceagent.Job{IdempotencyKey: "idem-ord"},
	})
	if err != nil {
		t.Fatalf("Accept failed: %v", err)
	}
	if accepted.Message.Ordinal != 6 {
		t.Fatalf("accepted.Message.Ordinal = %d, want 6", accepted.Message.Ordinal)
	}

	<-exec.started
	if err := repo.DeleteConversation(ctx, "u-ord", "ws-1", "conv-ord", now.Add(2*time.Second)); err != nil {
		t.Fatalf("DeleteConversation: %v", err)
	}
	close(exec.release)
	time.Sleep(50 * time.Millisecond)

	if _, err := repo.GetConversation(ctx, "u-ord", "ws-1", "conv-ord"); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("deleted conversation resurrected! err=%v", err)
	}

	// Verify MemberResultContext falls back to turn.MessageID when message.TurnID is empty.
	detail := workspaceagent.ConversationDetail{
		Conversation: workspaceagent.Conversation{ID: "c-member"},
		Turns: []workspaceagent.Turn{
			{ID: "t-m1", MessageID: "u-m1", Status: workspaceagent.TurnSucceeded},
		},
		Messages: []workspaceagent.Message{
			{ID: "u-m1", ConversationID: "c-member", Role: "user", Text: "check grafana", CreatedAt: now},
			{
				ID: "a-m1", ConversationID: "c-member", TurnID: "t-m1", Role: "assistant",
				Action: "role_agent_result", Text: "grafana ok",
				Sender:    &workspaceagent.MessageAgent{Kind: "role_agent", AgentAssetID: "emp-1", SessionID: "s-1", DisplayName: "Ops"},
				CreatedAt: now.Add(time.Second),
			},
		},
	}
	memberCtx := workspaceagent.MemberResultContext(detail)
	if !strings.Contains(memberCtx, "check grafana") {
		t.Fatalf("MemberResultContext missing turn.MessageID fallback prompt: %s", memberCtx)
	}
}
