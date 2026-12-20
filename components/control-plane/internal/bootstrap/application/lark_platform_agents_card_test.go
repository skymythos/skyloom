package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/channel/bot"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

func larkWaitingRun(workspace string) automation.Run {
	run := larkAgentsRun(workspace)
	run.Status, run.UpdatedAt = automation.StatusWaiting, time.UnixMilli(5000).UTC()
	run.Nodes[1].Status = automation.StatusWaiting
	return run
}

func larkRunCardInput(action, value string, run automation.Run) botchannel.ControlInput {
	card := &imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{RunID: run.ID, WorkspaceID: run.WorkspaceID, Version: 1}}
	return botchannel.ControlInput{Action: action, Value: value, Card: card}
}

func TestLarkAgentRunCardRefreshHasNoApprovals(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	run := larkWaitingRun(session.WorkspaceID)
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}, waitErr: errors.New("removed wait backend")}
	refreshed, err := backend.ProcessControl(t.Context(), actor, session, larkRunCardInput(imgateway.AgentRunRefresh, "run-1", run))
	if err != nil || len(refreshed.AgentRuns) != 1 {
		t.Fatal(refreshed, err)
	}
	view := refreshed.AgentRuns[0]
	if view.Version != 5000 || view.Digest != larkAgentRunDigest(run) || view.Terminal || len(view.Waits) != 0 || len(view.Outputs) != 1 {
		t.Fatalf("view = %+v", view)
	}
	for _, action := range []string{imgateway.AgentRunApprove, imgateway.AgentRunReject} {
		if _, err := backend.ProcessControl(t.Context(), actor, session, larkRunCardInput(action, "run-1:write", run)); !errors.Is(err, imgateway.ErrConflict) {
			t.Fatal(err)
		}
	}
	backend.AgentRuns = stubAgentRuns{}
	gone, err := backend.ProcessControl(t.Context(), actor, session, larkRunCardInput(imgateway.AgentRunRefresh, "run-1", run))
	if err != nil || !gone.KeepSession || len(gone.AgentRuns) != 0 {
		t.Fatal(gone, err)
	}
}

func TestLarkAgentRunRefreshOperation(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	run := larkAgentsRun(session.WorkspaceID)
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}}
	operation := botchannel.Execution{Kind: botchannel.AgentRunRefreshOperation, ID: run.ID, WorkspaceID: run.WorkspaceID, StartedAt: backend.Now(), Operation: true}
	refreshed, err := backend.AdvanceOperation(t.Context(), actor, session, operation)
	if err != nil || !refreshed.KeepSession || len(refreshed.AgentRuns) != 1 || refreshed.AgentRuns[0].RunID != run.ID {
		t.Fatalf("refresh = %#v, %v", refreshed, err)
	}
	if other, err := backend.AdvanceOperation(t.Context(), actor, session, botchannel.Execution{Kind: "unknown"}); err != nil || other.KeepSession || len(other.AgentRuns) != 0 {
		t.Fatalf("unknown operation = %#v, %v", other, err)
	}
	if _, err := backend.AdvanceOperation(t.Context(), botchannel.Actor{UserID: "someone-else"}, session, operation); err == nil {
		t.Fatal("refresh accepted another actor")
	}
	if abandoned := backend.AbandonOperation(session, operation); !abandoned.KeepSession || len(abandoned.AgentRuns) != 0 {
		t.Fatalf("abandon = %#v", abandoned)
	}
	if _, expired := backend.ExpireOperation(session, operation); expired {
		t.Fatal("fresh refresh expired")
	}
	operation.StartedAt = backend.Now().Add(-15 * time.Minute)
	if _, expired := backend.ExpireOperation(session, operation); expired {
		t.Fatal("15m refresh expired prematurely before 30m timeout")
	}
	operation.StartedAt = backend.Now().Add(-larkAgentRunRefreshTimeout)
	if result, expired := backend.ExpireOperation(session, operation); !expired || !result.KeepSession {
		t.Fatalf("old refresh = %#v, %v", result, expired)
	}
	backend.AgentRuns = nil
	if disabled, err := backend.AdvanceOperation(t.Context(), actor, session, operation); err != nil || !disabled.KeepSession || len(disabled.AgentRuns) != 0 {
		t.Fatalf("disabled = %#v, %v", disabled, err)
	}
}

func TestLarkAgentRunSelectionAndStatusUsePlainReplies(t *testing.T) {
	t.Parallel()
	backend, actor, session := newLarkAgentsBackend(t)
	run := larkAgentsRun(session.WorkspaceID)
	backend.AgentRuns = stubAgentRuns{runs: []automation.Run{run}}
	selected, err := backend.Process(t.Context(), actor, session, botchannel.Input{Command: "automations", Args: []string{run.ID}})
	if err != nil || len(selected.AgentRuns) != 0 || !selected.PlainText || selected.KeepSession || !strings.Contains(selected.Text, "已选择运行：run-1") {
		t.Fatalf("select = %#v, %v", selected, err)
	}
	status, err := backend.Process(t.Context(), actor, selected.Session, botchannel.Input{Command: "status"})
	if err != nil || len(status.AgentRuns) != 0 || !status.PlainText || !strings.Contains(status.Text, "运行 run-1：执行中") {
		t.Fatalf("status = %#v, %v", status, err)
	}
	result, err := backend.Process(t.Context(), actor, selected.Session, botchannel.Input{Command: "result"})
	if err != nil || len(result.AgentRuns) != 0 {
		t.Fatalf("result = %#v, %v", result, err)
	}
}

func TestLarkAgentRunViewDetails(t *testing.T) {
	t.Parallel()
	run := larkAgentsRun("w")
	run.Nodes[0].StartedAt, run.Nodes[0].FinishedAt = time.Unix(10, 0), time.Unix(22, 0)
	run.Nodes = append(run.Nodes, automation.NodeResult{ID: "bad", Status: automation.NodeSucceeded, Output: map[string]any{"x": func() {}}})
	view := larkAgentRunView(run, "")
	if view.Nodes[0].Duration != "12s" || view.Nodes[1].Duration != "" || len(view.Outputs) != 1 || view.Version != 1 {
		t.Fatalf("view = %#v", view)
	}
	before := larkAgentRunDigest(run)
	run.Nodes[1].Status = automation.NodeSucceeded
	if larkAgentRunDigest(run) == before {
		t.Fatal("digest ignores node status")
	}
}

type stubRunCardStore struct {
	cards    []botchannel.Reply
	afters   []string
	enqueued []botchannel.Job
	listErr  error
}

func (s *stubRunCardStore) ListOpenAgentRunCards(_ context.Context, _, _, after string, _ time.Time, _ int) ([]botchannel.Reply, error) {
	s.afters = append(s.afters, after)
	return s.cards, s.listErr
}

func (s *stubRunCardStore) EnqueueOperation(_ context.Context, job botchannel.Job) error {
	s.enqueued = append(s.enqueued, job)
	return nil
}

type stubRunDigests map[string]string

func (s stubRunDigests) RunDigest(_ context.Context, _, runID string) (string, error) {
	switch digest := s[runID]; digest {
	case "":
		return "", agentsservice.ErrNotFound
	case "error":
		return "", errors.New("store down")
	default:
		return digest, nil
	}
}

func larkRunCard(runID, digest string) botchannel.Reply {
	session := botchannel.Session{Provider: "lark", TenantID: "tenant", ChatID: "chat", UserID: "user"}
	return botchannel.Reply{ID: "agent-run:" + runID, Session: &session, View: &imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{RunID: runID, WorkspaceID: "w", Digest: digest}}}
}

func TestLarkAgentRunWatcherEnqueuesChangedCards(t *testing.T) {
	t.Parallel()
	store := &stubRunCardStore{cards: []botchannel.Reply{larkRunCard("same", "d1"), larkRunCard("changed", "d1"), larkRunCard("gone", "d1"), larkRunCard("broken", "d1")}}
	watcher := &larkAgentRunWatcher{store: store, runs: stubRunDigests{"same": "d1", "changed": "d2", "broken": "error"}, now: func() time.Time { return time.Unix(50, 0).UTC() }}
	err := watcher.Scan(t.Context())
	if err == nil || !strings.Contains(err.Error(), "store down") {
		t.Fatalf("Scan() error = %v", err)
	}
	if len(store.enqueued) != 1 || store.enqueued[0].Execution.ID != "changed" || watcher.after != "" {
		t.Fatalf("enqueued = %#v after = %q", store.enqueued, watcher.after)
	}
	page := make([]botchannel.Reply, larkAgentRunScanPage)
	for i := range page {
		page[i] = larkRunCard("same", "d1")
	}
	page[len(page)-1].ID = "agent-run:last"
	store.cards = page
	if err := watcher.Scan(t.Context()); err != nil || watcher.after != "agent-run:last" {
		t.Fatalf("full page: err = %v after = %q", err, watcher.after)
	}
	store.listErr = errors.New("db down")
	if err := watcher.Scan(t.Context()); err == nil {
		t.Fatal("list failure hidden")
	}
	store.cards, store.listErr = []botchannel.Reply{{ID: "draft", Session: page[0].Session, View: &imgateway.ConversationView{AgentRun: &imgateway.AgentRunView{RunID: "same", Digest: "old"}}}}, nil
	store.cards[0].Session = nil
	if err := watcher.Scan(t.Context()); err != nil || len(store.enqueued) != 1 {
		t.Fatalf("card without session: err = %v enqueued = %d", err, len(store.enqueued))
	}
}

func TestLarkAgentRunWatcherRunStopsWithContext(t *testing.T) {
	t.Parallel()
	var nilWatcher *larkAgentRunWatcher
	nilWatcher.Run(t.Context(), time.Millisecond, func(error) { t.Fatal("nil watcher reported") })
	store := &stubRunCardStore{listErr: errors.New("db down")}
	watcher := &larkAgentRunWatcher{store: store, runs: stubRunDigests{}, now: time.Now}
	ctx, cancel := context.WithCancel(t.Context())
	errs := 0
	watcher.Run(ctx, time.Millisecond, func(error) {
		if errs++; errs == 2 {
			cancel()
		}
	})
	if errs < 2 || len(store.afters) < 2 {
		t.Fatalf("errors = %d scans = %d", errs, len(store.afters))
	}
	channel := &larkPlatformChannel{store: nil}
	if channel.agentRunWatcher("lark", "tenant") != nil {
		t.Fatal("watcher without run card store")
	}
}

type larkDigestStore struct {
	agentsservice.Store
	run automation.Run
}

func (s larkDigestStore) GetRun(context.Context, string, string) (automation.Run, error) {
	return s.run, nil
}

func TestLarkAgentRunBridgeReadsDigests(t *testing.T) {
	t.Parallel()
	var unbound *larkAgentRunBridge
	if _, err := unbound.RunDigest(t.Context(), "w", "run-1"); !errors.Is(err, agentsservice.ErrUnavailable) {
		t.Fatalf("RunDigest() = %v", err)
	}
	run := larkAgentsRun("w")
	bridge := &larkAgentRunBridge{service: &agentsservice.Service{Store: larkDigestStore{run: run}}}
	if digest, err := bridge.RunDigest(t.Context(), "w", run.ID); err != nil || digest != larkAgentRunDigest(run) {
		t.Fatalf("RunDigest() = %q, %v", digest, err)
	}
	if _, err := bridge.RunDigest(t.Context(), "other", run.ID); !errors.Is(err, agentsservice.ErrNotFound) {
		t.Fatalf("RunDigest(other Workspace) = %v", err)
	}
	channel := &larkPlatformChannel{store: larkRunCardBotStore{stubRunCardStore: &stubRunCardStore{}}, agentRuns: bridge}
	if watcher := channel.agentRunWatcher("lark", "tenant"); watcher == nil || watcher.provider != "lark" || watcher.tenant != "tenant" || watcher.now().IsZero() {
		t.Fatalf("watcher = %#v", watcher)
	}
}

type larkRunCardBotStore struct {
	botchannel.Store
	*stubRunCardStore
}
