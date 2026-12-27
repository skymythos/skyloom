package threadsettlement

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	native "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

type spyRepo struct {
	now         time.Time
	root        collaborationrun.Root
	execution   collaborationrun.ThreadExecution
	completed   int
	diagnostics []string
}

func (r *spyRepo) Now(context.Context) (time.Time, error) { return r.now, nil }
func (r *spyRepo) GetRoot(context.Context, string) (collaborationrun.Root, error) {
	return r.root, nil
}
func (r *spyRepo) RequestStop(context.Context, string, collaborationrun.StopKind, string) (collaborationrun.Root, bool, error) {
	r.root.State = collaborationrun.RootCancelling
	return r.root, true, nil
}
func (r *spyRepo) ThreadExecution(context.Context, string) (collaborationrun.ThreadExecution, error) {
	return r.execution, nil
}
func (r *spyRepo) PendingThreadExecutions(context.Context, string) ([]collaborationrun.ThreadExecution, error) {
	return []collaborationrun.ThreadExecution{r.execution}, nil
}
func (r *spyRepo) CompleteThreadExecution(_ context.Context, _ string, _ int64, status string, usage json.RawMessage) error {
	r.completed++
	r.execution.State = collaborationrun.ThreadTerminal
	r.execution.TerminalStatus = status
	r.execution.RawUsage = usage
	return nil
}
func (r *spyRepo) RecordThreadExecutionWorkBinding(context.Context, string, string, uint64, uint64) error {
	return nil
}
func (r *spyRepo) RecordThreadExecutionDiagnostic(_ context.Context, _, stage, code string, _ time.Duration) error {
	r.diagnostics = append(r.diagnostics, stage+":"+code)
	return nil
}

type displayOnlyChat struct {
	calls int
}

func (d *displayOnlyChat) GetConversation(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	d.calls++
	return workspaceagent.ConversationDetail{}, nil
}

type fakeFallback struct {
	detail workspaceagent.ConversationDetail
}

func (f fakeFallback) GetConversationEvidence(context.Context, identity.Principal, string, string) (workspaceagent.ConversationDetail, error) {
	return f.detail, nil
}

type fakeStopper struct {
	proof api.TurnStopped
}

func (f fakeStopper) WaitThreadTurnStopped(context.Context, string, string, string, string) (api.TurnStopped, error) {
	return f.proof, nil
}

func testProjectUsage(events []workspaceagent.Event, turn string) (json.RawMessage, error) {
	facts := []api.TurnUsage{}
	for _, event := range events {
		if event.TurnID != turn || event.Type != workspaceagent.EventAgentACP {
			continue
		}
		var value native.Event
		if err := json.Unmarshal(event.Data, &value); err != nil {
			return nil, err
		}
		switch value.Kind {
		case "usage", "completed", "failed":
			facts = append(facts, api.TurnUsage{Sequence: value.Sequence, Kind: value.Kind, Scope: value.UsageScope, InputTokens: value.InputTokens, OutputTokens: value.OutputTokens, ReasoningTokens: value.ReasoningTokens, CacheReadTokens: value.CacheReadTokens, CacheWriteTokens: value.CacheWriteTokens, ReportedCostUSD: value.ReportedCostUSD, ReasoningIncludedInOutput: value.ReasoningIncludedInOutput})
		}
	}
	return json.Marshal(facts)
}

func TestShadowUsageMatchesChatbridgeAndExcludesNativePass(t *testing.T) {
	cost := 0.25
	marshal := func(ev native.Event) json.RawMessage {
		raw, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	events := []workspaceagent.Event{
		{TurnID: "turn-1", Type: workspaceagent.EventAgentACP, Data: marshal(native.Event{Sequence: 1, Kind: "usage", UsageScope: "turn", InputTokens: 40, OutputTokens: 10})},
		{TurnID: "turn-1", Type: workspaceagent.EventAgentACP, Data: marshal(native.Event{Sequence: 2, Kind: "native_pass", UsageScope: "native_prompt_unverified", InputTokens: 999, OutputTokens: 999})},
		{TurnID: "turn-1", Type: workspaceagent.EventAgentACP, Data: marshal(native.Event{Sequence: 3, Kind: "completed", UsageScope: "turn_total", InputTokens: 60, OutputTokens: 15, ReportedCostUSD: &cost, ReasoningIncludedInOutput: true})},
		{TurnID: "other-turn", Type: workspaceagent.EventAgentACP, Data: marshal(native.Event{Sequence: 4, Kind: "usage", InputTokens: 500})},
	}
	wantRaw, err := testProjectUsage(events, "turn-1")
	if err != nil {
		t.Fatal(err)
	}
	exec := collaborationrun.ThreadExecution{
		ID:                   "exec-1",
		RootID:               "root-1",
		OwnerUserID:          "owner",
		WorkspaceID:          "ws",
		ParentConversationID: "parent",
		SourceTurnID:         "src",
		ConversationID:       "child",
		TurnID:               "turn-1",
		StartKey:             "key-1",
		Target:               collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "env-1", Generation: 7},
		State:                collaborationrun.ThreadAccepted,
		Revision:             2,
	}
	repo := &spyRepo{now: time.Now().UTC(), root: collaborationrun.Root{ID: "root-1", State: collaborationrun.RootActive, Limits: collaborationrun.Limits{BudgetMode: collaborationrun.BudgetNone}}, execution: exec}
	settler := New(Config{
		Repo: repo,
		Authority: func(_ context.Context, owner, ws string) (identity.Principal, error) {
			return identity.Principal{SubjectID: owner, Status: identity.UserActive, WorkspaceIDs: []string{ws}}, nil
		},
		PinTarget: func(ctx context.Context, _ string, _ collaborationrun.ExecutionTarget) (context.Context, error) {
			return ctx, nil
		},
		ProjectUsage: testProjectUsage,
		Fallback: fakeFallback{detail: workspaceagent.ConversationDetail{
			Conversation: workspaceagent.Conversation{ID: "child", ThreadID: "child", ParentConversationID: "parent", UserID: "owner", WorkspaceID: "ws", EnvironmentGeneration: 7},
			Turns:        []workspaceagent.Turn{{ID: "turn-1", ConversationID: "child", WorkspaceID: "ws", UserID: "owner", ThreadSourceTurnID: "src", Status: workspaceagent.TurnSucceeded}},
			Events:       events,
		}},
		Stopper: fakeStopper{proof: api.TurnStopped{Stopped: true, WorkspaceID: "ws", ConversationID: "child", TurnID: "turn-1", RuntimeGeneration: 7, Status: "succeeded"}},
	})
	if err = settler.Advance(t.Context(), exec); err != nil {
		t.Fatal(err)
	}
	if repo.completed != 1 || string(repo.execution.RawUsage) != string(wantRaw) {
		t.Fatalf("shadow usage mismatch:\n got=%s\nwant=%s\ncompleted=%d", repo.execution.RawUsage, wantRaw, repo.completed)
	}
}

func TestSettlerNeverFallsBackToDisplayGetConversation(t *testing.T) {
	exec := collaborationrun.ThreadExecution{
		ID:                   "exec-1",
		RootID:               "root-1",
		OwnerUserID:          "owner",
		WorkspaceID:          "ws",
		ParentConversationID: "parent",
		SourceTurnID:         "src",
		ConversationID:       "child",
		TurnID:               "turn-1",
		StartKey:             "key-1",
		Target:               collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "env-1", Generation: 7},
		State:                collaborationrun.ThreadAccepted,
		Revision:             2,
	}
	repo := &spyRepo{now: time.Now().UTC(), root: collaborationrun.Root{ID: "root-1", State: collaborationrun.RootActive, Limits: collaborationrun.Limits{BudgetMode: collaborationrun.BudgetNone}}, execution: exec}
	display := &displayOnlyChat{}
	var anyChat any = display
	cfg := Config{
		Repo: repo,
		Authority: func(_ context.Context, owner, ws string) (identity.Principal, error) {
			return identity.Principal{SubjectID: owner, Status: identity.UserActive, WorkspaceIDs: []string{ws}}, nil
		},
		PinTarget: func(ctx context.Context, _ string, _ collaborationrun.ExecutionTarget) (context.Context, error) {
			return ctx, nil
		},
	}
	if fallback, ok := anyChat.(EvidenceFallback); ok {
		cfg.Fallback = fallback
	}
	err := New(cfg).Advance(t.Context(), exec)
	if !errors.Is(err, collaborationrun.ErrAuthorityDependency) {
		t.Fatalf("error = %v, want ErrAuthorityDependency", err)
	}
	if display.calls != 0 || repo.completed != 0 {
		t.Fatalf("unexpected fallback call or completion: calls=%d completed=%d", display.calls, repo.completed)
	}
}

func TestAcceptedMissingTurnIsNeverSettledAsNeverStarted(t *testing.T) {
	now := time.Now().UTC()
	exec := collaborationrun.ThreadExecution{
		ID:                   "exec-1",
		RootID:               "root-1",
		OwnerUserID:          "owner",
		WorkspaceID:          "ws",
		ParentConversationID: "parent",
		SourceTurnID:         "src",
		ConversationID:       "child",
		TurnID:               "turn-1",
		StartKey:             "key-1",
		Target:               collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "env-1", Generation: 7},
		State:                collaborationrun.ThreadCancelRequested,
		AcceptedAt:           &now,
		Revision:             3,
	}
	repo := &spyRepo{now: now, root: collaborationrun.Root{ID: "root-1", State: collaborationrun.RootActive, Limits: collaborationrun.Limits{BudgetMode: collaborationrun.BudgetNone}}, execution: exec}
	settler := New(Config{
		Repo: repo,
		Authority: func(_ context.Context, owner, ws string) (identity.Principal, error) {
			return identity.Principal{SubjectID: owner, Status: identity.UserActive, WorkspaceIDs: []string{ws}}, nil
		},
		PinTarget: func(ctx context.Context, _ string, _ collaborationrun.ExecutionTarget) (context.Context, error) {
			return ctx, nil
		},
		Fallback: fakeFallback{detail: workspaceagent.ConversationDetail{Conversation: workspaceagent.Conversation{ID: "child", UserID: "owner", WorkspaceID: "ws"}}},
	})
	err := settler.Advance(t.Context(), exec)
	var se *StageError
	if !errors.Is(err, collaborationrun.ErrExecutionUnverifiable) || !errors.As(err, &se) || se.Code != "accepted_turn_missing" {
		t.Fatalf("error = %v, want accepted_turn_missing unverifiable", err)
	}
	if repo.completed != 0 {
		t.Fatal("accepted missing turn was settled")
	}
}

func TestInspectEvidenceIsReadOnly(t *testing.T) {
	exec := collaborationrun.ThreadExecution{
		ID:                   "exec-1",
		RootID:               "root-1",
		OwnerUserID:          "owner",
		WorkspaceID:          "ws",
		ParentConversationID: "parent",
		SourceTurnID:         "src",
		ConversationID:       "child",
		TurnID:               "turn-1",
		StartKey:             "key-1",
		Target:               collaborationrun.ExecutionTarget{Kind: collaborationrun.TargetDevelopmentEnvironment, ID: "env-1", Generation: 7},
		State:                collaborationrun.ThreadAccepted,
		Revision:             2,
	}
	repo := &spyRepo{now: time.Now().UTC(), root: collaborationrun.Root{ID: "root-1", State: collaborationrun.RootActive, Limits: collaborationrun.Limits{BudgetMode: collaborationrun.BudgetNone}}, execution: exec}
	settler := New(Config{
		Repo: repo,
		Authority: func(_ context.Context, owner, ws string) (identity.Principal, error) {
			return identity.Principal{SubjectID: owner, Status: identity.UserActive, WorkspaceIDs: []string{ws}}, nil
		},
		PinTarget: func(ctx context.Context, _ string, _ collaborationrun.ExecutionTarget) (context.Context, error) {
			return ctx, nil
		},
		ProjectUsage: testProjectUsage,
		Fallback: fakeFallback{detail: workspaceagent.ConversationDetail{
			Conversation: workspaceagent.Conversation{ID: "child", ThreadID: "child", ParentConversationID: "parent", UserID: "owner", WorkspaceID: "ws", EnvironmentGeneration: 7},
			Turns:        []workspaceagent.Turn{{ID: "turn-1", ConversationID: "child", WorkspaceID: "ws", UserID: "owner", ThreadSourceTurnID: "src", Status: workspaceagent.TurnFailed}},
		}},
	})
	ev, err := settler.InspectEvidence(t.Context(), exec)
	if err != nil {
		t.Fatal(err)
	}
	if ev.TerminalStatus != "failed" || repo.completed != 0 || repo.execution.State != collaborationrun.ThreadAccepted {
		t.Fatalf("unexpected preflight result: ev=%+v completed=%d state=%s", ev, repo.completed, repo.execution.State)
	}
}
