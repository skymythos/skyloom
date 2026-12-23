package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	conversationworkspace "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/workspace"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	modelconfig "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
)

func TestChatCleanPreservesHistoryAndForkIsIndependent(t *testing.T) {
	r := chattest.NewMemoryRepository()
	s, _ := workspaceagent.New(r)
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "第一问", IdempotencyKey: "one", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.CleanContext(t.Context(), p, workspaceagent.CleanContextRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, IdempotencyKey: "clean-active"}); !errors.Is(err, workspaceagent.ErrTurnActive) {
		t.Fatalf("clean active: %v", err)
	}
	lease, err := r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "answer-one", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID, Role: "assistant", Text: "第一答", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	q := workspaceagent.ForkConversationRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, MessageID: "answer-one", IdempotencyKey: "fork-one"}
	fork, err := a.ForkConversation(t.Context(), p, q)
	if err != nil {
		t.Fatal(err)
	}
	if len(fork.Messages) != 2 || len(fork.Turns) != 0 || fork.Conversation.ParentMessageID != "answer-one" {
		t.Fatalf("fork shape: %+v", fork)
	}
	retry, err := a.ForkConversation(t.Context(), p, q)
	if err != nil || retry.Conversation.ID != fork.Conversation.ID {
		t.Fatalf("fork replay %v", err)
	}
	q.MessageID = first.Message.ID
	if _, err = a.ForkConversation(t.Context(), p, q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("fork changed request: %v", err)
	}
	foreign := identity.Principal{SubjectID: "user-b", WorkspaceIDs: []string{"workspace-a"}}
	if _, err = a.ForkConversation(t.Context(), foreign, q); !errors.Is(err, workspaceagent.ErrNotFound) {
		t.Fatalf("foreign fork: %v", err)
	}
	cleaned, err := a.CleanContext(t.Context(), p, workspaceagent.CleanContextRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, IdempotencyKey: "clean-one"})
	if err != nil {
		t.Fatal(err)
	}
	if len(cleaned.Messages) != 2 || cleaned.Conversation.ContextStartAt == nil {
		t.Fatalf("history removed: %+v", cleaned)
	}
	history, err := workspaceagent.ContextMessages(cleaned, "", false)
	if err != nil || len(history) != 0 {
		t.Fatalf("cleaned context: %+v %v", history, err)
	}
	child, err := a.GetConversation(t.Context(), p, "workspace-a", fork.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	history, err = workspaceagent.ContextMessages(child, "", false)
	if err != nil || len(history) != 2 {
		t.Fatalf("fork modified by parent clean: %+v %v", history, err)
	}
}

func TestChatForkQueuedMessageCopiesOnlyExplicitTarget(t *testing.T) {
	r := chattest.NewMemoryRepository()
	s, _ := workspaceagent.New(r)
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "未完成", IdempotencyKey: "queue-one", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	child, err := a.ForkConversation(t.Context(), p, workspaceagent.ForkConversationRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, MessageID: first.Message.ID, IdempotencyKey: "queue-fork"})
	if err != nil {
		t.Fatal(err)
	}
	if len(child.Messages) != 1 || child.Messages[0].Text != "未完成" || child.Messages[0].TurnID != "" || len(child.Turns) != 0 {
		t.Fatalf("unexpected side effects %+v", child)
	}
}

func TestLatestContextUsageProjectsPersistedACPUsageBeforeTerminalState(t *testing.T) {
	resetAt := time.Date(2026, 9, 12, 2, 0, 0, 0, time.UTC)
	usageAt := resetAt.Add(time.Minute)
	for _, terminal := range []workspaceagent.EventType{workspaceagent.EventTurnRunning, workspaceagent.EventTurnFailed, workspaceagent.EventTurnSucceeded} {
		t.Run(string(terminal), func(t *testing.T) {
			detail := workspaceagent.ConversationDetail{
				Conversation: workspaceagent.Conversation{ContextStartAt: &resetAt},
				Events: []workspaceagent.Event{
					{Type: workspaceagent.EventAgentACP, OccurredAt: resetAt.Add(-time.Minute), Data: []byte(`{"kind":"usage","contextUsage":{"usedTokens":9000,"capacityTokens":10000}}`)},
					{Type: workspaceagent.EventAgentACP, OccurredAt: usageAt, Data: []byte(`{"kind":"usage","contextUsage":{"usedTokens":42000,"capacityTokens":200000}}`)},
					{Type: terminal, OccurredAt: usageAt.Add(time.Minute), Data: []byte(`{"status":"succeeded","usage":{"inputTokens":1}}`)},
				},
			}
			got := workspaceagent.LatestContextUsage(detail)
			if got == nil || got.UsedTokens != 42000 || got.CapacityTokens != 200000 || got.Estimated {
				t.Fatalf("latestContextUsage() = %#v", got)
			}
		})
	}
}

func TestLatestContextUsageUsesNewestACPUsageAndFiltersItsKindAndResetBoundary(t *testing.T) {
	base := time.Date(2026, 9, 12, 2, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name   string
		detail workspaceagent.ConversationDetail
		want   *workspaceagent.ContextUsage
	}{
		{
			name: "清理后仅保留旧用量",
			detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ContextStartAt: &base}, Events: []workspaceagent.Event{
				{Type: workspaceagent.EventAgentACP, OccurredAt: base.Add(-time.Second), Data: []byte(`{"kind":"usage","contextUsage":{"usedTokens":9000,"capacityTokens":10000}}`)},
			}},
		},
		{
			name: "压缩后占用下降时取最新快照",
			detail: workspaceagent.ConversationDetail{Events: []workspaceagent.Event{
				{Type: workspaceagent.EventAgentACP, OccurredAt: base, Data: []byte(`{"kind":"usage","contextUsage":{"usedTokens":9300,"capacityTokens":10000}}`)},
				{Type: workspaceagent.EventAgentACP, OccurredAt: base.Add(time.Second), Data: []byte(`{"kind":"usage","contextUsage":{"usedTokens":4100,"capacityTokens":10000}}`)},
			}},
			want: &workspaceagent.ContextUsage{UsedTokens: 4100, CapacityTokens: 10000},
		},
		{
			name: "运行时分段明细原样透传",
			detail: workspaceagent.ConversationDetail{Events: []workspaceagent.Event{
				{Type: workspaceagent.EventAgentACP, OccurredAt: base, Data: []byte(`{"kind":"usage","contextUsage":{"usedTokens":100,"capacityTokens":1000,"breakdown":[{"category":"system_prompt","tokens":30},{"category":"tool_results","tokens":70}]}}`)},
			}},
			want: &workspaceagent.ContextUsage{UsedTokens: 100, CapacityTokens: 1000, BreakdownEstimated: true, Breakdown: []agentbotv1.ContextUsageSegment{{Category: "system_prompt", Tokens: 30}, {Category: "tool_results", Tokens: 70}}},
		},
		{
			name: "非 usage 事件不能伪造上下文用量",
			detail: workspaceagent.ConversationDetail{Events: []workspaceagent.Event{
				{Type: workspaceagent.EventAgentACP, OccurredAt: base, Data: []byte(`{"kind":"message","contextUsage":{"usedTokens":9999,"capacityTokens":10000}}`)},
			}},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := workspaceagent.LatestContextUsage(test.detail)
			if (got == nil) != (test.want == nil) || got != nil && !reflect.DeepEqual(*got, *test.want) {
				t.Fatalf("latestContextUsage() = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestAgentSessionUsageProjectsFromTypedACPEventThroughApplication(t *testing.T) {
	repository := chattest.NewMemoryRepository()
	service, _ := workspaceagent.New(repository)
	application := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: service})
	native := &nativeSessionFixture{run: func(_ context.Context, _ identity.Principal, _ agentbotv1.RunRequest, emit func(agentbotv1.Event) error) error {
		if err := emit(agentbotv1.Event{Sequence: 1, Kind: "usage", ContextUsage: &agentbotv1.ContextUsage{UsedTokens: 43000, CapacityTokens: 258400, ObservedAt: "2026-10-10T16:01:00Z", BreakdownStatus: "available", BreakdownUsedTokens: 43000, BreakdownObservedAt: "2026-10-10T16:00:00Z", BreakdownEstimated: true, Breakdown: []agentbotv1.ContextUsageSegment{{Category: "skills", Tokens: 13000}, {Category: "mcp_tools", Tokens: 30000}}}}); err != nil {
			return err
		}
		return emit(agentbotv1.Event{Sequence: 2, Kind: "completed", Text: "完成"})
	}}
	worker, err := workspaceagent.NewWorker(workspaceagent.WorkerConfig{
		RequireAgentSessions: true, AgentSessions: native, Repository: repository, Runtime: &workerRuntime{},
		Principals:     workerPrincipalResolver{principal: identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}},
		PersonalMemory: workerSnapshotReader{snapshot: personalmemory.Snapshot{ID: "snapshot", SHA256: snapshotSHA256}},
		Models:         workerModelResolver{model: modelconfig.FrozenModel{Protocol: modelconfig.ModelProtocolOpenAIResponses, BaseURL: testModelLock.BaseURL, APIKey: "fixture-secret", Model: testModelLock.ModelID}},
		WorkerID:       "native-usage", LeaseTTL: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{RuntimeID: "codex", WorkspaceID: "workspace-a", UserID: "user-a", ConversationType: workspaceagent.ConversationTypeAgentSession, Text: "编辑文件", IdempotencyKey: "native-usage", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if processed, err := worker.ProcessOne(t.Context()); err != nil || !processed {
		t.Fatalf("ProcessOne() = %v, %v", processed, err)
	}
	detail, err := application.GetConversation(t.Context(), identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}, "workspace-a", accepted.Conversation.ID)
	if err != nil || detail.ContextUsage == nil || detail.ContextUsage.UsedTokens != 43000 || detail.ContextUsage.CapacityTokens != 258400 {
		t.Fatalf("GetConversation() = %#v, %v", detail.ContextUsage, err)
	}
	if detail.ContextUsage.BreakdownStatus != "available" || detail.ContextUsage.BreakdownObservedAt != "2026-10-10T16:00:00Z" || !detail.ContextUsage.BreakdownEstimated || len(detail.ContextUsage.Breakdown) != 2 {
		t.Fatalf("持久化/读取丢失统计元数据：%+v", detail.ContextUsage)
	}
	var persisted agentbotv1.Event
	found := false
	for _, event := range detail.Events {
		if event.Type == workspaceagent.EventAgentACP && json.Unmarshal(event.Data, &persisted) == nil && persisted.Kind == "usage" {
			found = true
			break
		}
	}
	if !found || persisted.ContextUsage == nil || persisted.ContextUsage.UsedTokens != 43000 || persisted.ContextUsage.CapacityTokens != 258400 {
		t.Fatalf("persisted typed usage = %#v", persisted)
	}
}

func TestChatCleanRetryDoesNotResetLaterContextAndKeyCannotMoveConversation(t *testing.T) {
	r := chattest.NewMemoryRepository()
	s, _ := workspaceagent.New(r)
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}

	first, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "before reset", IdempotencyKey: "turn-before", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.CancelTurn(t.Context(), "user-a", "workspace-a", first.Conversation.ID, first.Turn.ID, first.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.CleanContextRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, IdempotencyKey: "reset-once"}
	cleaned, err := a.CleanContext(t.Context(), p, request)
	if err != nil || cleaned.Conversation.ContextStartAt == nil {
		t.Fatalf("first clean = %#v, %v", cleaned, err)
	}
	resetAt := *cleaned.Conversation.ContextStartAt

	later, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "after reset", IdempotencyKey: "turn-after", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "clean-retry", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "after-answer", ConversationID: first.Conversation.ID, TurnID: later.Turn.ID, Role: "assistant", Text: "still visible", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}

	replayed, err := a.CleanContext(t.Context(), p, request)
	if err != nil || replayed.Conversation.ContextStartAt == nil || !replayed.Conversation.ContextStartAt.Equal(resetAt) {
		t.Fatalf("clean replay moved boundary: %#v, %v", replayed.Conversation.ContextStartAt, err)
	}
	history, err := workspaceagent.ContextMessages(replayed, "", false)
	if err != nil || len(history) != 2 || history[0].ID != later.Message.ID || history[1].ID != "after-answer" {
		t.Fatalf("later context lost: %#v, %v", history, err)
	}

	other, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "other", IdempotencyKey: "other-turn", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.CancelTurn(t.Context(), "user-a", "workspace-a", other.Conversation.ID, other.Turn.ID, other.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = a.CleanContext(t.Context(), p, workspaceagent.CleanContextRequest{WorkspaceID: "workspace-a", ConversationID: other.Conversation.ID, IdempotencyKey: "reset-once"}); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("moved clean key error = %v", err)
	}
}

func TestPostgresChatCleanAndFork(t *testing.T) {
	r, _, workspaceID, userID := newPostgresFixture(t, "chat-context")
	s, _ := workspaceagent.New(r)
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	p := identity.Principal{SubjectID: userID, WorkspaceIDs: []string{workspaceID}}
	first, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "原始消息", IdempotencyKey: "context", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, SkillReferences: []workspaceagent.SkillReference{{CapabilityID: "skill-one", ReleaseVersion: "1.0.0", Content: "冻结正文"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.CleanContext(t.Context(), p, workspaceagent.CleanContextRequest{WorkspaceID: workspaceID, ConversationID: first.Conversation.ID, IdempotencyKey: "clean-active"}); !errors.Is(err, workspaceagent.ErrTurnActive) {
		t.Fatalf("active clean %v", err)
	}
	child, err := a.ForkConversation(t.Context(), p, workspaceagent.ForkConversationRequest{WorkspaceID: workspaceID, ConversationID: first.Conversation.ID, MessageID: first.Message.ID, IdempotencyKey: "fork"})
	if err != nil {
		t.Fatal(err)
	}
	if len(child.Messages) != 1 || len(child.Messages[0].SkillReferences) != 1 || child.Messages[0].SkillReferences[0].Content != "冻结正文" {
		t.Fatalf("snapshot lost %+v", child)
	}
	if _, _, err = s.CancelTurn(t.Context(), userID, workspaceID, first.Conversation.ID, first.Turn.ID, first.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	cleaned, err := a.CleanContext(t.Context(), p, workspaceagent.CleanContextRequest{WorkspaceID: workspaceID, ConversationID: first.Conversation.ID, IdempotencyKey: "clean-context"})
	if err != nil || cleaned.Conversation.ContextStartAt == nil || len(cleaned.Messages) != 0 {
		t.Fatalf("clean %+v %v", cleaned, err)
	}
	resetAt := *cleaned.Conversation.ContextStartAt
	later, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, ConversationID: first.Conversation.ID, Text: "清理后消息", IdempotencyKey: "after-clean", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "pg-clean-retry", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "pg-after-answer", ConversationID: first.Conversation.ID, TurnID: later.Turn.ID, Role: "assistant", Text: "清理后回答", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := a.CleanContext(t.Context(), p, workspaceagent.CleanContextRequest{WorkspaceID: workspaceID, ConversationID: first.Conversation.ID, IdempotencyKey: "clean-context"})
	if err != nil || replayed.Conversation.ContextStartAt == nil || !replayed.Conversation.ContextStartAt.Equal(resetAt) {
		t.Fatalf("postgres clean replay moved boundary: %#v, %v", replayed.Conversation.ContextStartAt, err)
	}
	history, err := workspaceagent.ContextMessages(replayed, "", false)
	if err != nil || len(history) != 2 || history[0].ID != later.Message.ID || history[1].ID != "pg-after-answer" {
		t.Fatalf("postgres clean replay lost later context: %#v, %v", history, err)
	}
	other, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "另一个会话", IdempotencyKey: "other-context", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.CancelTurn(t.Context(), userID, workspaceID, other.Conversation.ID, other.Turn.ID, other.Turn.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = a.CleanContext(t.Context(), p, workspaceagent.CleanContextRequest{WorkspaceID: workspaceID, ConversationID: other.Conversation.ID, IdempotencyKey: "clean-context"}); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatalf("postgres moved clean key error = %v", err)
	}
	if err = r.Migrate(t.Context()); err != nil {
		t.Fatalf("repeat migration: %v", err)
	}
}

func TestForkConversationExcludeTargetDropsTargetAndSupportsFirstMessage(t *testing.T) {
	r := chattest.NewMemoryRepository()
	s, _ := workspaceagent.New(r)
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	first, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", Text: "第一问", IdempotencyKey: "ex-1", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnRunning}})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = r.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: "ans-1", ConversationID: first.Conversation.ID, TurnID: first.Turn.ID, Role: "assistant", Text: "第一答", CreatedAt: time.Now().UTC()}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: "workspace-a", UserID: "user-a", ConversationID: first.Conversation.ID, Text: "第二问", IdempotencyKey: "ex-2", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	// 从第一条用户消息之前分叉，应保留空消息列表。
	fromFirst, err := a.ForkConversation(t.Context(), p, workspaceagent.ForkConversationRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, MessageID: first.Message.ID, ExcludeTarget: true, IdempotencyKey: "fork-before-first"})
	if err != nil {
		t.Fatal(err)
	}
	if len(fromFirst.Messages) != 0 || fromFirst.Conversation.ParentMessageID != first.Message.ID {
		t.Fatalf("fork before first = %+v", fromFirst)
	}
	// 从第二条用户消息之前分叉，仅保留第一轮一问一答。
	fromSecond, err := a.ForkConversation(t.Context(), p, workspaceagent.ForkConversationRequest{WorkspaceID: "workspace-a", ConversationID: first.Conversation.ID, MessageID: second.Message.ID, ExcludeTarget: true, IdempotencyKey: "fork-before-second"})
	if err != nil {
		t.Fatal(err)
	}
	if len(fromSecond.Messages) != 2 || fromSecond.Messages[0].Text != "第一问" || fromSecond.Messages[1].Text != "第一答" {
		t.Fatalf("fork before second = %+v", fromSecond.Messages)
	}
}

func TestForkProjectMainConversationConvertsToDiscussion(t *testing.T) {
	r := chattest.NewMemoryRepository()
	s, _ := workspaceagent.New(r)
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s})
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	accepted, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		WorkspaceID: "workspace-a", UserID: p.SubjectID, ProjectID: "proj-1", ProjectRole: "main",
		Text: "项目主会话消息", IdempotencyKey: "proj-main-1",
		PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	forked, err := a.ForkConversation(t.Context(), p, workspaceagent.ForkConversationRequest{
		WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, MessageID: accepted.Message.ID,
		ExcludeTarget: true, IdempotencyKey: "fork-project-main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if forked.Conversation.ProjectID != "proj-1" || forked.Conversation.ProjectRole != "discussion" {
		t.Fatalf("forked project main = %+v, want projectId=proj-1 and projectRole=discussion", forked.Conversation)
	}
}

type forkTrackingWorkspace struct {
	ws, conv, src string
}

func (f *forkTrackingWorkspace) Prepare(_ context.Context, _ identity.Principal, ws, conv string) (conversationworkspace.Binding, error) {
	return conversationworkspace.Binding{WorkspaceID: ws, ConversationID: conv, EnvironmentGeneration: 1}, nil
}
func (f *forkTrackingWorkspace) PrepareFork(_ context.Context, _ identity.Principal, ws, conv, src string) (conversationworkspace.Binding, error) {
	f.ws, f.conv, f.src = ws, conv, src
	return conversationworkspace.Binding{WorkspaceID: ws, ConversationID: conv, EnvironmentGeneration: 2}, nil
}
func (f *forkTrackingWorkspace) ListFiles(context.Context, identity.Principal, string, string, conversationworkspace.Scope) (conversationworkspace.FileList, error) {
	return conversationworkspace.FileList{}, nil
}
func (f *forkTrackingWorkspace) ReadFile(context.Context, identity.Principal, string, string, conversationworkspace.Scope, string, int64, int) (conversationworkspace.FileChunk, error) {
	return conversationworkspace.FileChunk{}, nil
}
func (f *forkTrackingWorkspace) CloneRepository(context.Context, identity.Principal, conversationworkspace.RepositoryCloneRequest, conversationworkspace.RepositoryCloneCredential) (conversationworkspace.RepositoryCloneResult, error) {
	return conversationworkspace.RepositoryCloneResult{}, nil
}

func TestForkConversationCallsPrepareForkForNonProjectConversation(t *testing.T) {
	r := chattest.NewMemoryRepository()
	s, _ := workspaceagent.New(r)
	ws := &forkTrackingWorkspace{}
	a := workspaceagent.NewApplicationForTest(workspaceagent.TestApplication{Turns: s, Workspace: ws})
	p := identity.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	prepared, err := r.PrepareConversation(t.Context(), workspaceagent.Conversation{
		ID: "conv-agent-src", UserID: p.SubjectID, WorkspaceID: "workspace-a",
		Type: workspaceagent.ConversationTypeAgentSession, RuntimeID: workspaceagent.DefaultMainAgentRuntime,
		ActionMode: workspaceagent.ActionModeSmartApproval, ActionModeRevision: 1,
		AgentBotID: workspaceagent.FusionBotAgentID, AgentBotRevision: 1, EnvironmentGeneration: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := s.StartTurn(t.Context(), workspaceagent.StartTurnRequest{
		ConversationID: prepared.ID, WorkspaceID: "workspace-a", UserID: p.SubjectID,
		ConversationType: workspaceagent.ConversationTypeAgentSession,
		Text:             "上传了附件", IdempotencyKey: "non-proj-fork-1", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256,
	})
	if err != nil {
		t.Fatal(err)
	}
	forked, err := a.ForkConversation(t.Context(), p, workspaceagent.ForkConversationRequest{
		WorkspaceID: "workspace-a", ConversationID: accepted.Conversation.ID, MessageID: accepted.Message.ID,
		ExcludeTarget: true, IdempotencyKey: "fork-non-proj",
	})
	if err != nil {
		t.Fatal(err)
	}
	if ws.ws != "workspace-a" || ws.conv != forked.Conversation.ID || ws.src != accepted.Conversation.ID {
		t.Fatalf("PrepareFork called with (%q, %q, %q), want (workspace-a, %q, %q)", ws.ws, ws.conv, ws.src, forked.Conversation.ID, accepted.Conversation.ID)
	}
}
