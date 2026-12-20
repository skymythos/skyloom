package agentconversation

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"
	"google.golang.org/grpc/metadata"
)

type memberStateReader struct{ result managedrole.Execution }

func (r *memberStateReader) Get(context.Context, managedrole.GetRequest) (managedrole.Execution, error) {
	return r.result, nil
}

type rejectingPermissionExecutor struct{}

func (rejectingPermissionExecutor) Run(context.Context, native.RunRequest, func(native.Event) error) error {
	return errors.New("ordinary executor must not run")
}
func (rejectingPermissionExecutor) Permission(context.Context, native.PermissionResponse) error {
	return errors.New("ordinary executor must not receive member approval")
}

func TestMemberApprovalFollowsOriginalExecutionAndKeepsDisplayTurnActive(t *testing.T) {
	t.Parallel()
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC()
	if _, err := s.Prepare(ctx, api.Conversation{ID: "approval-conv", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 7, ActionMode: "confirm_each", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	event := func(id string) json.RawMessage {
		return encode(map[string]any{"id": id, "conversationId": "approval-conv", "actorUserId": "owner"})
	}
	if _, err := s.Collaboration(ctx, "workspace", "approval-conv", "members.recommend", api.Collaboration{Key: "recommend", Value: encode(map[string]any{"id": "recommendation", "workspaceId": "workspace", "conversationId": "approval-conv", "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": "recommend"}), Event: event("recommend-event")}); err != nil {
		t.Fatal(err)
	}
	member := map[string]any{"id": "member", "workspaceId": "workspace", "conversationId": "approval-conv", "userId": "owner", "recommendationId": "recommendation", "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent", "releaseVersion": "1", "displayName": "审查员"}}
	if _, err := s.Collaboration(ctx, "workspace", "approval-conv", "members.decide", api.Collaboration{ID: "recommendation", Revision: 1, Status: "confirmed", Session: encode(member), Event: event("confirm-event")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DirectDispatch(ctx, "workspace", "approval-conv", "dispatch", api.DirectDispatch{SessionID: "member", AgentAssetID: "agent", ReleaseVersion: "1", Instruction: "检查", MessageID: "source-message", TurnID: "display-turn", RequestSHA256: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	member["status"], member["revision"], member["executionId"], member["_invocationTurnId"], member["lastInvocationId"] = "working", 2, "original-execution", "display-turn", "invocation"
	if _, err := s.Collaboration(ctx, "workspace", "approval-conv", "members.update", api.Collaboration{ID: "member", Revision: 1, Value: encode(member), Event: event("working-event")}); err != nil {
		t.Fatal(err)
	}
	reader := &memberStateReader{result: managedrole.Execution{ExecutionID: "original-execution", State: managedrole.StateInputRequired, Text: "等待审批"}}
	if err := s.reconcileMembers(ctx, reader); err != nil {
		t.Fatal(err)
	}
	detail, err := s.Detail(ctx, "workspace", "approval-conv")
	if err != nil || detail.Turns[0].Status != "running" || len(detail.Messages) != 1 {
		t.Fatalf("approval prematurely finished turn: %+v %v", detail, err)
	}
	server := &Server{store: s, generation: 7, executor: rejectingPermissionExecutor{}}
	var delivered native.PermissionResponse
	server.SetMemberPermission(func(_ context.Context, in native.PermissionResponse) error { delivered = in; return nil })
	permission := native.PermissionResponse{RuntimeGeneration: 7, WorkspaceID: "workspace", ConversationID: "approval-conv", TurnID: "display-turn", RequestID: "request", OptionID: "allow-once"}
	authCtx := metadata.NewIncomingContext(ctx, metadata.Pairs("x-fusion-user-id", "owner", "x-fusion-runtime-generation", "7"))
	response, err := server.Call(authCtx, &api.Request{Operation: "permission", WorkspaceID: "workspace", ConversationID: "approval-conv", Permission: &permission})
	if err != nil || response.Error != "" || delivered.MemberID != "member" || delivered.TurnID != "original-execution" {
		t.Fatalf("wrong approval route: %+v %+v %v", delivered, response, err)
	}
	permission.MemberID = "foreign-member"
	if _, err := s.memberPermissionRequest(ctx, permission); !errors.Is(err, ErrForbidden) {
		t.Fatalf("foreign approval accepted: %v", err)
	}
	reader.result.State, reader.result.Text = managedrole.StateWorking, ""
	if err := s.reconcileMembers(ctx, reader); err != nil {
		t.Fatal(err)
	}
	reader.result.State, reader.result.Text = managedrole.StateCompleted, "审查完成"
	if err := s.reconcileMembers(ctx, reader); err != nil {
		t.Fatal(err)
	}
	detail, err = s.Detail(ctx, "workspace", "approval-conv")
	if err != nil || detail.Turns[0].Status != "succeeded" || len(detail.Messages) != 2 || detail.Messages[1].Text != "审查完成" {
		t.Fatalf("resumed result: %+v %v", detail, err)
	}
}
