package application

import (
	"context"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	observabilityrun "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	developmentenvironment "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/development"
	observabilityruntest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/observabilityruntest"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type observabilityDetailFake struct{ seen map[string]bool }

func (f *observabilityDetailFake) GetObservabilityRun(_ context.Context, _, id string) (remotetask.ObservabilityRunDetail, error) {
	f.seen[id] = true
	return remotetask.ObservabilityRunDetail{}, nil
}

type observabilityLocalFake struct {
	items   []api.ObservabilitySnapshot
	bind    api.ObservabilityBinding
	reads   int
	acks    int
	ackFail bool
}

func (f *observabilityLocalFake) PendingObservability(context.Context, string) ([]api.ObservabilitySnapshot, error) {
	f.reads++
	return f.items, nil
}
func (f *observabilityLocalFake) AckObservability(context.Context, string, api.ObservabilitySnapshot) error {
	f.acks++
	if f.ackFail {
		return errors.New("ack unavailable")
	}
	return nil
}
func (f *observabilityLocalFake) GetObservabilityBinding(context.Context, string, string, string) (api.ObservabilityBinding, error) {
	return f.bind, nil
}

type observabilityRunFake struct {
	*observabilityrun.Service
	fail bool
}

func (f *observabilityRunFake) ApplySourceSnapshot(ctx context.Context, user string, snapshot api.ObservabilitySnapshot) (observabilityrun.Run, error) {
	if f.fail {
		return observabilityrun.Run{}, errors.New("pg unavailable")
	}
	return f.Service.ApplySourceSnapshot(ctx, user, snapshot)
}

func TestConversationObservabilityRetriesPGAndAckFailures(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	item := api.ObservabilitySnapshot{SchemaVersion: 1, SourceEpoch: "epoch", Revision: 1, WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", RunID: api.ObservabilityRunID("ws", "turn"), Status: "running", CreatedAt: now.Add(-time.Second), StartedAt: now}
	local := &observabilityLocalFake{items: []api.ObservabilitySnapshot{item}, bind: api.ObservabilityBinding{ConversationID: "conv", WorkspaceID: "ws", UserID: "owner", Type: string(workspaceagent.ConversationTypeAgentSession)}}
	runs := &observabilityRunFake{Service: observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now), fail: true}
	collector := conversationObservability{local: local, principals: &learningPrincipalsFake{p: iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}, runs: runs}
	owners := learningOwnersFake{records: []developmentenvironment.PersonalEnvironment{{UserID: "owner", DesiredState: developmentenvironment.DesiredRunning}}}
	if _, err := collectConversationObservability(t.Context(), owners, &collector); err == nil || local.acks != 0 {
		t.Fatalf("PG failure acknowledged: ack=%d err=%v", local.acks, err)
	}
	runs.fail, local.ackFail = false, true
	if _, err := collectConversationObservability(t.Context(), owners, &collector); err == nil || local.acks != 1 {
		t.Fatalf("ACK failure not retained: ack=%d err=%v", local.acks, err)
	}
	local.ackFail = false
	if _, err := collectConversationObservability(t.Context(), owners, &collector); err != nil || local.acks != 2 {
		t.Fatalf("replay failed: ack=%d err=%v", local.acks, err)
	}
	got, err := runs.GetByTask(t.Context(), "ws", "turn")
	if err != nil || got.OwnerUserID != "owner" || got.SourceRevision != 1 {
		t.Fatalf("run=%+v err=%v", got, err)
	}
	foreign := item
	foreign.WorkspaceID = "foreign"
	local.items = []api.ObservabilitySnapshot{foreign, item}
	if _, err := collectConversationObservability(t.Context(), owners, &collector); err == nil || local.acks != 3 {
		t.Fatalf("foreign workspace blocked valid turn or was acknowledged: ack=%d err=%v", local.acks, err)
	}
	owners.records[0].DesiredState = developmentenvironment.DesiredStopped
	if _, err := collectConversationObservability(t.Context(), owners, &collector); err != nil || local.reads != 4 {
		t.Fatalf("stopped PDE polled: reads=%d err=%v", local.reads, err)
	}
}

func TestConversationObservabilityDetailRefreshRotatesBeyondFirstFour(t *testing.T) {
	t.Parallel()
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	now := time.Now().UTC()
	for _, turn := range []string{"turn-1", "turn-2", "turn-3", "turn-4", "turn-5"} {
		item := api.ObservabilitySnapshot{SchemaVersion: 1, SourceEpoch: "epoch", Revision: 1,
			WorkspaceID: "ws", ConversationID: "conv", TurnID: turn, RunID: api.ObservabilityRunID("ws", turn),
			Status: "queued", CreatedAt: now}
		if _, err := service.ApplySourceSnapshot(t.Context(), "owner", item); err != nil {
			t.Fatal(err)
		}
	}
	detail := &observabilityDetailFake{seen: map[string]bool{}}
	collector := conversationObservability{runs: service, detail: detail}
	for range 2 {
		if err := collector.refreshOwnerDetails(t.Context(), iam.Principal{SubjectID: "owner", WorkspaceIDs: []string{"ws"}}); err != nil {
			t.Fatal(err)
		}
	}
	if len(detail.seen) != 5 {
		t.Fatalf("refresh starved later runs: seen=%d cursor=%v", len(detail.seen), collector.page)
	}
}

// 源会话在终态入箱后立即软删，后台仍以专用元数据绑定验证归属并收敛终态。
func TestConversationObservabilityCollectsTerminalAfterSourceDeletion(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	item := api.ObservabilitySnapshot{SchemaVersion: 1, SourceEpoch: "epoch", Revision: 2, WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", RunID: api.ObservabilityRunID("ws", "turn"), Status: "succeeded", CreatedAt: now.Add(-time.Minute), StartedAt: now.Add(-30 * time.Second), EndedAt: &now, SourceDeleted: true, UsageKnown: true, InputTokens: 12}
	local := &observabilityLocalFake{items: []api.ObservabilitySnapshot{item}, bind: api.ObservabilityBinding{ConversationID: "conv", WorkspaceID: "ws", UserID: "owner", Type: string(workspaceagent.ConversationTypeAgentSession), Deleted: true}}
	runs := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	collector := conversationObservability{local: local, principals: &learningPrincipalsFake{p: iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}, runs: runs}
	if err := collector.collectOwner(t.Context(), "owner", true); err != nil {
		t.Fatal(err)
	}
	got, err := runs.GetByTask(t.Context(), "ws", "turn")
	if err != nil || local.acks != 1 || got.Status != "completed" || got.DeletedAt == nil || got.InputTokens != 12 {
		t.Fatalf("run=%+v acks=%d err=%v", got, local.acks, err)
	}
	local.bind.UserID = "other"
	if err = collector.collectOwner(t.Context(), "owner", true); err == nil || local.acks != 1 {
		t.Fatalf("foreign deleted binding accepted: %v", err)
	}
}

// 终态摘要已同步后PDE停止，批量出口的迟到trace仍由后台PG/Greptime补刷，无源RPC。
func TestConversationObservabilityRefreshesDetailsAfterPDEStops(t *testing.T) {
	t.Parallel()
	service := observabilityrun.NewService(observabilityruntest.NewMemoryRepository(), time.Now)
	now := time.Now().UTC()
	item := api.ObservabilitySnapshot{SchemaVersion: 1, SourceEpoch: "epoch", Revision: 1, WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn-stopped", RunID: api.ObservabilityRunID("ws", "turn-stopped"), Status: "succeeded", CreatedAt: now.Add(-time.Minute), StartedAt: now.Add(-time.Second), EndedAt: &now}
	if _, err := service.ApplySourceSnapshot(t.Context(), "owner", item); err != nil {
		t.Fatal(err)
	}
	local := &observabilityLocalFake{}
	detail := &observabilityDetailFake{seen: map[string]bool{}}
	collector := conversationObservability{local: local, runs: service, detail: detail, principals: &learningPrincipalsFake{p: iam.Principal{SubjectID: "owner", Status: iam.UserActive, WorkspaceIDs: []string{"ws"}}}}
	owners := learningOwnersFake{records: []developmentenvironment.PersonalEnvironment{{UserID: "owner", DesiredState: developmentenvironment.DesiredStopped}}}
	if _, err := collectConversationObservability(t.Context(), owners, &collector); err != nil {
		t.Fatal(err)
	}
	if local.reads != 0 || len(detail.seen) != 1 {
		t.Fatalf("source reads=%d details=%v", local.reads, detail.seen)
	}
}
