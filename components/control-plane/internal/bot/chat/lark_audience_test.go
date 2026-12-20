package workspaceagent_test

import (
	"context"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
	"testing"
)

func TestTrustedLarkAudienceRejectsSharedTurnWithoutProof(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	turn := workspaceagent.Turn{ID: "turn-a", UserID: principal.SubjectID, WorkspaceID: "workspace-a", ConversationID: "conversation-a", PersonalMemorySnapshotID: workspaceagent.SharedContextSnapshotID}
	if group, provider, tenant, shared, ok := workspaceagent.TrustedLarkAudience(t.Context(), principal, turn); group != "" || provider != "" || tenant != "" || !shared || ok {
		t.Fatalf("缺少群 proof 被当成私人范围: group=%q provider=%q tenant=%q shared=%v ok=%v", group, provider, tenant, shared, ok)
	}
}

func TestTrustedLarkAudienceBindsVerifiedProviderAndTenant(t *testing.T) {
	principal := iam.Principal{SubjectID: "user-a", WorkspaceIDs: []string{"workspace-a"}}
	_, fixture := sharedFixture(t)
	turn := workspaceagent.Turn{ID: "turn-a", UserID: principal.SubjectID, WorkspaceID: fixture.WorkspaceID, ConversationID: fixture.ConversationID, PersonalMemorySnapshotID: workspaceagent.SharedContextSnapshotID}
	makeContext := func() context.Context {
		fixture.Snapshot.Digest = gc.SnapshotDigest(fixture.Snapshot)
		fixture.Snapshot.SnapshotID = fixture.Snapshot.Digest
		ctx, err := workspaceagent.WithSharedGroupContext(t.Context(), fixture)
		if err != nil {
			t.Fatal(err)
		}
		turn.Instructions = &workspaceagent.InstructionSnapshot{Sources: []workspaceagent.InstructionSource{{Kind: "group_context", ID: fixture.Snapshot.SnapshotID, Digest: fixture.Snapshot.Digest}}}
		return ctx
	}
	ctx := makeContext()
	if _, _, _, _, ok := workspaceagent.TrustedLarkAudience(ctx, principal, turn); ok {
		t.Fatal("群快照没有供应商命名空间时开放工具")
	}
	fixture.Snapshot.Messages[0].ExternalAuthor = &gc.ExternalAuthor{Provider: "feishu", TenantID: "tenant-a", AppID: "app", Subject: "ou_sender"}
	ctx = makeContext()
	if group, provider, tenant, shared, ok := workspaceagent.TrustedLarkAudience(ctx, principal, turn); group != "group" || provider != "feishu" || tenant != "tenant-a" || !shared || !ok {
		t.Fatalf("原群命名空间丢失: %q %q %q %v %v", group, provider, tenant, shared, ok)
	}
	fixture.Snapshot.Messages = append(fixture.Snapshot.Messages, gc.Event{MessageID: "two", Seq: 2, Revision: 1, ExternalAuthor: &gc.ExternalAuthor{Provider: "lark", TenantID: "tenant-a", AppID: "app", Subject: "ou_other"}})
	ctx = makeContext()
	if _, _, _, _, ok := workspaceagent.TrustedLarkAudience(ctx, principal, turn); ok {
		t.Fatal("混合供应商品牌被当作同一个群范围")
	}
}
