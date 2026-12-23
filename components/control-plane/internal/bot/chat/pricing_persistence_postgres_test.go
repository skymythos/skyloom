package workspaceagent_test

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	chattest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/chattest"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

func TestPostgresTurnPreservesFrozenPricing(t *testing.T) {
	repo, pool, workspace, user := newPostgresFixture(t, "pricing")
	svc, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	model := testModelLock
	model.Pricing = llmcost.Snapshot{ReleaseID: "release-1", Currency: "USD", Unit: llmcost.USDPerMillion, Prices: llmcost.Prices{Input: 1.25, Output: 3, CacheRead: .2, LongContext: &llmcost.LongContextPrices{ThresholdTokens: 1000, Input: 2, Output: 5}}}
	want := model.Pricing
	tier := *model.Pricing.Prices.LongContext
	want.Prices.LongContext = &tier
	accepted, err := svc.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, ConversationType: workspaceagent.ConversationTypeAssistantChat, Text: "pricing", IdempotencyKey: "pricing", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: model})
	if err != nil {
		t.Fatal(err)
	}
	model.Pricing.Prices.Input = 99
	model.Pricing.Prices.LongContext.Input = 99
	restarted, err := workspaceagent.NewPostgresRepository(pool)
	if err != nil {
		t.Fatal(err)
	}
	detail, err := restarted.GetConversation(t.Context(), user, workspace, accepted.Conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Turns) != 1 || !reflect.DeepEqual(detail.Turns[0].Model.Pricing, want) {
		t.Fatalf("persisted pricing=%+v want=%+v", detail.Turns[0].Model.Pricing, want)
	}
	lease, err := restarted.Claim(t.Context(), workspaceagent.ClaimRequest{WorkerID: "pricing", LeaseTTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lease.Turn.Model.Pricing, want) {
		t.Fatalf("claimed pricing=%+v want=%+v", lease.Turn.Model.Pricing, want)
	}
	if err = restarted.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_agent_turns SET model_pricing='{}' WHERE id=$1`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	legacy, err := workspaceagent.ScanTurn(pool.QueryRow(t.Context(), `SELECT `+workspaceagent.TurnColumns+` FROM workspace_agent_turns WHERE id=$1`, accepted.Turn.ID))
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Model.Pricing.Prices.Available() || llmcost.Estimate(llmcost.Usage{Input: 100}, legacy.Model.Pricing).Status != llmcost.StatusUnknown {
		t.Fatalf("legacy pricing=%+v", legacy.Model.Pricing)
	}

}

func TestCloneTurnPreservesIndependentLongContextPricing(t *testing.T) {
	original := workspaceagent.Turn{Model: testModelLock}
	original.Model.Pricing.Prices.LongContext = &llmcost.LongContextPrices{ThresholdTokens: 1000, Input: 2}
	copy := chattest.CloneTurn(original)
	copy.Model.Pricing.Prices.LongContext.Input = 9
	if original.Model.Pricing.Prices.LongContext.Input != 2 {
		t.Fatal("cloned pricing shared long-context tier")
	}
}

func TestPostgresPricingRejectsInvalidSnapshotWithoutAcceptingWork(t *testing.T) {
	repo, pool, workspace, user := newPostgresFixture(t, "invalid-pricing")
	svc, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	request := workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, Text: "pricing", IdempotencyKey: "invalid-pricing", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock}
	request.Model.Pricing.Prices.Input = math.NaN()
	if _, err = svc.StartTurn(t.Context(), request); !errors.Is(err, workspaceagent.ErrInvalid) {
		t.Fatalf("invalid pricing was accepted: %v", err)
	}
	var queued int
	if err = pool.QueryRow(t.Context(), `SELECT count(*) FROM workspace_agent_turn_jobs`).Scan(&queued); err != nil || queued != 0 {
		t.Fatalf("rejected pricing left queued work: count=%d err=%v", queued, err)
	}
	request.Model.Pricing = llmcost.Freeze("valid-price", llmcost.Prices{Input: 1})
	if _, err = svc.StartTurn(t.Context(), request); err != nil {
		t.Fatalf("rejected attempt poisoned idempotent acceptance: %v", err)
	}
}

func TestPostgresPricingReadRejectsCorruptSnapshot(t *testing.T) {
	repo, pool, workspace, user := newPostgresFixture(t, "corrupt-pricing")
	svc, err := workspaceagent.New(repo)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := svc.StartTurn(t.Context(), workspaceagent.StartTurnRequest{WorkspaceID: workspace, UserID: user, Text: "pricing", IdempotencyKey: "corrupt-pricing", PersonalMemorySnapshotID: "snapshot", PersonalMemorySnapshotSHA256: snapshotSHA256, Model: testModelLock})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(t.Context(), `UPDATE workspace_agent_turns SET model_pricing='{"prices":{"inputUsdPerMillion":"invalid"}}' WHERE id=$1`, accepted.Turn.ID); err != nil {
		t.Fatal(err)
	}
	_, err = repo.GetConversation(t.Context(), user, workspace, accepted.Conversation.ID)
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); !ok {
		t.Fatalf("corrupt pricing was silently treated as unknown: %v", err)
	}
}
