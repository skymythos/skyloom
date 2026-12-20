package workspaceagent_test

import (
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

// TestPostgresInstructionSnapshotSurvivesAcceptClaimAndReload 验证用户本轮
// 看到的指令快照确实由数据库保持，调用方修改返回对象不会篡改已冻结 Turn。
func TestPostgresInstructionSnapshotSurvivesAcceptClaimAndReload(t *testing.T) {
	repository, pool, workspaceID, userID := newPostgresFixture(t, "instruction-snapshot")
	service, err := workspaceagent.New(repository)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 9, 26, 10, 0, 0, 0, time.UTC)
	snapshot := &workspaceagent.InstructionSnapshot{CapturedAt: created, Sources: []workspaceagent.InstructionSource{
		{Kind: "personal", ID: userID, Name: "个人指令", Version: "3", Content: "请用中文", Enabled: true},
		{Kind: "system_skill", ID: "public::skill:review", Name: "review", Version: "1.0.0", Content: "审查变更时使用", Enabled: true, Digest: "sha256:fixed", Files: []api.InstructionFile{{Path: "SKILL.md", Content: []byte("---\nname: review\n---\n规则 A")}}},
	}}
	accepted, err := service.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspaceID, UserID: userID, Text: "审查代码", IdempotencyKey: "instruction-accept", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Instructions: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Turn.Instructions == nil || len(accepted.Turn.Instructions.Sources) != 2 {
		t.Fatalf("accepted snapshot = %#v", accepted.Turn.Instructions)
	}
	// 接受后修改原始输入和返回值；DB 中的冻结快照仍应是原始版本。
	snapshot.Sources[0].Content = "篡改输入"
	snapshot.Sources[1].Files[0].Content[0] = 'X'
	accepted.Turn.Instructions.Sources[0].Content = "篡改返回"
	accepted.Turn.Instructions.Sources[1].Files[0].Content[0] = 'Y'

	lease, err := repository.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "instruction-worker", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	assertFrozenInstructionSnapshot(t, lease.Turn.Instructions)
	lease.Turn.Instructions.Sources[1].Files[0].Content[0] = 'Z'

	// 生产启动会重放迁移；重放不能失败或改写已接受的快照。
	if err := repository.Migrate(t.Context()); err != nil {
		t.Fatalf("replay migrations: %v", err)
	}
	// 模拟进程重启后的新 Repository 实例，从同一数据库重新读取会话。
	reloaded, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := reloaded.GetConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID)
	if err != nil || len(detail.Turns) != 1 {
		t.Fatalf("reloaded detail = %#v, %v", detail, err)
	}
	assertFrozenInstructionSnapshot(t, detail.Turns[0].Instructions)
	detail.Turns[0].Instructions.Sources[1].Files[0].Content[0] = 'Q'
	again, err := reloaded.GetConversation(t.Context(), userID, workspaceID, accepted.Conversation.ID)
	if err != nil || len(again.Turns) != 1 {
		t.Fatalf("second read = %#v, %v", again, err)
	}
	assertFrozenInstructionSnapshot(t, again.Turns[0].Instructions)
}

func assertFrozenInstructionSnapshot(t *testing.T, snapshot *workspaceagent.InstructionSnapshot) {
	t.Helper()
	if snapshot == nil || !snapshot.CapturedAt.Equal(time.Date(2026, 9, 26, 10, 0, 0, 0, time.UTC)) || len(snapshot.Sources) != 2 || snapshot.Sources[0].Content != "请用中文" || snapshot.Sources[1].Version != "1.0.0" || snapshot.Sources[1].Digest != "sha256:fixed" || string(snapshot.Sources[1].Files[0].Content) != "---\nname: review\n---\n规则 A" {
		t.Fatalf("frozen snapshot changed: %#v", snapshot)
	}
}
