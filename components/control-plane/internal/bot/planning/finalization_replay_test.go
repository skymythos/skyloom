package flowplanner_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	flowplanner "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning"
	planningstate "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/state"
	planningstore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/planning/store"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

// 已提交回执属于历史事实；能力探测过期只能阻止新规划，不能阻止读取原 Snapshot。
func TestCommittedReceiptReplaysWithExpiredCapabilities(t *testing.T) {
	ctx := finalizationContext(t, "owner-one")
	input := finalizationRequest()
	input.Policy.ExecutionCapabilities = &executionmanifest.ExecutionCapabilitySnapshot{
		TargetKind: executionmanifest.ExecutionTargetSandbox, TargetID: "sandbox-replay", ObservedAt: time.Now().UTC(),
		ManifestVersion: executionmanifest.APIVersion, Platform: "linux/arm64", Evidence: "declared",
		Profile:  executionmanifest.ExecutionProfileCapabilities{ID: "coding", Revision: "profile-v1", RuntimeID: "pi", ModelID: "test-model", ModelSource: executionmanifest.ModelSourcePlatform, Unattended: true},
		Features: executionmanifest.ExecutionFeatures{Skills: executionmanifest.CapabilityUnsupported, MCP: executionmanifest.CapabilityUnsupported, Subagents: executionmanifest.CapabilityUnsupported, SystemEnvironment: executionmanifest.CapabilityUnsupported},
	}
	input.Policy.ExecutionCapabilities.Seal()
	proposal := finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated})
	builder, err := flowplanner.New(flowplanner.Config{Agent: flowplanner.AgentFunc(func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) { return proposal, nil })})
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := builder.Plan(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	// 构造过去真实提交的存储夹具，不依赖 sleep 或修改生产时钟。
	observed := time.Now().UTC().Add(-2 * executionmanifest.CapabilityPlanningMaxAge)
	input.Policy.ExecutionCapabilities.ObservedAt = observed
	snapshot.ExecutionCapabilities.ObservedAt = observed
	snapshot.SHA256 = ""
	raw, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	snapshot.SHA256 = hex.EncodeToString(sum[:])
	if err = flowplanner.VerifySnapshotDigest(snapshot); err != nil {
		t.Fatal(err)
	}
	if err = input.Policy.ExecutionCapabilities.ValidateForPlanning(time.Now()); err == nil {
		t.Fatal("fixture must be stale for new planning")
	}
	registry := planningstore.NewMemory()
	inputDigest := digestRequest(t, input)
	_, err = registry.BeginPlanning(ctx, planningstate.BeginRequest{WorkspaceID: input.WorkspaceID, RequestID: planningRequestID, TaskID: input.TaskID, OwnerID: "owner-one", InputSHA256: inputDigest})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(flowplanner.CandidateCheckpoint{Proposal: proposal})
	if err != nil {
		t.Fatal(err)
	}
	state, err := registry.SavePlanningCheckpoint(ctx, planningstate.CheckpointRequest{WorkspaceID: input.WorkspaceID, RequestID: planningRequestID, Generation: 1, OperationID: "ready", CandidateID: "candidate", Stage: "ready", Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	report, err := json.Marshal(map[string]string{"validatorVersion": "historical-fixture/v1", "candidateDigest": state.Checkpoint.SHA256, "snapshotDigest": snapshot.SHA256, "requirementDigest": inputDigest, "structuralStatus": "passed", "semanticStatus": "not_evaluated"})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := registry.CommitPlanning(ctx, planningstate.CommitRequest{WorkspaceID: input.WorkspaceID, RequestID: planningRequestID, Generation: 1, OperationID: "commit", CandidateRevision: 1, QualityReport: report}, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	service := finalizationService(t, registry, func(context.Context, flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		calls++
		return proposal, nil
	})
	for _, resume := range []bool{false, true} {
		var replay flowplanner.Snapshot
		if resume {
			replay, err = service.Resume(ctx, input, 1)
		} else {
			replay, err = service.Plan(ctx, input)
		}
		if err != nil || replay.SHA256 != receipt.SnapshotSHA256 || calls != 0 {
			t.Fatalf("resume=%t sha=%s err=%v agent calls=%d", resume, replay.SHA256, err, calls)
		}
		if err = flowplanner.VerifySnapshotDigest(replay); err != nil {
			t.Fatal(err)
		}
	}
	fresh := input
	fresh.TaskID = "task-fresh-with-stale-capability"
	if _, err = service.Plan(ctx, fresh); !errors.Is(err, flowplanner.ErrInvalidRequest) || calls != 0 {
		t.Fatalf("new stale plan err=%v agent calls=%d", err, calls)
	}
}

func TestCommittedFinalizerRejectsDifferentOwnerAndProposal(t *testing.T) {
	registry := planningstore.NewMemory()
	proposal := finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated})
	var finalizer *flowplanner.FinalizationService
	service := finalizationService(t, registry, func(_ context.Context, request flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		finalizer = request.Finalizer
		return proposal, nil
	})
	ctx := finalizationContext(t, "owner-one")
	first, err := service.Plan(ctx, finalizationRequest())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = finalizer.Finalize(finalizationContext(t, "owner-two"), proposal, "proposal-finalize", finalizer.Revision()); !errors.Is(err, flowplanner.ErrPolicyViolation) {
		t.Fatalf("changed owner accepted: %v", err)
	}
	if _, _, err = finalizer.Finalize(t.Context(), proposal, "proposal-finalize", finalizer.Revision()); !errors.Is(err, flowplanner.ErrPolicyViolation) {
		t.Fatalf("missing owner accepted: %v", err)
	}
	changed := finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated})
	changed.Explanation = "Different delivery intent"
	if _, _, err = finalizer.Finalize(ctx, changed, "proposal-finalize", finalizer.Revision()); !errors.Is(err, planningstate.ErrConflict) {
		t.Fatalf("changed proposal accepted: %v", err)
	}
	replay, receipt, err := finalizer.Finalize(ctx, proposal, "proposal-finalize", finalizer.Revision())
	if err != nil || replay.SHA256 != first.SHA256 || receipt.SnapshotSHA256 != first.SHA256 {
		t.Fatalf("original replay sha=%s receipt=%+v err=%v", replay.SHA256, receipt, err)
	}
}

// 两次返回的 slice 都可被调用方修改，但不可污染进程内提交缓存或持久 Snapshot。
func TestCommittedSnapshotReturnValuesDoNotAlias(t *testing.T) {
	registry := planningstore.NewMemory()
	proposal := finalizationProposal(flowplanner.Source{Kind: flowplanner.SourceGenerated})
	var finalizer *flowplanner.FinalizationService
	service := finalizationService(t, registry, func(_ context.Context, request flowplanner.AgentRequest) (flowplanner.Proposal, error) {
		finalizer = request.Finalizer
		return proposal, nil
	})
	ctx := finalizationContext(t, "owner-one")
	first, err := service.Plan(ctx, finalizationRequest())
	if err != nil {
		t.Fatal(err)
	}
	wantSHA := first.SHA256
	first.WorkNodes[0].Prompt = "mutated by caller"
	first.WorkNodes[0].Outputs[0] = "mutated-output"
	replay, receipt, err := finalizer.Finalize(ctx, proposal, "proposal-finalize", finalizer.Revision())
	if err != nil {
		t.Fatal(err)
	}
	if replay.SHA256 != wantSHA || receipt.SnapshotSHA256 != wantSHA || flowplanner.VerifySnapshotDigest(replay) != nil {
		t.Fatal("first caller mutation corrupted committed snapshot")
	}
	replay.WorkNodes[0].Prompt = "mutated cached return"
	replay.WorkNodes[0].Outputs[0] = "mutated-cached-output"
	again, _, err := finalizer.Finalize(ctx, proposal, "proposal-finalize", finalizer.Revision())
	if err != nil {
		t.Fatal(err)
	}
	if again.SHA256 != wantSHA || flowplanner.VerifySnapshotDigest(again) != nil {
		t.Fatal("cached return mutation corrupted next replay")
	}
	persisted, err := registry.LoadPlanningSnapshot(ctx, receipt)
	if err != nil || persisted.SHA256 != wantSHA || flowplanner.VerifySnapshotDigest(persisted) != nil {
		t.Fatalf("persistent result corrupted: %v", err)
	}
}
