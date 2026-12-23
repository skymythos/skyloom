package flowplanner_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	flowspec "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/flow/spec"
	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

const planningRequestID = "planning:task-finalization:r1"

type finalizationStore struct {
	flowplanner.PlanningStore
	loseCommitReply     bool
	unknownBeforeCommit bool
	loseGet             bool
	commits             int
}

func (store *finalizationStore) CommitPlanning(ctx context.Context, request planningstate.CommitRequest, snapshot flowplanner.Snapshot) (planningstate.Receipt, error) {
	store.commits++
	if store.unknownBeforeCommit {
		return planningstate.Receipt{}, planningstate.ErrCommitUnknown
	}
	receipt, err := store.PlanningStore.CommitPlanning(ctx, request, snapshot)
	if err == nil && store.loseCommitReply {
		return planningstate.Receipt{}, planningstate.ErrCommitUnknown
	}
	return receipt, err
}

func (store *finalizationStore) GetPlanning(ctx context.Context, workspaceID, requestID string) (planningstate.Request, error) {
	if store.loseGet {
		return planningstate.Request{}, errors.New("receipt lookup unavailable")
	}
	return store.PlanningStore.GetPlanning(ctx, workspaceID, requestID)
}

func finalizationContext(t *testing.T, owner string) context.Context {
	t.Helper()
	return identity.WithPrincipal(t.Context(), identity.Principal{SubjectID: owner, WorkspaceIDs: []string{"payments"}})
}

func finalizationRequest() flowplanner.Request {
	return flowplanner.Request{TaskID: "task-finalization", WorkspaceID: "payments", Intent: "repair payment retries", Revision: 1, Policy: flowplanner.CapabilityPolicy{Models: []string{"coding"}}}
}

func finalizationProposal(source flowplanner.Source) flowplanner.Proposal {
	return flowplanner.Proposal{
		Source: source, Explanation: "Deliver a verified payment retry change.", Confidence: 0.9, Risk: flowplanner.RiskLow,
		WorkNodes: []flowspec.WorkNode{{ID: "implement", Title: "Implement", Kind: flowspec.WorkNodeGenerated, Prompt: "Repair retries and verify the trigger.", Model: "coding", Outputs: []string{"patch"}}},
	}
}

func finalizationService(t *testing.T, store flowplanner.PlanningStore, agent flowplanner.AgentFunc) *flowplanner.Service {
	t.Helper()
	service, err := flowplanner.New(flowplanner.Config{Agent: agent, PlanningStore: store})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestFinalizationWholeProposalPersistsAndReplaysWithoutAgent(t *testing.T) {
	for _, test := range []struct {
		name   string
		source flowplanner.Source
	}{
		{name: "generated", source: flowplanner.Source{Kind: flowplanner.SourceGenerated}},
		{name: "release", source: flowplanner.Source{Kind: flowplanner.SourceRelease, FlowID: "payment-retry", Version: "1.2.3", Digest: strings.Repeat("a", 64)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			registry := planningstore.NewMemory()
			calls := 0
			service := finalizationService(t, registry, func(_ context.Context, request flowplanner.AgentRequest) (flowplanner.Proposal, error) {
				calls++
				if request.Finalizer == nil {
					t.Fatal("missing finalization boundary")
				}
				return finalizationProposal(test.source), nil
			})
			ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
			first, err := service.Plan(ctx, input)
			if err != nil {
				t.Fatal(err)
			}
			if first.Source != test.source {
				t.Fatalf("source=%+v", first.Source)
			}
			state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
			if err != nil || state.Receipt == nil || state.State != "committed" {
				t.Fatalf("state=%+v err=%v", state, err)
			}
			if state.Receipt.SnapshotSHA256 != first.SHA256 || state.Receipt.QualitySHA256 == "" {
				t.Fatalf("receipt=%+v snapshot=%s", state.Receipt, first.SHA256)
			}
			persisted, err := registry.LoadPlanningSnapshot(ctx, *state.Receipt)
			if err != nil || persisted.SHA256 != first.SHA256 || persisted.Source != first.Source || flowplanner.VerifySnapshotDigest(persisted) != nil {
				t.Fatalf("persisted=%+v err=%v", persisted, err)
			}
			second, err := service.Plan(ctx, input)
			if err != nil || second.SHA256 != first.SHA256 || calls != 1 {
				t.Fatalf("replay=%+v err=%v agent calls=%d", second, err, calls)
			}
			entries, err := registry.ListGenerated(ctx, input.WorkspaceID, input.TaskID)
			if err != nil || len(entries) != 1 {
				t.Fatalf("persisted snapshots=%d err=%v", len(entries), err)
			}
		})
	}
}

func TestFinalizationRejectsOwnerAndInputChangeBeforeAgent(t *testing.T) {
	registry := planningstore.NewMemory()
	calls := 0
	service := finalizationService(t, registry, func(_ context.Context, _ flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		calls++
		return finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated}), nil
	})
	input := finalizationRequest()
	if _, err := service.Plan(finalizationContext(t, "owner-one"), input); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Plan(finalizationContext(t, "owner-two"), input); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("owner change err=%v", err)
	}
	changed := input
	changed.Intent = "different work"
	if _, err := service.Plan(finalizationContext(t, "owner-one"), changed); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("input change err=%v", err)
	}
	if calls != 1 {
		t.Fatalf("agent calls=%d", calls)
	}
}

func TestToolCommitSurvivesLostAgentReply(t *testing.T) {
	registry := planningstore.NewMemory()
	store := &finalizationStore{PlanningStore: registry, loseCommitReply: true}
	calls := 0
	service := finalizationService(t, store, func(ctx context.Context, request flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		calls++
		_, _, err := request.Finalizer.Finalize(ctx, finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated}), "tool-finalize", request.Finalizer.Revision())
		if err != nil {
			return flowplanner.Proposal{}, err
		}
		return flowplanner.Proposal{}, errors.New("agent reply lost after commit")
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	first, err := service.Plan(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Plan(ctx, input)
	if err != nil || second.SHA256 != first.SHA256 || calls != 1 || store.commits != 1 {
		t.Fatalf("replay=%+v err=%v calls=%d commits=%d", second, err, calls, store.commits)
	}
	state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if err != nil || state.Receipt == nil || state.Receipt.SnapshotSHA256 != first.SHA256 {
		t.Fatalf("receipt=%+v err=%v", state.Receipt, err)
	}
}

func TestCommitUnknownAndLookupUnavailableNeverRegenerates(t *testing.T) {
	registry := planningstore.NewMemory()
	store := &finalizationStore{PlanningStore: registry, loseCommitReply: true, loseGet: true}
	calls := 0
	service := finalizationService(t, store, func(_ context.Context, _ flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		calls++
		return finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated}), nil
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	if _, err := service.Plan(ctx, input); !errors.Is(err, planningstate.ErrCommitUnknown) {
		t.Fatalf("unknown commit err=%v", err)
	}
	if calls != 1 || store.commits != 1 {
		t.Fatalf("calls=%d commits=%d", calls, store.commits)
	}
	store.loseGet = false
	if _, err := service.Plan(ctx, input); err != nil || calls != 1 {
		t.Fatalf("retry err=%v calls=%d", err, calls)
	}
}

func TestCommitUnknownWithoutPersistedReceiptStaysFenced(t *testing.T) {
	registry := planningstore.NewMemory()
	store := &finalizationStore{PlanningStore: registry, unknownBeforeCommit: true, loseGet: true}
	calls := 0
	service := finalizationService(t, store, func(_ context.Context, _ flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		calls++
		return finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated}), nil
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	if _, err := service.Plan(ctx, input); !errors.Is(err, planningstate.ErrCommitUnknown) {
		t.Fatalf("unknown commit err=%v", err)
	}
	if _, err := service.Plan(ctx, input); !errors.Is(err, planningstate.ErrFenced) {
		t.Fatalf("duplicate plan err=%v", err)
	}
	if calls != 1 || store.commits != 1 {
		t.Fatalf("calls=%d commits=%d", calls, store.commits)
	}
	state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if err != nil || state.Receipt != nil || state.State != "ready" {
		t.Fatalf("uncertain state=%+v err=%v", state, err)
	}
}

func TestCancelWinsBeforeFinalization(t *testing.T) {
	registry := planningstore.NewMemory()
	service := finalizationService(t, registry, func(ctx context.Context, request flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		if _, err := registry.CancelPlanning(ctx, request.Request.WorkspaceID, planningRequestID); err != nil {
			t.Fatal(err)
		}
		return finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated}), nil
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	if _, err := service.Plan(ctx, input); !errors.Is(err, planningstate.ErrCanceled) {
		t.Fatalf("cancel-first err=%v", err)
	}
	state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if err != nil || state.State != "canceled" || state.Receipt != nil {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	if _, err := service.Resume(ctx, input, state.Generation); !errors.Is(err, planningstate.ErrCanceled) {
		t.Fatalf("canceled resume err=%v", err)
	}
}

func TestFailureResumeAndActiveFencing(t *testing.T) {
	registry := planningstore.NewMemory()
	calls := 0
	service := finalizationService(t, registry, func(_ context.Context, _ flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		calls++
		if calls == 1 {
			return flowplanner.Proposal{}, errors.New("temporary agent failure")
		}
		return finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated}), nil
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	if _, err := service.Plan(ctx, input); err == nil {
		t.Fatal("expected first failure")
	}
	state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if err != nil || state.State != "failed" || state.Generation != 1 {
		t.Fatalf("failed state=%+v err=%v", state, err)
	}
	changed := input
	changed.Intent = "different work"
	if _, err := service.Resume(ctx, changed, state.Generation); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("changed input resume err=%v", err)
	}
	if _, err := service.Plan(ctx, input); !errors.Is(err, planningstate.ErrFenced) {
		t.Fatalf("unfenced retry err=%v", err)
	}
	if _, err := service.Resume(ctx, input, state.Generation); err != nil {
		t.Fatalf("resume err=%v", err)
	}
	if calls != 2 {
		t.Fatalf("agent calls=%d", calls)
	}

	activeInput := input
	activeInput.TaskID = "task-active"
	activeRequestID := "planning:task-active:r1"
	if _, err := registry.BeginPlanning(ctx, planningstate.BeginRequest{WorkspaceID: activeInput.WorkspaceID, RequestID: activeRequestID, TaskID: activeInput.TaskID, OwnerID: "owner-one", InputSHA256: digestRequest(t, activeInput)}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Resume(ctx, activeInput, 1); !errors.Is(err, planningstate.ErrFenced) {
		t.Fatalf("active resume err=%v", err)
	}
	if calls != 2 {
		t.Fatalf("active request called agent: %d", calls)
	}
}

func TestCheckpointPersistsAuthorizedAssetsAndPlanning(t *testing.T) {
	registry := planningstore.NewMemory()
	asset := flowplanner.PlanningAssetReference{Kind: flowplanner.PlanningAssetWorkNode, Name: "review", Version: "1.2.3", Digest: strings.Repeat("b", 64)}
	proposal := finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated})
	proposal.WorkNodes = []flowspec.WorkNode{{ID: "review", Title: "Review", Kind: flowspec.WorkNodeTemplate, Template: &flowspec.WorkNodeReference{Name: asset.Name, Version: asset.Version, Digest: asset.Digest}, Model: "coding", Outputs: []string{"report"}}}
	proposal.AuthorizedAssets = []flowplanner.PlanningAssetReference{asset}
	proposal.Planning = &flowplanner.PlanningRecord{Analysis: flowplanner.TaskAnalysis{Objective: "review retries", Deliverables: []string{"report"}}, Decision: flowplanner.FlowDecision{Mode: "generate", Reason: "new review"}}
	service := finalizationService(t, registry, func(ctx context.Context, request flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		_, err := request.Finalizer.Save(ctx, flowplanner.CandidateCheckpoint{Proposal: proposal}, "candidate-1", request.Finalizer.Revision(), "constructing")
		if err != nil {
			return flowplanner.Proposal{}, err
		}
		checkpoint, err := request.Finalizer.Checkpoint()
		if err != nil || !reflect.DeepEqual(checkpoint.Proposal.AuthorizedAssets, proposal.AuthorizedAssets) || !reflect.DeepEqual(checkpoint.Proposal.Planning, proposal.Planning) {
			t.Fatalf("checkpoint=%+v err=%v", checkpoint, err)
		}
		return proposal, nil
	})
	ctx, input := finalizationContext(t, "owner-one"), finalizationRequest()
	if _, err := service.Plan(ctx, input); err != nil {
		t.Fatal(err)
	}
	state, err := registry.GetPlanning(ctx, input.WorkspaceID, planningRequestID)
	if err != nil || state.Checkpoint == nil {
		t.Fatalf("checkpoint state=%+v err=%v", state, err)
	}
	var saved flowplanner.CandidateCheckpoint
	if err := json.Unmarshal(state.Checkpoint.Payload, &saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(saved.AuthorizedAssets, proposal.AuthorizedAssets) || !reflect.DeepEqual(saved.Planning, proposal.Planning) {
		t.Fatalf("persisted evidence=%+v", saved)
	}
}

func digestRequest(t *testing.T, request flowplanner.Request) string {
	t.Helper()
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	return planningstate.Digest(data)
}
