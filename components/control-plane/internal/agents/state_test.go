package agentsservice

import (
	"errors"
	"strings"
	"testing"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

func TestFlowStateLoadsLatestSuccessfulFormalRun(t *testing.T) {
	q := eventQueueFixture(t)
	publishStateDefinition(t, q, "stateful")
	caller, _ := createFlowTokenCaller(t, q, "stateful")

	first := requestAndConsumeAPI(t, q, caller, "stateful", "state-first")
	firstRun := mustRun(t, q, first.RunID)
	if firstRun.State == nil || firstRun.State.Status != "empty" {
		t.Fatalf("first state = %#v", firstRun.State)
	}
	finishStateRun(t, q, firstRun, "succeeded", "one", false)

	second := requestAndConsumeAPI(t, q, caller, "stateful", "state-second")
	secondRun := mustRun(t, q, second.RunID)
	if secondRun.State == nil || secondRun.State.Status != "loaded" || secondRun.State.FromRunID != firstRun.ID || secondRun.Inputs["previous"] != "one" {
		t.Fatalf("second run state = %#v inputs=%#v", secondRun.State, secondRun.Inputs)
	}
	finishStateRun(t, q, secondRun, "failed", "failed-value", false)
	finishStateRun(t, q, automation.Run{ID: "trial-success", WorkspaceID: "w", DefinitionID: "stateful", CreatedBy: "member", RunAs: "member", Digest: "trial", Status: "queued", ExecutionGeneration: 1, Inputs: map[string]any{}, Nodes: []automation.NodeResult{}, CreatedAt: time.Now().Add(time.Hour)}, "succeeded", "trial-value", true)

	third := requestAndConsumeAPI(t, q, caller, "stateful", "state-third")
	thirdRun := mustRun(t, q, third.RunID)
	if thirdRun.State.FromRunID != firstRun.ID || thirdRun.Inputs["previous"] != "one" {
		t.Fatalf("failed or trial run advanced state: %#v inputs=%#v", thirdRun.State, thirdRun.Inputs)
	}
}

func TestFlowStateDropsWrongTypeAndRejectsReservedInput(t *testing.T) {
	q := eventQueueFixture(t)
	publishStateDefinition(t, q, "stateful")
	caller, _ := createFlowTokenCaller(t, q, "stateful")
	prior := automation.Run{ID: "wrong-type", WorkspaceID: "w", DefinitionID: "stateful", CreatedBy: "member", RunAs: "member", Digest: "published", Status: "queued", ExecutionGeneration: 1, Inputs: map[string]any{}, Nodes: []automation.NodeResult{}}
	finishStateRun(t, q, prior, "succeeded", map[string]any{"unexpected": true}, false)

	receipt := requestAndConsumeAPI(t, q, caller, "stateful", "state-wrong-type")
	run := mustRun(t, q, receipt.RunID)
	if run.State == nil || run.State.Status != "dropped_type" {
		t.Fatalf("wrong type state = %#v", run.State)
	}
	if _, exists := run.Inputs["previous"]; exists {
		t.Fatal("wrongly typed state entered inputs")
	}
	_, _, err := q.RequestFlowRun(t.Context(), caller, "w", "stateful", 0, map[string]any{"value": "api", "previous": "caller"}, "reserved")
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("reserved input error = %v", err)
	}
	_, err = q.SaveSubscription(t.Context(), principal(iam.WorkspaceMember), automation.Subscription{
		ID: "reserved", WorkspaceID: "w", Enabled: true, Source: "external", Type: "event",
		DefinitionID: "stateful", Revision: 1, Mapping: map[string]string{"previous": "value"},
	}, 0)
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("reserved mapping error = %v", err)
	}
}

func TestFlowStateDropsOversizedOutput(t *testing.T) {
	q := eventQueueFixture(t)
	publishStateDefinition(t, q, "stateful")
	caller, _ := createFlowTokenCaller(t, q, "stateful")
	prior := automation.Run{ID: "too-large", WorkspaceID: "w", DefinitionID: "stateful", CreatedBy: "member", RunAs: "member", Digest: "published", Status: "queued", ExecutionGeneration: 1, Inputs: map[string]any{}, Nodes: []automation.NodeResult{}}
	finishStateRun(t, q, prior, "succeeded", strings.Repeat("x", (64<<10)+1), false)

	receipt := requestAndConsumeAPI(t, q, caller, "stateful", "state-too-large")
	run := mustRun(t, q, receipt.RunID)
	if run.State == nil || run.State.Status != "dropped_too_large" {
		t.Fatalf("oversized state = %#v", run.State)
	}
}

func TestRunRequestDigestExcludesLoadedState(t *testing.T) {
	def := stateDefinition("stateful")
	run := automation.Run{ID: "first", WorkspaceID: "w", CreatedBy: "member", RunAs: "member", Digest: "revision", Inputs: map[string]any{"value": "same", "previous": "old"}}
	before := requestDigest(run, def)
	store := &memoryStore{}
	if _, err := store.CreateRun(t.Context(), run, "same-request", before); err != nil {
		t.Fatal(err)
	}
	run.Inputs["previous"] = "new"
	run.ID = "second"
	after := requestDigest(run, def)
	if after != before {
		t.Fatalf("loaded state changed request digest: %s != %s", after, before)
	}
	if replay, err := store.CreateRun(t.Context(), run, "same-request", after); err != nil || replay.ID != "first" {
		t.Fatalf("state-only replay = %#v, %v", replay, err)
	}
}

func TestDraftRejectsInvalidStateBinding(t *testing.T) {
	def := stateDefinition("stateful")
	def.Graph.WorkNodes[0].Inputs[1].Required = true
	if err := validateDraft(def); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid draft state error = %v", err)
	}
}

func publishStateDefinition(t *testing.T, q *EventQueue, id string) {
	t.Helper()
	def := stateDefinition(id)
	if _, err := q.Store.SaveDefinition(t.Context(), def, 0); err != nil {
		t.Fatal(err)
	}
	revision, err := automation.Freeze(def, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = q.Store.Publish(t.Context(), revision); err != nil {
		t.Fatal(err)
	}
}

func stateDefinition(id string) automation.Definition {
	def := definition()
	def.ID = id
	def.Revision = 1
	def.Graph.WorkNodes[0].Inputs = append(def.Graph.WorkNodes[0].Inputs,
		automation.Field{Name: "previous", Type: "string", Required: false})
	def.Graph.WorkNodes[0].Outputs = []automation.Field{{Name: "state", Type: "string", Required: true}}
	def.State = &automation.StateBinding{From: "worknode:agent:state", Input: "previous"}
	return def
}

func mustRun(t *testing.T, q *EventQueue, id string) automation.Run {
	t.Helper()
	run, err := q.Store.GetRun(t.Context(), "w", id)
	if err != nil {
		t.Fatal(err)
	}
	return run
}

func finishStateRun(t *testing.T, q *EventQueue, run automation.Run, status string, value any, trial bool) {
	t.Helper()
	if _, err := q.Store.GetRun(t.Context(), run.WorkspaceID, run.ID); errors.Is(err, ErrNotFound) {
		var err error
		run, err = q.Store.CreateRun(t.Context(), run, run.ID, run.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	run.Status = status
	run.Trial = trial
	run.Nodes = []automation.NodeResult{{ID: "agent", Status: "succeeded", Output: map[string]any{"state": value}}}
	if err := q.Store.UpdateRun(t.Context(), run, "queued", 1); err != nil {
		t.Fatal(err)
	}
}
