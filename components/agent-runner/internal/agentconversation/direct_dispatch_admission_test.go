package agentconversation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func prepareDirectDispatchMembers(t *testing.T) (*Store, api.Conversation) {
	t.Helper()
	s := openTest(t)
	ctx := t.Context()
	now := time.Now().UTC()
	c := api.Conversation{ID: "parallel-direct", UserID: "owner", WorkspaceID: "workspace", Type: "agent_session", Title: "新会话", RuntimeID: "codex", AgentBotID: "assistant", AgentBotRevision: 1, EnvironmentGeneration: 1, ActionMode: "automatic", ActionModeRevision: 1, CreatedAt: now, UpdatedAt: now}
	if _, err := s.Prepare(ctx, c); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"member-a", "member-b"} {
		recommendationID := id + "-recommendation"
		event := func(suffix string) []byte {
			return encode(map[string]any{"id": id + suffix, "conversationId": c.ID, "actorUserId": "owner"})
		}
		rec := map[string]any{"id": recommendationID, "workspaceId": c.WorkspaceID, "conversationId": c.ID, "userId": "owner", "status": "pending", "revision": 1, "_idempotencyKey": id + "-recommend"}
		if _, err := s.Collaboration(ctx, c.WorkspaceID, c.ID, "members.recommend", api.Collaboration{Key: id + "-recommend", Value: encode(rec), Event: event("-recommended")}); err != nil {
			t.Fatal(err)
		}
		member := map[string]any{"id": id, "workspaceId": c.WorkspaceID, "conversationId": c.ID, "userId": "owner", "recommendationId": recommendationID, "status": "ready", "revision": 1, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.2.3", "displayName": id}}
		if _, err := s.Collaboration(ctx, c.WorkspaceID, c.ID, "members.decide", api.Collaboration{ID: recommendationID, Revision: 1, Status: "confirmed", Session: encode(member), Event: event("-confirmed")}); err != nil {
			t.Fatal(err)
		}
	}
	return s, c
}

func directRequest(member, suffix string) api.DirectDispatch {
	return api.DirectDispatch{SessionID: member, AgentAssetID: "agent-a", ReleaseVersion: "1.2.3", DisplayName: member, Instruction: "检查实现", MessageID: "message-" + suffix, TurnID: "turn-" + suffix, RequestSHA256: strings.Repeat("a", 64)}
}

// 两名成员的活动 Turn 可以重叠；同一成员的第二次派发要从已冻结的消息归属识别，不能只看可能仍为 ready 的成员状态。
func TestDirectDispatchSQLiteParallelMembersAndReentry(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	ctx := t.Context()
	a := directRequest("member-a", "a")
	b := directRequest("member-b", "b")
	first, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-a", a)
	if err != nil || !first.Fresh {
		t.Fatalf("first dispatch = %+v, %v", first, err)
	}
	if second, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-b", b); err != nil || !second.Fresh {
		t.Fatalf("other member dispatch = %+v, %v", second, err)
	}
	replay, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-a", a)
	if err != nil || replay.Fresh || replay.Acceptance.Turn.ID != a.TurnID {
		t.Fatalf("idempotent replay = %+v, %v", replay, err)
	}
	if _, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-a-again", directRequest("member-a", "a-again")); !errors.Is(err, ErrActive) {
		t.Fatalf("same member reentry = %v", err)
	}
	finished := map[string]any{"id": "member-a", "workspaceId": c.WorkspaceID, "conversationId": c.ID, "userId": "owner", "recommendationId": "member-a-recommendation", "status": "ready", "revision": 2, "agent": map[string]string{"executionKind": "fusion_managed_role", "assetId": "agent-a", "releaseVersion": "1.2.3", "displayName": "member-a"}, "lastOutput": "检查完成", "_invocationTurnId": a.TurnID}
	if _, err := s.Collaboration(ctx, c.WorkspaceID, c.ID, "members.update", api.Collaboration{ID: "member-a", Revision: 1, Value: encode(finished), Event: encode(map[string]any{"id": "member-a-finished", "conversationId": c.ID, "actorUserId": "owner"})}); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := s.db.QueryRowContext(ctx, `SELECT status FROM turns WHERE id=?`, a.TurnID).Scan(&status); err != nil || status != "succeeded" {
		t.Fatalf("finished member status = %q, %v", status, err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT status FROM turns WHERE id=?`, b.TurnID).Scan(&status); err != nil || status != "running" {
		t.Fatalf("other member status = %q, %v", status, err)
	}
	if _, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-a-after-completion", directRequest("member-a", "a-after-completion")); err != nil {
		t.Fatalf("completed member can dispatch while other member runs: %v", err)
	}
}

func TestDirectDispatchSQLiteMainTurnExclusion(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"queued", "running"} {
		t.Run(status, func(t *testing.T) {
			s, c := prepareDirectDispatchMembers(t)
			main := fixture(c.ID)
			main.CreateConversation = false
			main.Conversation = c
			if _, _, err := s.Accept(t.Context(), main, "main"); err != nil {
				t.Fatal(err)
			}
			if status == "running" {
				if err := s.Start(t.Context(), c.WorkspaceID, c.ID, main.Turn.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.DirectDispatch(t.Context(), c.WorkspaceID, c.ID, "dispatch", directRequest("member-a", status)); !errors.Is(err, ErrActive) {
				t.Fatalf("direct dispatch during %s main turn = %v", status, err)
			}
		})
	}
}

func TestDirectDispatchSQLiteRejectsInvalidAttribution(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		query string
	}{
		{"missing", `UPDATE messages SET document=json_remove(document,'$.recipient') WHERE id=?`},
		{"wrong kind", `UPDATE messages SET document=json_set(document,'$.recipient.kind','unknown') WHERE id=?`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c := prepareDirectDispatchMembers(t)
			ctx := context.Background()
			a := directRequest("member-a", "a")
			if _, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-a", a); err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.ExecContext(ctx, tc.query, a.MessageID); err != nil {
				t.Fatal(err)
			}
			if _, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-b", directRequest("member-b", "b")); !errors.Is(err, ErrActive) {
				t.Fatalf("dispatch beside invalidly attributed active turn = %v", err)
			}
		})
	}
}

func TestDirectDispatchSQLiteKeepsMainStartRule(t *testing.T) {
	t.Parallel()
	s, c := prepareDirectDispatchMembers(t)
	ctx := context.Background()
	a := directRequest("member-a", "a")
	if _, err := s.DirectDispatch(ctx, c.WorkspaceID, c.ID, "dispatch-a", a); err != nil {
		t.Fatal(err)
	}
	main := fixture(c.ID)
	main.CreateConversation = false
	main.Conversation = c
	if _, _, err := s.Accept(ctx, main, "main"); err != nil {
		t.Fatal(err)
	}
	if err := s.Start(ctx, c.WorkspaceID, c.ID, main.Turn.ID); !errors.Is(err, ErrActive) {
		t.Fatalf("main Start during direct turn = %v", err)
	}
}
