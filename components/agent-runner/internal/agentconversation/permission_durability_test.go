package agentconversation

import (
	"errors"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"google.golang.org/grpc/metadata"
)

func TestRecoverMarksWaitingPermissionInterruptedAndPreservesInbox(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()

	input := fixture("perm-recover")
	accepted, _, err := s.Accept(ctx, input, "perm-recover-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", input.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	inputHash := native.CanonicalPermissionInputSHA256(`{"command":"go test ./..."}`)
	perm := &native.Permission{
		ID:          "perm-wait-1",
		Title:       "bash",
		Kind:        "execute",
		ToolName:    "bash",
		InputSHA256: inputHash,
		Options: []native.PermissionOption{
			{ID: "allow-once", Name: "允许一次", Kind: "allow_once"},
			{ID: "reject-once", Name: "拒绝", Kind: "reject_once"},
		},
	}
	if err = s.AppendNative(ctx, "workspace", input.Conversation.ID, accepted.Turn.ID, native.Event{
		Sequence:   1,
		Kind:       "permission",
		Permission: perm,
	}); err != nil {
		t.Fatal(err)
	}

	// Recover 模拟 Sandbox 休眠重启后的恢复：Turn 标为 permission_interrupted，permission_requests 保留 pending。
	if err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}

	detail, err := s.Detail(ctx, "workspace", input.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 1 || detail.Turns[0].Status != "failed" || detail.Turns[0].FailureCode != FailureCodePermissionInterrupted {
		t.Fatalf("unexpected recovered turn state: %+v", detail.Turns)
	}

	var state, waitState string
	if err = s.db.QueryRowContext(ctx, `SELECT state,wait_state FROM permission_requests WHERE id=?`, perm.ID).Scan(&state, &waitState); err != nil {
		t.Fatal(err)
	}
	if state != permissionStatePending || waitState != permissionWaitInterrupted {
		t.Fatalf("unexpected permission_requests row: state=%q waitState=%q", state, waitState)
	}

	page, err := s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 10, Kind: "authorization"})
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "pending" {
		t.Fatalf("interrupted permission missing from Inbox: %+v %v", page, err)
	}
}

func TestResolveInterruptedPermissionCASAndContinuationGrant(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()

	input := fixture("perm-cas")
	accepted, _, err := s.Accept(ctx, input, "perm-cas-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", input.Conversation.ID, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	inputHash := native.CanonicalPermissionInputSHA256(`{"command":"make build"}`)
	perm := &native.Permission{
		ID:          "perm-cas-req",
		Title:       "bash",
		Kind:        "execute",
		ToolName:    "bash",
		InputSHA256: inputHash,
		Options: []native.PermissionOption{
			{ID: "allow-once", Name: "允许一次", Kind: "allow_once"},
			{ID: "reject-once", Name: "拒绝", Kind: "reject_once"},
		},
	}
	if err = s.AppendNative(ctx, "workspace", input.Conversation.ID, accepted.Turn.ID, native.Event{
		Sequence:   1,
		Kind:       "permission",
		Permission: perm,
	}); err != nil {
		t.Fatal(err)
	}
	if err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}

	server := &Server{store: s, generation: 7, executor: rejectingPermissionExecutor{}}
	authCtx := metadata.NewIncomingContext(ctx, metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))

	// 1. 无效 optionId 被拒绝，不写入 resolved。
	invalidResp, err := server.Call(authCtx, &api.Request{
		Operation:      "permission",
		WorkspaceID:    "workspace",
		ConversationID: input.Conversation.ID,
		Permission: &native.PermissionResponse{
			RuntimeGeneration: 7,
			WorkspaceID:       "workspace",
			ConversationID:    input.Conversation.ID,
			TurnID:            accepted.Turn.ID,
			RequestID:         perm.ID,
			OptionID:          "invented",
		},
	})
	if err != nil || invalidResp.Error == "" {
		t.Fatalf("invalid option should return error, got %+v %v", invalidResp, err)
	}

	// 2. 批准恢复：CAS 原子写入 permission_resolved 并返回 Single-Use Grant。
	res1, err := server.resolvePermission(ctx, native.PermissionResponse{
		RuntimeGeneration: 7,
		WorkspaceID:       "workspace",
		ConversationID:    input.Conversation.ID,
		TurnID:            accepted.Turn.ID,
		RequestID:         perm.ID,
		OptionID:          "allow-once",
	})
	if err != nil {
		t.Fatalf("resolveInterruptedPermission allow failed: %v", err)
	}
	if !res1.Accepted || res1.State != permissionStateApproved || !res1.ContinuationNeeded || res1.Grant == nil || res1.Grant.ToolName != "bash" || res1.Grant.InputSHA256 != inputHash {
		t.Fatalf("unexpected allow resolution: %+v", res1)
	}

	// 3. 相同 optionId 重试必须幂等返回完全一致结果。
	res2, err := server.resolvePermission(ctx, native.PermissionResponse{
		RuntimeGeneration: 7,
		WorkspaceID:       "workspace",
		ConversationID:    input.Conversation.ID,
		TurnID:            accepted.Turn.ID,
		RequestID:         perm.ID,
		OptionID:          "allow-once",
	})
	if err != nil || digest(res1) != digest(res2) {
		t.Fatalf("duplicate retry not idempotent: res2=%+v err=%v", res2, err)
	}

	// 4. 不同 optionId 冲突必须返回 ErrConflict。
	_, err = server.resolvePermission(ctx, native.PermissionResponse{
		RuntimeGeneration: 7,
		WorkspaceID:       "workspace",
		ConversationID:    input.Conversation.ID,
		TurnID:            accepted.Turn.ID,
		RequestID:         perm.ID,
		OptionID:          "reject-once",
	})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("conflicting option expected ErrConflict, got %v", err)
	}

	// 5. 已批准后离开活跃 Inbox。
	page, err := s.Inbox(ctx, "workspace", api.InboxQuery{Limit: 10, Kind: "authorization"})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("approved interrupted permission remained in pending Inbox: %+v %v", page, err)
	}

	// 6. 拒绝恢复路径：标为 permission_denied，无需 continuation。
	denyInput := fixture("perm-deny")
	denyAccepted, _, err := s.Accept(ctx, denyInput, "perm-deny-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", denyInput.Conversation.ID, denyAccepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	denyPerm := &native.Permission{
		ID:          "perm-deny-req",
		Title:       "bash",
		Kind:        "execute",
		ToolName:    "bash",
		InputSHA256: inputHash,
		Options: []native.PermissionOption{
			{ID: "allow-once", Name: "允许一次", Kind: "allow_once"},
			{ID: "reject-once", Name: "拒绝", Kind: "reject_once"},
		},
	}
	if err = s.AppendNative(ctx, "workspace", denyInput.Conversation.ID, denyAccepted.Turn.ID, native.Event{
		Sequence:   1,
		Kind:       "permission",
		Permission: denyPerm,
	}); err != nil {
		t.Fatal(err)
	}
	if err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	denyRes, err := server.resolvePermission(ctx, native.PermissionResponse{
		RuntimeGeneration: 7,
		WorkspaceID:       "workspace",
		ConversationID:    denyInput.Conversation.ID,
		TurnID:            denyAccepted.Turn.ID,
		RequestID:         denyPerm.ID,
		OptionID:          "reject-once",
	})
	if err != nil || denyRes.State != permissionStateDenied || denyRes.ContinuationNeeded || denyRes.Grant != nil {
		t.Fatalf("unexpected deny resolution: %+v %v", denyRes, err)
	}
	denyDetail, err := s.Detail(ctx, "workspace", denyInput.Conversation.ID)
	if err != nil || len(denyDetail.Turns) != 1 || denyDetail.Turns[0].FailureCode != "permission_denied" {
		t.Fatalf("expected turn FailureCode permission_denied, got %+v %v", denyDetail.Turns, err)
	}
	// 7. 后续轮次已启动后，拒绝向更早的 permission_interrupted 轮次提交权限批准。
	supersededInput := fixture("perm-superseded")
	firstAccepted, _, err := s.Accept(ctx, supersededInput, "perm-sup-1")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", supersededInput.Conversation.ID, firstAccepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	supPerm := &native.Permission{
		ID: "perm-sup-req", Title: "bash", Kind: "execute", ToolName: "bash", InputSHA256: inputHash,
		Options: []native.PermissionOption{{ID: "allow-once", Name: "允许一次", Kind: "allow_once"}},
	}
	if err = s.AppendNative(ctx, "workspace", supersededInput.Conversation.ID, firstAccepted.Turn.ID, native.Event{
		Sequence: 1, Kind: "permission", Permission: supPerm,
	}); err != nil {
		t.Fatal(err)
	}
	if err = s.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	secondInput := supersededInput
	secondInput.CreateConversation = false
	secondInput.Message.ID = "perm-superseded-message-2"
	secondInput.Message.TurnID = "perm-superseded-turn-2"
	secondInput.Turn.ID = "perm-superseded-turn-2"
	secondInput.Turn.MessageID = secondInput.Message.ID
	secondAccepted, _, err := s.Accept(ctx, secondInput, "perm-sup-2")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Start(ctx, "workspace", supersededInput.Conversation.ID, secondAccepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = server.resolvePermission(ctx, native.PermissionResponse{
		RuntimeGeneration: 7, WorkspaceID: "workspace", ConversationID: supersededInput.Conversation.ID,
		TurnID: firstAccepted.Turn.ID, RequestID: supPerm.ID, OptionID: "allow-once",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("superseded turn permission resolution expected ErrConflict, got %v", err)
	}
	_ = time.Second
}
