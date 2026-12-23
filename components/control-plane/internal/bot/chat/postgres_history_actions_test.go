package workspaceagent_test

import (
	"testing"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

func TestPostgresHistoryKeepsPendingAndApprovedActionSources(t *testing.T) {
	f := newHostedHistoryFixture(t, 120)
	_, err := f.repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_turns SET status='succeeded',completed_at=now() WHERE id=$1`, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_turn_jobs SET state='succeeded',completed_at=now() WHERE turn_id=$1`, f.accepted.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{UserID: f.user, WorkspaceID: f.workspace, ConversationID: f.accepted.Conversation.ID, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "current", IdempotencyKey: "current", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.repository.PoolForTest().Exec(t.Context(), `INSERT INTO workspace_agent_action_proposals(id,conversation_id,turn_id,workspace_id,user_id,kind,summary,payload,status,revision,created_at,updated_at) VALUES('outside-page',$1,$2,$3,$4,'task.create','Approve','{}','pending',1,now(),now())`, f.accepted.Conversation.ID, f.accepted.Turn.ID, f.workspace, f.user)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"pending", "approved"} {
		page := f.page(t, api.HistoryQuery{Limit: 10})
		if len(page.Proposals) != 1 || string(page.Proposals[0].Status) != status || len(page.Turns) != 2 || !containsMessageID(page.Messages, f.accepted.Message.ID) {
			t.Fatalf("missing %s authority: proposals=%+v turns=%d", status, page.Proposals, len(page.Turns))
		}
		if status != "pending" {
			continue
		}
		_, err = f.repository.PoolForTest().Exec(t.Context(), `UPDATE workspace_agent_action_proposals SET status='approved',decision='approve',decision_key='approval',decided_at=now() WHERE id='outside-page'`)
		if err != nil {
			t.Fatal(err)
		}
	}
}
