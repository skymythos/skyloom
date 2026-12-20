package application

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	chat "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	groups "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/groupchat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

type replyEmployeeFixture struct{ rootKind employee.Kind }

func (f replyEmployeeFixture) PrepareExecution(ctx context.Context, p iam.Principal, id string, scope employee.ExecutionScope) (employee.View, error) {
	return f.Get(ctx, p, id, scope)
}

func (f replyEmployeeFixture) Get(_ context.Context, p iam.Principal, id string, _ employee.ExecutionScope) (employee.View, error) {
	kind := employee.Root
	if id == "root-author" {
		kind = f.rootKind
	}
	return employee.View{Instance: employee.Instance{EmployeeID: id, OwnerUserID: p.SubjectID, Kind: kind, Lifecycle: employee.Active}, Readiness: employee.Readiness{State: employee.Ready}}, nil
}

func TestGroupReplyPublishesOnlyMatchingFinalRootOutput(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"public-final", "member-only", "wrong-snapshot", "wrong-assignment", "professional-author", "missing-author"} {
		t.Run(mode, func(t *testing.T) {
			f := newGroupExecutionFixture(t)
			if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); err != nil {
				t.Fatal(err)
			}
			instructions := &chat.InstructionSnapshot{Sources: []chat.InstructionSource{
				{Kind: "group_context", ID: f.q.SnapshotID, Enabled: true},
				{Kind: "employee_assignment", ID: f.q.EmployeeID, Enabled: true},
				{Kind: "employee_identity", ID: "root-author", Enabled: true},
			}}
			f.x.employees = replyEmployeeFixture{employee.Root}
			switch mode {
			case "wrong-snapshot":
				instructions.Sources[0].ID = "private-snapshot"
			case "wrong-assignment":
				instructions.Sources[1].ID = "another-employee"
			case "professional-author":
				f.x.employees = replyEmployeeFixture{employee.Professional}
			case "missing-author":
				instructions.Sources = instructions.Sources[:2]
			}
			f.chats.detail.Turns = []chat.Turn{{ID: "actual-turn", Status: chat.TurnSucceeded, Instructions: instructions}}
			f.chats.detail.Messages = []chat.Message{
				{TurnID: "another-turn", Role: "assistant", Text: "别的私人任务"},
				{TurnID: "actual-turn", Role: "assistant", Action: "role_agent_result", Text: "成员私有过程"},
				{TurnID: "actual-turn", Role: "tool", Text: "私人工具输出"},
			}
			if mode != "member-only" {
				message := chat.Message{TurnID: "actual-turn", Role: "assistant", Text: " 对群公开的最终回答 "}
				if mode == "public-final" {
					var composer chatcontent.Composer
					composer.AppendText(" 对群公开的")
					composer.Present("result", json.RawMessage(`{"schemaVersion":"fusion.ui/1","catalogVersion":"fusion.console/1","spec":{"root":{"component":"Summary","key":"result","props":{}}}}`))
					composer.AppendText("最终回答 ")
					message.Content = composer.Parts()
				}
				f.chats.detail.Messages = append(f.chats.detail.Messages, message)
			}
			err := reconcileGroupReplies(t.Context(), f.x.receipts.(postgresGroupExecutions), f.x, f.service, groupIMIdentityFixture{f.p})
			if err != nil && !errors.Is(err, groups.ErrConflict) {
				t.Fatal(err)
			}
			snap, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "public-final" {
				if len(snap.Messages) != 2 || snap.Messages[1].ActorID != "root-author" || snap.Messages[1].Text != "对群公开的最终回答" || snap.Messages[1].ReplyTo != f.q.MessageID {
					t.Fatalf("wrong public attribution/content: %+v", snap.Messages)
				}
				if len(snap.Messages[1].Content) != 3 || snap.Messages[1].Content[0].Type != "text" || snap.Messages[1].Content[1].ToolCallID != "result" || snap.Messages[1].Content[2].Type != "text" {
					t.Fatalf("formal ordered content not persisted: %#v", snap.Messages[1].Content)
				}
				if err = reconcileGroupReplies(t.Context(), f.x.receipts.(postgresGroupExecutions), f.x, f.service, groupIMIdentityFixture{f.p}); err != nil {
					t.Fatal(err)
				}
				again, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
				if err != nil || again.CutoffSeq != snap.CutoffSeq {
					t.Fatalf("reply replay duplicated: %v", err)
				}
			} else if len(snap.Messages) != 1 {
				t.Fatalf("private/unattributed reply leaked: %+v", snap.Messages)
			}
		})
	}
}

func TestGroupFailedReplyDoesNotPublishFailureDetails(t *testing.T) {
	t.Parallel()
	detail := chat.ConversationDetail{Messages: []chat.Message{{TurnID: "turn", Role: "assistant", Text: "secret failure stack or token"}}}
	if got := groupTurnReply(detail, "turn", chat.TurnFailed); got != "本次协作未完成，请在工作记录中查看失败原因。" {
		t.Fatalf("failure leaked: %s", got)
	}
	if got := groupTurnReply(detail, "turn", chat.TurnRunning); got != "" {
		t.Fatalf("incomplete reply published: %s", got)
	}
}

func TestGroupReplyUnavailableOwnersDoNotStarveReadyResult(t *testing.T) {
	t.Parallel()
	f := newGroupExecutionFixture(t)
	if _, err := f.x.Execute(t.Context(), f.p, "execute", f.q); err != nil {
		t.Fatal(err)
	}
	f.x.employees = replyEmployeeFixture{employee.Root}
	f.chats.detail.Turns = []chat.Turn{{ID: "actual-turn", Status: chat.TurnSucceeded, Instructions: &chat.InstructionSnapshot{Sources: []chat.InstructionSource{{Kind: "group_context", ID: f.q.SnapshotID, Enabled: true}, {Kind: "employee_assignment", ID: f.q.EmployeeID, Enabled: true}, {Kind: "employee_identity", ID: "root-author", Enabled: true}}}}}
	f.chats.detail.Messages = []chat.Message{{TurnID: "actual-turn", Role: "assistant", Text: "不能被离线队列饿死"}}
	store := f.x.receipts.(postgresGroupExecutions)
	_, err := store.pool.Exec(t.Context(), `INSERT INTO fusion_group_executions(id,owner_id,workspace_id,group_id,topic_id,message_id,employee_id,conversation_id,snapshot_id,cutoff_seq,request_digest,native_key,updated_at) SELECT 'offline-'||n, 'offline-owner', 'workspace', $1,$2,'message','employee','offline-conversation','snapshot',1,'digest','offline-key-'||n, now()-interval '1 hour' FROM generate_series(1,50) n`, f.g.ID, f.g.TopicID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err = reconcileGroupReplies(t.Context(), store, f.x, f.service, groupIMIdentityFixture{f.p}); err != nil {
			t.Fatal(err)
		}
	}
	snap, err := f.service.Context(t.Context(), f.p, groups.ReadRequest{GroupChatID: f.g.ID, TopicID: f.g.TopicID})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Messages) != 2 || snap.Messages[1].Text != "不能被离线队列饿死" {
		t.Fatalf("ready result starved behind unavailable owners: %+v", snap.Messages)
	}
}
