package agentconversation

import (
	"testing"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// TestRemovedShareSnapshotOperationsRejectWithoutWrites 防止旧 RPC 重新写入或读取分享消息。
func TestRemovedShareSnapshotOperationsRejectWithoutWrites(t *testing.T) {
	t.Parallel()
	fixture := openProjectGRPCFixture(t, &memberContextExecutor{})
	conversation := api.Conversation{ID: "group-conv", UserID: "owner", WorkspaceID: "ws", Type: "agent_session", AgentBotID: "assistant", AgentBotRevision: 1, Title: "群会话", RuntimeID: "codex", ActionMode: "automatic", ActionModeRevision: 1, EnvironmentGeneration: 7}
	if _, err := fixture.store.Prepare(t.Context(), conversation); err != nil {
		t.Fatal(err)
	}
	for _, request := range []api.Request{
		{Operation: "context.share", WorkspaceID: "ws", ConversationID: conversation.ID, IdempotencyKey: "share:old", Value: []byte(`{"text":"旧分享正文","bind":true}`)},
		{Operation: "context.share.get", WorkspaceID: "ws", ConversationID: conversation.ID, Value: []byte(`{"messageId":"share-old"}`)},
	} {
		response, err := api.Call(fixture.ctx, fixture.client, request)
		if err != nil || response.Error != ErrInvalid.Error() || len(response.Data) != 0 {
			t.Fatalf("removed operation %s = %+v, %v", request.Operation, response, err)
		}
	}
	var count int
	if err := fixture.store.db.QueryRowContext(t.Context(), `SELECT count(*) FROM messages WHERE conversation=?`, conversation.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("removed write changed messages: count=%d err=%v", count, err)
	}
	detail, err := fixture.store.Detail(t.Context(), "ws", conversation.ID)
	if err != nil || detail.Conversation.ContextStartAt != nil || len(detail.Turns) != 0 {
		t.Fatalf("removed write changed context: %+v, %v", detail, err)
	}
}
