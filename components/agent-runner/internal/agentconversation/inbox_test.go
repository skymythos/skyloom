package agentconversation

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestInboxCrossConversationPaginationAndResolvedTracking(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()
	at := time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)
	for i := range 103 {
		question := createQuestionFixture(t, s, fmt.Sprintf("inbox-%03d", i), nil)
		question.CreatedAt = at.Add(time.Duration(i) * time.Nanosecond)
		if _, err := s.db.ExecContext(ctx, `UPDATE user_questions SET created_at=?,document=? WHERE id=?`, question.CreatedAt.UnixNano(), encode(question), question.ID); err != nil {
			t.Fatal(err)
		}
	}
	query := api.InboxQuery{Limit: 20, Kind: "question"}
	seen := map[string]bool{}
	for {
		page, err := s.Inbox(ctx, "workspace", query)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range page.Items {
			if seen[item.ID] {
				t.Fatalf("duplicate %s", item.ID)
			}
			seen[item.ID] = true
			if item.SourceRef.TurnID == "" || item.Question == nil || item.Followup.Status != "running" {
				t.Fatalf("incomplete identity %+v", item)
			}
		}
		if !page.HasMore {
			break
		}
		last := page.Items[len(page.Items)-1]
		query.Before = &api.InboxCursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if len(seen) != 103 {
		t.Fatalf("only read %d conversations", len(seen))
	}
	question, err := s.GetQuestion(ctx, "workspace", "inbox-000", "question-inbox-000")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RespondQuestion(ctx, "workspace", "inbox-000", uq.RespondRequest{QuestionID: question.ID, ExpectedRevision: question.Revision, IdempotencyKey: "inbox-answer", Action: uq.ActionAccept, Answers: json.RawMessage(`{"choice":"a"}`)}); err != nil {
		t.Fatal(err)
	}
	refs := api.InboxQuery{Limit: 1, ItemIDs: []string{"skybot-question:" + question.ID}}
	tracked, err := s.Inbox(ctx, "workspace", refs)
	if err != nil || len(tracked.Items) != 1 || tracked.Items[0].State != "resolved" || tracked.Items[0].Followup.Status != "running" {
		t.Fatalf("answer must not imply completion: %+v %v", tracked, err)
	}
	foreign, err := s.Inbox(ctx, "other-workspace", refs)
	if err != nil || len(foreign.Items) != 0 {
		t.Fatalf("workspace leaked %+v %v", foreign, err)
	}
	if _, err = s.db.ExecContext(ctx, `UPDATE conversations SET deleted=1 WHERE id='inbox-000'`); err != nil {
		t.Fatal(err)
	}
	deleted, err := s.Inbox(ctx, "workspace", refs)
	if err != nil || len(deleted.Items) != 0 {
		t.Fatalf("deleted conversation revived %+v %v", deleted, err)
	}
}

func TestInboxRPCRequiresOwnerGenerationAndValidBoundedQuery(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	question := createQuestionFixture(t, s, "rpc-inbox", nil)
	server := &Server{store: s, generation: 7}
	request := &api.Request{Operation: api.OperationInboxList, WorkspaceID: "workspace", Value: encode(api.InboxQuery{Limit: 1, Kind: "question", Source: "skybot"})}
	for _, pair := range [][2]string{{"foreign", "7"}, {"owner", "6"}} {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", pair[0], "x-fusion-runtime-generation", pair[1]))
		if _, err := server.Call(ctx, request); status.Code(err) != codes.PermissionDenied {
			t.Fatalf("foreign runtime read accepted %v", err)
		}
	}
	ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(ctx, request)
	if err != nil || response.Error != "" {
		t.Fatalf("RPC %+v %v", response, err)
	}
	var batch api.InboxBatch
	if json.Unmarshal(response.Data, &batch) != nil || len(batch.Items) != 1 || batch.Items[0].SourceRef.ResourceID != question.ID || batch.SnapshotVersion == "" {
		t.Fatalf("question identity lost %+v", batch)
	}
	var legacy struct {
		Items   []api.InboxItem `json:"items"`
		HasMore bool            `json:"hasMore"`
	}
	if err := json.Unmarshal(response.Data, &legacy); err != nil || len(legacy.Items) != 1 || legacy.HasMore {
		t.Fatalf("legacy reader: %+v %v", legacy, err)
	}
	request.Value = json.RawMessage(`{`)
	response, err = server.Call(ctx, request)
	if err != nil || response.Error != "invalid" {
		t.Fatalf("invalid input %+v %v", response, err)
	}
	request.Value = encode(api.InboxQuery{Limit: 101})
	response, err = server.Call(ctx, request)
	if err != nil || response.Error != "invalid" {
		t.Fatalf("unbounded input %+v %v", response, err)
	}
}

func TestInboxProposalAndPermissionLifecycle(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()
	question := createQuestionFixture(t, s, "authorization", nil)
	query := api.InboxQuery{Limit: 20, Kind: "authorization", Source: "skybot"}
	empty := readVersionedInbox(t, s, query)
	proposal := map[string]any{"id": "proposal", "userId": "owner", "workspaceId": "workspace", "conversationId": "authorization", "turnId": question.TurnID, "summary": "创建任务", "status": "pending", "revision": 1, "kind": "task.create", "payload": map[string]any{}, "createdAt": time.Date(2026, 10, 27, 0, 0, 0, 100000000, time.UTC), "updatedAt": time.Now().UTC(), "_decisionKey": "private"}
	if _, err := s.Proposal(ctx, api.Request{Operation: "proposal.create", WorkspaceID: "workspace", ConversationID: "authorization", Value: encode(proposal)}); err != nil {
		t.Fatal(err)
	}
	permission := native.Permission{ID: "request", Title: "执行命令", Options: []native.PermissionOption{{ID: "once", Name: "允许一次", Kind: "allow_once"}}}
	emit := func(kind string) {
		t.Helper()
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		turn, err := s.turn(ctx, tx, "workspace", "authorization", question.TurnID)
		if err != nil {
			t.Fatal(err)
		}
		_, err = appendEvent(ctx, tx, "authorization", api.Event{TurnID: turn.ID, Sequence: turn.NextEventSequence, Type: "agent.acp", Data: encode(native.Event{Kind: kind, Permission: &permission}), OccurredAt: time.Now().UTC()})
		if err != nil {
			t.Fatal(err)
		}
		turn.NextEventSequence++
		if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(turn), turn.ID); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	proposed := readVersionedInbox(t, s, query)
	if len(proposed.Items) != 1 || proposed.SnapshotVersion == empty.SnapshotVersion {
		t.Fatalf("proposal did not invalidate empty inbox: %+v", proposed)
	}
	emit("permission")
	page := readVersionedInbox(t, s, query)
	if len(page.Items) != 2 || page.SnapshotVersion == proposed.SnapshotVersion {
		t.Fatalf("authorization items %+v", page)
	}
	var permissionID string
	for _, item := range page.Items {
		if item.Permission != nil {
			permissionID = item.ID
			if item.SourceRef.TurnID != question.TurnID || item.Permission.Options[0].ID != "once" {
				t.Fatal("permission identity changed")
			}
		} else if string(item.Proposal) == "" || jsonContainsKey(item.Proposal, "_decisionKey") {
			t.Fatal("private proposal command exposed")
		}
	}
	if permissionID == "" {
		t.Fatal("permission missing")
	}
	emit("permission_resolved")
	resolved := readVersionedInbox(t, s, query)
	if len(resolved.Items) != 1 || resolved.Items[0].Proposal == nil || resolved.SnapshotVersion == page.SnapshotVersion {
		t.Fatalf("resolved permission remained open %+v", resolved)
	}
	tracked, err := s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 1, ItemIDs: []string{permissionID}})
	if err != nil || len(tracked.Items) != 1 || tracked.Items[0].State != "resolved" {
		t.Fatalf("permission result lost %+v %v", tracked, err)
	}
}

func jsonContainsKey(raw []byte, key string) bool {
	var value map[string]json.RawMessage
	_ = json.Unmarshal(raw, &value)
	_, ok := value[key]
	return ok
}

func TestInboxAuthorizationFractionalTimestampPagination(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()
	question := createQuestionFixture(t, s, "fractional", nil)
	values := []string{"2026-10-27T00:00:00.1Z", "2026-10-27T00:00:00.01Z", "2026-10-27T00:00:00.123456789Z", "2026-10-27T08:00:00.01+08:00", "2026-10-26T16:00:00.1-08:00", "2026-10-27T00:00:00Z"}
	for i, value := range values {
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			t.Fatal(err)
		}
		// 时间计算须保持 offset 和全部小数精度，不可把 .1Z 误算为 1ns。
		var nanos int64
		if err = s.db.QueryRowContext(ctx, `SELECT `+inboxTimeSQL(`value`)+` FROM (SELECT ? AS value)`, value).Scan(&nanos); err != nil {
			t.Fatal(err)
		}
		if nanos != at.UnixNano() {
			t.Fatalf("%s: got %d want %d", value, nanos, at.UnixNano())
		}
		proposal := map[string]any{"id": fmt.Sprintf("fractional-%d", i), "userId": "owner", "workspaceId": "workspace", "conversationId": "fractional", "turnId": question.TurnID, "summary": value, "status": "pending", "revision": 1, "kind": "task.create", "payload": map[string]any{}, "createdAt": value, "updatedAt": value}
		if _, err = s.Proposal(ctx, api.Request{Operation: "proposal.create", WorkspaceID: "workspace", ConversationID: "fractional", Value: encode(proposal)}); err != nil {
			t.Fatal(err)
		}
	}
	query := api.InboxQuery{Limit: 1, Kind: "authorization"}
	seen := map[string]bool{}
	var previous *api.InboxItem
	for {
		page, err := s.Inbox(ctx, "workspace", query)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 {
			t.Fatalf("unexpected page %+v", page)
		}
		item := page.Items[0]
		if seen[item.ID] {
			t.Fatalf("repeated item %s", item.ID)
		}
		seen[item.ID] = true
		if previous != nil && (item.CreatedAt.After(previous.CreatedAt) || item.CreatedAt.Equal(previous.CreatedAt) && item.ID > previous.ID) {
			t.Fatalf("out of order %+v after %+v", item, previous)
		}
		previous = &item
		if !page.HasMore {
			break
		}
		query.Before = &api.InboxCursor{CreatedAt: item.CreatedAt, ID: item.ID}
	}
	if len(seen) != len(values) {
		t.Fatalf("lost rows: %d/%d", len(seen), len(values))
	}
}

func TestInboxPreservesLegacyQuestionTimeoutMigration(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	question := createQuestionFixture(t, s, "legacy-inbox", nil)
	question.State = uq.StateTimedOut
	if _, err := s.db.ExecContext(t.Context(), `UPDATE user_questions SET state=?,document=? WHERE id=?`, question.State, encode(question), question.ID); err != nil {
		t.Fatal(err)
	}
	page, err := s.Inbox(t.Context(), "workspace", api.InboxQuery{Limit: 10, Kind: "question"})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("legacy question disappeared %+v %v", page, err)
	}
	current := page.Items[0].Question
	if current.State != uq.StatePending || current.WaitState != uq.WaitInterrupted || current.Revision <= question.Revision {
		t.Fatalf("legacy contract lost %+v", current)
	}
	if _, err = s.RespondQuestion(t.Context(), "workspace", "legacy-inbox", uq.RespondRequest{QuestionID: current.ID, ExpectedRevision: current.Revision, IdempotencyKey: "legacy-inbox-answer", Action: uq.ActionDecline}); err != nil {
		t.Fatal(err)
	}
}

func TestInboxExcludesFailedTurnsAndRetiresProposalPermissionAndCanceledQuestionWithTurnLifecycle(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()

	// 1. 失败轮次不进入 Inbox（无论默认查询或显式 Kind="exception"）。
	failedInput := fixture("failed-inbox")
	accepted, _, err := s.Accept(ctx, failedInput, "failed-inbox")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", failedInput.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.FailInterrupted(ctx, "workspace", failedInput.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []api.InboxQuery{{Limit: 10}, {Limit: 10, Kind: "exception"}} {
		page, err := s.Inbox(ctx, "workspace", q)
		if err != nil || len(page.Items) != 0 {
			t.Fatalf("failed turn leaked into inbox (%+v): %+v %v", q, page, err)
		}
	}

	// 2. Proposal 与 permission_interrupted 在同会话开启新一轮后离开开放列表，按 ItemIDs 回读为 resolved。
	question := createQuestionFixture(t, s, "lifecycle-auth", nil)
	proposal := map[string]any{"id": "proposal-lifecycle", "userId": "owner", "workspaceId": "workspace", "conversationId": "lifecycle-auth", "turnId": question.TurnID, "summary": "创建任务", "status": "pending", "revision": 1, "kind": "task.create", "payload": map[string]any{}, "createdAt": time.Now().UTC(), "updatedAt": time.Now().UTC()}
	if _, err := s.Proposal(ctx, api.Request{Operation: "proposal.create", WorkspaceID: "workspace", ConversationID: "lifecycle-auth", Value: encode(proposal)}); err != nil {
		t.Fatal(err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	turn, err := s.turn(ctx, tx, "workspace", "lifecycle-auth", question.TurnID)
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if _, err = appendEvent(ctx, tx, "lifecycle-auth", api.Event{TurnID: turn.ID, Sequence: turn.NextEventSequence, Type: "agent.acp", Data: encode(native.Event{Kind: "permission", Permission: &native.Permission{ID: "perm-lifecycle", Title: "允许执行", Options: []native.PermissionOption{{ID: "once", Name: "允许", Kind: "allow_once"}}}}), OccurredAt: time.Now().UTC()}); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	turn.NextEventSequence++
	if _, err = tx.ExecContext(ctx, `UPDATE turns SET document=? WHERE id=?`, encode(turn), turn.ID); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = s.FailPermissionInterrupted(ctx, "workspace", "lifecycle-auth", question.TurnID); err != nil {
		t.Fatal(err)
	}
	// pending proposal 在失败轮次上（permission_interrupted 属于 failed）也应退出开放授权；权限本身仍可等待用户批准。
	page, err := s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 10, Kind: "authorization"})
	if err != nil || len(page.Items) != 1 || page.Items[0].Permission == nil {
		t.Fatalf("expected only interrupted permission while turn is latest failed: %+v %v", page, err)
	}
	permID := page.Items[0].ID

	// 在同一会话发起新一轮后，旧的 permission_interrupted 和旧 proposal 都必须离开开放列表。
	nextInput := fixture("lifecycle-auth")
	nextInput.CreateConversation = false
	nextInput.Message.ID = "next-msg"
	nextInput.Turn.ID = "next-turn"
	nextInput.Message.TurnID = nextInput.Turn.ID
	nextInput.Turn.MessageID = nextInput.Message.ID
	nextInput.Turn.RequestSHA256 = digest("next-turn")
	if _, _, err = s.Accept(ctx, nextInput, "next-turn-key"); err != nil {
		t.Fatal(err)
	}
	page, err = s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 10, Kind: "authorization"})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("superseded authorization remained open: %+v %v", page, err)
	}
	tracked, err := s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 10, ItemIDs: []string{permID, "skybot-proposal:proposal-lifecycle"}})
	if err != nil || len(tracked.Items) != 2 || tracked.Items[0].State != "resolved" || tracked.Items[1].State != "resolved" {
		t.Fatalf("tracked superseded items should resolve: %+v %v", tracked, err)
	}

	// 3. 所属 Turn 被 cancel 或因 agent_execution_timeout 超时后，pending Question 退出开放列表。
	for _, mode := range []string{"canceled", "timeout"} {
		convID := "question-" + mode
		q := createQuestionFixture(t, s, convID, nil)
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if mode == "canceled" {
			if _, err = tx.ExecContext(ctx, `UPDATE turns SET status='canceled',document=json_set(document,'$.status','canceled') WHERE id=?`, q.TurnID); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			if _, err = tx.ExecContext(ctx, `UPDATE user_questions SET wait_state='interrupted',document=json_set(document,'$.waitState','interrupted') WHERE id=?`, q.ID); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
		} else {
			if _, err = tx.ExecContext(ctx, `UPDATE turns SET status='failed',document=json_set(document,'$.status','failed','$.failureCode','agent_execution_timeout') WHERE id=?`, q.TurnID); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
		openQuestions, err := s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 10, Kind: "question"})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range openQuestions.Items {
			if item.SourceRef.ResourceID == q.ID {
				t.Fatalf("%s turn question remained open: %+v", mode, item)
			}
		}
		refPage, err := s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 10, ItemIDs: []string{"skybot-question:" + q.ID}})
		if err != nil || len(refPage.Items) != 1 || refPage.Items[0].State != "resolved" {
			t.Fatalf("%s question ref state = %+v err=%v", mode, refPage, err)
		}
	}
}
