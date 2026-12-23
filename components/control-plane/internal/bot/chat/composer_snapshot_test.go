package workspaceagent_test

import (
	"errors"
	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"testing"
	"time"
)

func TestMemoryComposerSnapshotsSurviveCallerMutationAndRejectChangedRetry(t *testing.T) {
	checkComposerSnapshots(t, chattest.NewMemoryRepository(), "ws", "owner")
}
func TestPostgresComposerSnapshotsSurviveClaimAndReload(t *testing.T) {
	r, _, ws, user := newPostgresFixture(t, "composer-snapshots")
	checkComposerSnapshots(t, r, ws, user)
}
func checkComposerSnapshots(t *testing.T, r workspaceagent.Repository, ws, user string) {
	t.Helper()
	s, _ := workspaceagent.New(r)
	q := workspaceagent.StartTurnRequest{WorkspaceID: ws, UserID: user, Text: "frozen", IdempotencyKey: "one", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Thinking: &native.ThinkingSelection{ConfigID: "native-effort", Value: "high"}, MCPSelection: &artifactruntime.Selection{EnvironmentID: "dev", Artifacts: []artifactruntime.Binding{{Kind: "mcp", ID: "asset", Version: "1", TemplateVersion: "1"}}}}
	first, err := s.StartTurn(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	q.Thinking.Value = "low"
	q.MCPSelection.Artifacts[0].Version = "changed"
	detail, err := r.GetConversation(t.Context(), user, ws, first.Conversation.ID)
	if err != nil || detail.Turns[0].Thinking.Value != "high" || detail.Turns[0].MCPSelection.Artifacts[0].Version != "1" {
		t.Fatal("snapshot aliases caller", detail, err)
	}
	if _, err = s.StartTurn(t.Context(), q); !errors.Is(err, workspaceagent.ErrIdempotencyConflict) {
		t.Fatal("changed native setting accepted:", err)
	}
	lease, err := r.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "worker", LeaseTTL: time.Minute})
	if err != nil || lease.Turn.Thinking.Value != "high" || lease.Turn.MCPSelection.EnvironmentID != "dev" {
		t.Fatal(lease, err)
	}
}
