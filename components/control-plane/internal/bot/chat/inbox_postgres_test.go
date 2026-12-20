package workspaceagent_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/google/uuid"
)

func TestPostgresInboxQuestionContinuationPaginationAndScope(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "inbox")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	source, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat, WorkspaceID: workspace, UserID: user, Text: "请选择环境", IdempotencyKey: "inbox-source", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "inbox", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	question := agentruntime.NativeQuestion{ID: "native-question", Message: "发布到哪里", Options: []string{"测试", "生产"}}
	data, _ := json.Marshal(question)
	lease, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Checkpoint, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventQuestionRequested, Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	proposal, err := repository.CreateProposal(t.Context(), workspaceagent.ActionProposal{ID: "inbox-proposal", ConversationID: source.Conversation.ID, TurnID: source.Turn.ID, WorkspaceID: workspace, UserID: user, Kind: workspaceagent.ActionKind("task.create"), Summary: "建立发布任务", Payload: json.RawMessage(`{}`), Status: workspaceagent.ProposalPending, Revision: 1, CreatedAt: now, UpdatedAt: now})
	if err != nil {
		t.Fatal(err)
	}
	// CreateProposal appends its own event/revision; refresh the lease before completion.
	lease.Turn, err = workspaceagent.ScanTurn(repository.PoolForTest().QueryRow(t.Context(), `SELECT `+workspaceagent.TurnColumns+` FROM workspace_agent_turns WHERE id=$1`, source.Turn.ID))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Complete, ExpectedRevision: lease.Turn.Revision, Event: workspaceagent.Event{Type: workspaceagent.EventTurnSucceeded}, AssistantMessage: &workspaceagent.Message{ID: uuid.NewString(), Role: "assistant", Text: "等待用户选择", CreatedAt: now}})
	if err != nil {
		t.Fatal(err)
	}
	q := api.InboxQuery{Limit: 1}
	first, err := repository.AssistantInboxForTest(t.Context(), user, workspace, q)
	if err != nil || len(first.Items) != 1 || !first.HasMore {
		t.Fatalf("first page %+v %v", first, err)
	}
	last := first.Items[0]
	q.Before = &api.InboxCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	second, err := repository.AssistantInboxForTest(t.Context(), user, workspace, q)
	if err != nil || len(second.Items) != 1 || first.Items[0].ID == second.Items[0].ID || second.HasMore {
		t.Fatalf("second page %+v %v", second, err)
	}
	var questionID string
	for _, item := range append(first.Items, second.Items...) {
		if item.NativeQuestion != nil {
			questionID = item.ID
			if item.SourceRef.ResourceID != question.ID || item.SourceRef.TurnID != source.Turn.ID {
				t.Fatalf("question identity %+v", item)
			}
		}
	}
	if questionID == "" {
		t.Fatal("assistant question missing")
	}
	foreign, err := repository.AssistantInboxForTest(t.Context(), uuid.NewString(), workspace, api.InboxQuery{Limit: 10})
	if err != nil || len(foreign.Items) != 0 {
		t.Fatalf("owner isolation %+v %v", foreign, err)
	}
	response := &workspaceagent.QuestionResponse{TurnID: source.Turn.ID, QuestionID: question.ID, Action: workspaceagent.QuestionResponseAccept, Answer: "测试"}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat, WorkspaceID: workspace, UserID: user, ConversationID: source.Conversation.ID, Text: workspaceagent.QuestionResponseText(question, response), QuestionResponse: response, IdempotencyKey: "inbox-answer", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256})
	if err != nil {
		t.Fatal(err)
	}
	open, err := repository.AssistantInboxForTest(t.Context(), user, workspace, api.InboxQuery{Limit: 10, Kind: "question"})
	if err != nil || len(open.Items) != 0 {
		t.Fatalf("answered question revived %+v %v", open, err)
	}
	openAuth, err := repository.AssistantInboxForTest(t.Context(), user, workspace, api.InboxQuery{Limit: 10, Kind: "authorization"})
	if err != nil || len(openAuth.Items) != 0 {
		t.Fatalf("superseded proposal remained open %+v %v", openAuth, err)
	}
	tracked, err := repository.AssistantInboxForTest(t.Context(), user, workspace, api.InboxQuery{Limit: 1, ItemIDs: []string{questionID, "assistant-proposal:" + proposal.ID}})
	if err != nil || len(tracked.Items) != 2 {
		t.Fatalf("tracking %+v %v", tracked, err)
	}
	for _, item := range tracked.Items {
		if item.ID == questionID && (item.State != "resolved" || item.Followup.TurnID != accepted.Turn.ID || item.Followup.Status != "queued") {
			t.Fatalf("answer falsely completed source %+v", item)
		}
		if item.ID == "assistant-proposal:"+proposal.ID && item.State != "resolved" {
			t.Fatalf("superseded proposal did not resolve: %+v", item)
		}
	}
	if _, err = repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_chat_conversations SET deleted_at=now() WHERE id=$1`, source.Conversation.ID); err != nil {
		t.Fatal(err)
	}
	deleted, err := repository.AssistantInboxForTest(t.Context(), user, workspace, api.InboxQuery{Limit: 10, ItemIDs: []string{questionID}})
	if err != nil || len(deleted.Items) != 0 {
		t.Fatalf("deleted history revived %+v %v", deleted, err)
	}
}

func TestPostgresInboxNativeAdapterUsesOneOwnerScopedRPCAndReportsFailure(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "inbox-native-adapter")
	calls := 0
	offline := false
	r := workspaceagent.NewLocalConversationRepositoryForTest(workspaceagent.TestLocalConversationRepository{PostgresRepository: repository, Transport: localTransportFunc(func(_ context.Context, owner string, q api.Request) (api.Response, error) {
		calls++
		if owner != user || q.Operation != api.OperationInboxList || q.ConversationID != "" || q.WorkspaceID != workspace {
			t.Fatalf("unbounded or foreign query %+v", q)
		}
		if offline {
			return api.Response{}, errors.New("runner offline")
		}
		var query api.InboxQuery
		if json.Unmarshal(q.Value, &query) != nil || query.Limit != 2 || query.Kind != "question" {
			t.Fatalf("query changed %+v", q)
		}
		data, _ := json.Marshal(api.InboxBatch{Items: []api.InboxItem{{ID: "skybot-question:one", Source: "skybot", CreatedAt: time.Now().UTC()}}, HasMore: true})
		return api.Response{Data: data}, nil
	})})
	query := api.InboxQuery{Limit: 2, Kind: "question"}
	page, err := r.ListInbox(t.Context(), user, workspace, query)
	if err != nil || calls != 1 || len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatalf("native adapter %+v %v calls=%d", page, err, calls)
	}
	offline = true
	page, err = r.ListInbox(t.Context(), user, workspace, query)
	if err != nil || calls != 2 || page.NextCursor != "" || len(page.Sources) != 2 || page.Sources[1].Status != "unavailable" {
		t.Fatalf("offline became complete %+v %v", page, err)
	}
}

func TestPostgresInboxWithoutNativeTransportReportsCapabilityGap(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "inbox-without-native")
	page, err := repository.ListInbox(t.Context(), user, workspace, api.InboxQuery{Limit: 10})
	if err != nil || len(page.Sources) != 2 || page.Sources[0].Status != "ready" || page.Sources[1].Status != "unavailable" || page.NextCursor != "" || page.Count != nil {
		t.Fatalf("native absence became completeness %+v %v", page, err)
	}
	page, err = repository.ListInbox(t.Context(), user, workspace, api.InboxQuery{Limit: 10, Source: "assistant"})
	if err != nil || len(page.Sources) != 1 || page.Sources[0].Source != "assistant" || page.Sources[0].Status != "ready" {
		t.Fatalf("assistant source unexpectedly unavailable %+v %v", page, err)
	}
	page, err = repository.ListInbox(t.Context(), user, workspace, api.InboxQuery{Limit: 10, ItemIDs: []string{"skybot-question:offline"}})
	if err != nil || len(page.MissingItemIDs) != 0 {
		t.Fatalf("offline reference converted to missing %+v %v", page, err)
	}
}

func TestPostgresInboxExcludesFailedTurnsAndFailedProposals(t *testing.T) {
	repository, _, workspace, user := newPostgresFixture(t, "inbox-exception")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.StartTurnRequest{ConversationType: workspaceagent.ConversationTypeAssistantChat, WorkspaceID: workspace, UserID: user, Text: "执行工作", IdempotencyKey: "failure", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256}
	accepted, err := service.StartTurn(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "exception-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err = repository.CreateProposal(t.Context(), workspaceagent.ActionProposal{ID: "failed-turn-proposal", ConversationID: accepted.Conversation.ID, TurnID: accepted.Turn.ID, WorkspaceID: workspace, UserID: user, Kind: workspaceagent.ActionKind("task.create"), Summary: "失败轮次提案", Payload: json.RawMessage(`{}`), Status: workspaceagent.ProposalPending, Revision: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	lease.Turn, err = workspaceagent.ScanTurn(repository.PoolForTest().QueryRow(t.Context(), `SELECT `+workspaceagent.TurnColumns+` FROM workspace_agent_turns WHERE id=$1`, accepted.Turn.ID))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = repository.Apply(t.Context(), lease, workspaceagent.Update{Disposition: workspaceagent.Fail, ExpectedRevision: lease.Turn.Revision, FailureCode: "provider_unavailable", FailureMessage: "模型暂不可用", Event: workspaceagent.Event{Type: workspaceagent.EventTurnFailed}}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []api.InboxQuery{{Limit: 10}, {Limit: 10, Kind: "exception"}, {Limit: 10, Kind: "authorization"}} {
		page, err := repository.AssistantInboxForTest(t.Context(), user, workspace, q)
		if err != nil || len(page.Items) != 0 {
			t.Fatalf("failed turn or failed-turn proposal leaked (%+v): %+v %v", q, page, err)
		}
	}
}
