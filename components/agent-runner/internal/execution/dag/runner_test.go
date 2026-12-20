package dagrun_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/agent-runner/internal/execution/dag"
	"github.com/SkyMythos-ai/fusion-harness/contracts/artifactschema"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

type recordingHookDispatcher struct{ requests []dagrun.HookDispatchRequest }

func (d *recordingHookDispatcher) Dispatch(_ context.Context, request dagrun.HookDispatchRequest) []dagrun.HookReceipt {
	d.requests = append(d.requests, request)
	return []dagrun.HookReceipt{{EventID: "hook-event", Name: "knowledge-quality", Version: "1.0.0", Phase: request.Phase, Outcome: "completed"}}
}

func TestRunnerExecutesReadyStagesInParallelAndCompletes(t *testing.T) {
	t.Parallel()

	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "understand", Title: "理解需求", Outputs: []string{"requirements.md"}},
		{ID: "code", Title: "实现代码", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"change.md"}},
		{ID: "review", Title: "独立审查", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"review.md"}},
		{ID: "deliver", Title: "整理交付", DependsOn: []string{"code", "review"}, Inputs: []string{"change.md", "review.md"}, Outputs: []string{"delivery.md"}},
	}}

	executor := newBarrierExecutor("code", "review")
	runner := dagrun.NewRunner(executor)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	snapshot, err := runner.Run(ctx, dagrun.RunRequest{
		TaskID:  "demo-task",
		Flow:    flow,
		RootDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("run demo flow: %v", err)
	}
	if snapshot.Status != dagrun.TaskCompleted {
		t.Fatalf("task status = %q, want %q", snapshot.Status, dagrun.TaskCompleted)
	}
	for _, stage := range snapshot.WorkNodes {
		if stage.Status != dagrun.StageCompleted {
			t.Errorf("stage %q status = %q, want %q", stage.ID, stage.Status, dagrun.StageCompleted)
		}
		if len(stage.Artifacts) != 1 || stage.Artifacts[0].Size == 0 || len(stage.Artifacts[0].SHA256) != 64 {
			t.Errorf("stage %q artifacts = %#v, want one non-empty artifact", stage.ID, stage.Artifacts)
		}
		if stage.Result == "" {
			t.Errorf("stage %q has an empty result", stage.ID)
		}
	}
	if !executor.parallelStagesMet() {
		t.Fatal("ready worknodes code and review did not execute in parallel")
	}
	for _, workNodeID := range []string{"code", "review"} {
		inputs := executor.inputsFor(workNodeID)
		if len(inputs) != 1 || inputs[0].Name != "requirements.md" || inputs[0].ProducerStage != "understand" || !filepath.IsAbs(inputs[0].Path) || len(inputs[0].SHA256) != 64 {
			t.Fatalf("%s inputs = %+v, want frozen requirements artifact", workNodeID, inputs)
		}
	}
	deliveryInputs := executor.inputsFor("deliver")
	if len(deliveryInputs) != 2 || deliveryInputs[0].Name != "change.md" || deliveryInputs[1].Name != "review.md" {
		t.Fatalf("delivery inputs = %+v, want code and review artifacts in Flow order", deliveryInputs)
	}
}

func TestRunnerAcceptsTopLevelArtifactArrayFromAgent(t *testing.T) {
	t.Parallel()

	runner := dagrun.NewRunner(arrayManifestExecutor{})
	snapshot, err := runner.Run(context.Background(), dagrun.RunRequest{
		TaskID: "array-artifact-manifest",
		Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{
			ID: "understand", Title: "理解需求", Outputs: []string{"requirements.md"},
		}}},
		RootDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("run with top-level artifact array: %v", err)
	}
	if snapshot.Status != dagrun.TaskCompleted || len(snapshot.WorkNodes[0].Artifacts) != 1 || snapshot.WorkNodes[0].Artifacts[0].Name != "requirements.md" {
		t.Fatalf("snapshot = %+v, want completed stage with requirements artifact", snapshot)
	}
}

func TestRunnerDispatchesConfiguredHookAtActualWorkNodeCompletion(t *testing.T) {
	dispatcher := &recordingHookDispatcher{}
	var events []dagrun.Event
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "implement", Title: "Implement", Outputs: []string{"change.md"},
		Hooks: []executionmanifest.RuntimeHook{{Name: "knowledge-quality", Version: "1.0.0", Phase: "worknode.complete", Enabled: true, FailurePolicy: "continue", Timeout: "PT1S"}},
	}}}
	snapshot, err := dagrun.NewRunner(jsonContractExecutor{content: "change"}).Run(context.Background(), dagrun.RunRequest{TaskID: "task-hook", Flow: flow, RootDir: t.TempDir(), HookDispatcher: dispatcher, OnEvent: func(event dagrun.Event) { events = append(events, event) }})
	if err != nil || snapshot.Status != dagrun.TaskCompleted {
		t.Fatalf("snapshot = %#v, err = %v", snapshot, err)
	}
	if len(dispatcher.requests) != 1 || dispatcher.requests[0].WorkNodeID != "implement" || dispatcher.requests[0].Attempt != 1 || dispatcher.requests[0].Phase != "worknode.complete" {
		t.Fatalf("hook requests = %#v", dispatcher.requests)
	}
	found := false
	for _, event := range events {
		if event.Type == "hook.completed" && event.WorkNodeID == "implement" && event.Attempt == 1 {
			found = true
		}
	}
	if !found {
		t.Fatalf("hook receipt event absent: %#v", events)
	}
}

func TestRunnerDispatchesConfiguredHookAtActualWorkNodeFailure(t *testing.T) {
	dispatcher := &recordingHookDispatcher{}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "implement", Title: "Implement", Outputs: []string{"change.md"},
		Hooks: []executionmanifest.RuntimeHook{{Name: "knowledge-quality", Version: "1.0.0", Phase: "worknode.error", Enabled: true, FailurePolicy: "continue", Timeout: "PT1S"}},
	}}}
	snapshot, err := dagrun.NewRunner(incompleteExecutor{}).Run(context.Background(), dagrun.RunRequest{TaskID: "task-hook-failure", Flow: flow, RootDir: t.TempDir(), HookDispatcher: dispatcher})
	if err == nil || snapshot.Status != dagrun.TaskFailed {
		t.Fatalf("snapshot = %#v, err = %v", snapshot, err)
	}
	if len(dispatcher.requests) != 1 || dispatcher.requests[0].Phase != "worknode.error" || dispatcher.requests[0].Attempt != 1 {
		t.Fatalf("hook requests = %#v", dispatcher.requests)
	}
}

func TestRunnerRejectsJSONContractWithWrongEnvelope(t *testing.T) {
	t.Parallel()
	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "review", Title: "Review", Outputs: []string{"review-verdict.json"},
		OutputContracts: map[string]dagrun.ArtifactContract{"review-verdict.json": {
			MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true,
		}},
	}}}
	content := gateDecisionDocument("wrong", digest, "pass", "", "approved", "[]")
	snapshot, err := dagrun.NewRunner(jsonContractExecutor{content: content}).Run(context.Background(), dagrun.RunRequest{TaskID: "contract-task", Flow: flow, RootDir: t.TempDir()})
	if err == nil || snapshot.Status != dagrun.TaskFailed || !strings.Contains(err.Error(), "must equal") {
		t.Fatalf("Run() = %#v, %v", snapshot, err)
	}
}

func TestRunnerRejectsJSONContractWithUnknownEnvelopeField(t *testing.T) {
	t.Parallel()
	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "review", Title: "Review", Outputs: []string{"review-verdict.json"},
		OutputContracts: map[string]dagrun.ArtifactContract{"review-verdict.json": {
			MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true,
		}},
	}}}
	content := strings.TrimSuffix(gateDecisionDocument("fusion.backend-tdd/v1", digest, "pass", "", "approved", "[]"), "}") + `,"unexpected":true}`
	snapshot, err := dagrun.NewRunner(jsonContractExecutor{content: content}).Run(context.Background(), dagrun.RunRequest{TaskID: "contract-task", Flow: flow, RootDir: t.TempDir()})
	if err == nil || snapshot.Status != dagrun.TaskFailed || !strings.Contains(err.Error(), "unknown property") {
		t.Fatalf("Run() = %#v, %v", snapshot, err)
	}
}

func TestRunnerRecordsNonPassGateDecisionForRuntimeStateMachine(t *testing.T) {
	t.Parallel()
	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "review", Title: "Review", Outputs: []string{"review-verdict.json"},
		OutputContracts: map[string]dagrun.ArtifactContract{"review-verdict.json": {
			MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true,
		}},
	}}}
	content := gateDecisionDocument("fusion.backend-tdd/v1", digest, "rework", "implementation", "missing regression test", `[{"id":"F-1","severity":"high","blocking":true,"reason":"regression is uncovered"}]`)
	snapshot, err := dagrun.NewRunner(jsonContractExecutor{content: content}).Run(context.Background(), dagrun.RunRequest{TaskID: "contract-task", Flow: flow, RootDir: t.TempDir()})
	if err == nil || snapshot.Status != dagrun.TaskFailed || len(snapshot.WorkNodes) != 1 || snapshot.WorkNodes[0].Decision == nil || snapshot.WorkNodes[0].Decision.Decision != "rework" {
		t.Fatalf("Run() = %#v, %v; want persisted rework decision", snapshot, err)
	}
}

func TestRunnerRejectsHighFindingThatIsNotBlocking(t *testing.T) {
	t.Parallel()
	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "review", Title: "Review", Outputs: []string{"review-verdict.json"},
		OutputContracts: map[string]dagrun.ArtifactContract{"review-verdict.json": {
			MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true,
		}},
	}}}
	content := gateDecisionDocument("fusion.backend-tdd/v1", digest, "pass", "", "approved", `[{"id":"F-1","severity":"high","blocking":false,"reason":"regression is uncovered"}]`)
	snapshot, err := dagrun.NewRunner(jsonContractExecutor{content: content}).Run(context.Background(), dagrun.RunRequest{TaskID: "contract-task", Flow: flow, RootDir: t.TempDir()})
	if err == nil || snapshot.Status != dagrun.TaskFailed || !strings.Contains(err.Error(), "high findings must be blocking") {
		t.Fatalf("Run() = %#v, %v; want inconsistent finding rejection", snapshot, err)
	}
}

func TestRunnerRejectsMismatchedInputDigests(t *testing.T) {
	t.Parallel()
	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "review", Title: "Review", Outputs: []string{"review-verdict.json"},
		OutputContracts: map[string]dagrun.ArtifactContract{"review-verdict.json": {
			MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true,
		}},
	}}}
	content := strings.Replace(gateDecisionDocument("fusion.backend-tdd/v1", digest, "pass", "", "approved", "[]"), `"inputDigests":{}`, `"inputDigests":{"requirements":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`, 1)
	snapshot, err := dagrun.NewRunner(jsonContractExecutor{content: content}).Run(context.Background(), dagrun.RunRequest{TaskID: "contract-task", Flow: flow, RootDir: t.TempDir()})
	if err == nil || snapshot.Status != dagrun.TaskFailed || !strings.Contains(err.Error(), "inputDigests") {
		t.Fatalf("Run() = %#v, %v; want input digest rejection", snapshot, err)
	}
}

func TestRunnerBindsFrozenRequirementDigestToArtifactContract(t *testing.T) {
	t.Parallel()
	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	requirementDigest := strings.Repeat("a", 64)
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{
		ID: "review", Title: "Review", Inputs: []string{"task.requirements"}, Outputs: []string{"review-verdict.json"},
		OutputContracts: map[string]dagrun.ArtifactContract{"review-verdict.json": {
			MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true,
		}},
	}}}
	content := strings.Replace(
		gateDecisionDocument("fusion.backend-tdd/v1", digest, "pass", "", "approved", "[]"),
		`"inputDigests":{}`,
		`"inputDigests":{"task.requirements":"`+requirementDigest+`"}`,
		1,
	)
	snapshot, err := dagrun.NewRunner(jsonContractExecutor{content: content}).Run(context.Background(), dagrun.RunRequest{
		TaskID: "contract-task", Flow: flow, RootDir: t.TempDir(),
		Metadata: dagrun.TaskMetadata{Context: dagrun.TaskContext{RequirementSHA256: "sha256:" + requirementDigest}},
	})
	if err != nil || snapshot.Status != dagrun.TaskCompleted {
		t.Fatalf("Run() = %#v, %v; want requirement-bound contract", snapshot, err)
	}
}

const gateDecisionSchemaRef = "contracts/artifactschema/schemas/backend-tdd/gate-decision.schema.json"

func gateDecisionDocument(schemaVersion, digest, decision, targetWorkNodeID, reason, findings string) string {
	return fmt.Sprintf(`{"schemaVersion":%q,"schemaDigest":%q,"taskId":"contract-task","workNodeId":"review","attempt":1,"generatedAt":"2026-08-20T00:00:00Z","inputDigests":{},"decision":%q,"targetWorkNodeId":%q,"reason":%q,"findings":%s}`, schemaVersion, digest, decision, targetWorkNodeID, reason, findings)
}

func TestRunnerRetriesFailedStageWithinFrozenAttemptLimit(t *testing.T) {
	executor := &retryOnceExecutor{delegate: newBarrierExecutor()}
	runner := dagrun.NewRunner(executor)
	snapshot, err := runner.Run(context.Background(), dagrun.RunRequest{TaskID: "retry-task", Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{ID: "code", Title: "Code", Outputs: []string{"change.md"}, MaxAttempts: 2}}}, RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	stage := snapshot.WorkNodes[0]
	if snapshot.Status != dagrun.TaskCompleted || stage.Status != dagrun.StageCompleted || stage.Attempt != 2 || len(stage.Attempts) != 1 || stage.Attempts[0].Status != dagrun.StageFailed {
		t.Fatalf("unexpected retry snapshot: %#v", snapshot)
	}
}

func TestRunnerReworksTargetFromReviewVerdictExactlyOnce(t *testing.T) {
	t.Parallel()

	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	executor := &reviewVerdictExecutor{delegate: newBarrierExecutor(), calls: map[string]int{}, schemaDigest: digest}
	flow := dagrun.Flow{
		Recovery: dagrun.RecoveryPolicy{MaxAttemptsPerStage: 3, MaxReworksPerTarget: 2, MaxTotalReworks: 2},
		WorkNodes: []dagrun.Stage{
			{ID: "implement", Outputs: []string{"change.md"}},
			{ID: "review", DependsOn: []string{"implement"}, Inputs: []string{"change.md"}, Outputs: []string{"review-verdict.json"}, OutputContracts: map[string]dagrun.ArtifactContract{
				"review-verdict.json": {MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true},
			}},
			{ID: "deliver", DependsOn: []string{"review"}, Inputs: []string{"review-verdict.json"}, Outputs: []string{"delivery.md"}},
		},
	}
	snapshot, err := dagrun.NewRunner(executor).Run(context.Background(), dagrun.RunRequest{
		TaskID: "semantic-rework", Flow: flow, RootDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("run semantic rework: %v", err)
	}
	if snapshot.Status != dagrun.TaskCompleted || snapshot.ExecutionGeneration != 2 {
		t.Fatalf("snapshot status/generation = %s/%d, want completed/2", snapshot.Status, snapshot.ExecutionGeneration)
	}
	if len(snapshot.RecoveryJournal) != 1 || snapshot.RecoveryJournal[0].TargetWorkNodeID != "implement" {
		t.Fatalf("recovery journal = %#v, want one implement rework", snapshot.RecoveryJournal)
	}
	for _, workNodeID := range []string{"implement", "review"} {
		stage := findStageSnapshot(t, snapshot, workNodeID)
		if stage.Attempt != 2 || stage.Generation != 2 || len(stage.Attempts) != 1 || !stage.Attempts[0].Superseded {
			t.Fatalf("stage %s = %#v, want generation 2 with superseded attempt 1", workNodeID, stage)
		}
	}
	if got := executor.callCount("deliver"); got != 1 {
		t.Fatalf("deliver calls = %d, want 1", got)
	}
}

func TestRunnerRejectsReworkOfAncestorWhoseArtifactGateDidNotConsume(t *testing.T) {
	t.Parallel()
	digest, err := artifactschema.Digest(gateDecisionSchemaRef)
	if err != nil {
		t.Fatal(err)
	}
	executor := &reviewVerdictExecutor{delegate: newBarrierExecutor(), calls: map[string]int{}, schemaDigest: digest, reworkTarget: "implement"}
	flow := dagrun.Flow{
		Recovery: dagrun.RecoveryPolicy{MaxAttemptsPerStage: 3, MaxReworksPerTarget: 2, MaxTotalReworks: 4},
		WorkNodes: []dagrun.Stage{
			{ID: "implement", Outputs: []string{"change.md"}},
			{ID: "design", DependsOn: []string{"implement"}, Inputs: []string{"change.md"}, Outputs: []string{"plan.md"}},
			{ID: "review", DependsOn: []string{"design"}, Inputs: []string{"plan.md"}, Outputs: []string{"review-verdict.json"}, OutputContracts: map[string]dagrun.ArtifactContract{
				"review-verdict.json": {MediaType: "application/json", SchemaRef: gateDecisionSchemaRef, SchemaDigest: digest, GateKind: "review-gate", Required: true},
			}},
		},
	}
	snapshot, err := dagrun.NewRunner(executor).Run(context.Background(), dagrun.RunRequest{TaskID: "illegal-semantic-rework", Flow: flow, RootDir: t.TempDir()})
	if err == nil || snapshot.Status != dagrun.TaskFailed || !strings.Contains(err.Error(), "does not consume its output") {
		t.Fatalf("Run() = %#v, %v; want illegal rework target rejection", snapshot, err)
	}
}

func TestRunnerPersistsCompletionApprovalAndApprovesSameGeneration(t *testing.T) {
	t.Parallel()

	flow := approvalFlow()
	runner := dagrun.NewRunner(newBarrierExecutor())
	request := dagrun.RunRequest{TaskID: "approval-reload", Flow: flow, RootDir: t.TempDir()}
	paused, err := runner.Run(context.Background(), request)
	if err != nil {
		t.Fatalf("run until approval: %v", err)
	}
	if paused.Status != dagrun.TaskPaused || paused.PendingApproval == nil || paused.PendingApproval.WorkNodeID != "design" {
		t.Fatalf("paused snapshot = %#v, want pending design approval", paused)
	}
	payload, err := json.Marshal(paused)
	if err != nil {
		t.Fatal(err)
	}
	var restored dagrun.Snapshot
	if err := json.Unmarshal(payload, &restored); err != nil {
		t.Fatal(err)
	}
	completed, err := runner.DecideApproval(context.Background(), request, restored, dagrun.ApprovalCommand{
		CommandID: "approve-1", ApprovalID: restored.PendingApproval.ID, Decision: dagrun.ApprovalApprove,
	})
	if err != nil {
		t.Fatalf("approve restored snapshot: %v", err)
	}
	if completed.Status != dagrun.TaskCompleted || completed.ExecutionGeneration != 1 || completed.PendingApproval != nil {
		t.Fatalf("approved snapshot = %#v, want completed generation 1", completed)
	}
	if len(completed.ApprovalJournal) != 1 || completed.ApprovalJournal[0].Decision != dagrun.ApprovalApprove {
		t.Fatalf("approval journal = %#v", completed.ApprovalJournal)
	}
}

func TestRunnerApprovalRequestChangesStartsNewGeneration(t *testing.T) {
	t.Parallel()

	flow := approvalFlow()
	runner := dagrun.NewRunner(newBarrierExecutor())
	request := dagrun.RunRequest{TaskID: "approval-changes", Flow: flow, RootDir: t.TempDir()}
	first, err := runner.Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	second, err := runner.DecideApproval(context.Background(), request, first, dagrun.ApprovalCommand{
		CommandID: "changes-1", ApprovalID: first.PendingApproval.ID,
		Decision: dagrun.ApprovalRequestChanges, Reason: "补充回滚方案",
	})
	if err != nil {
		t.Fatalf("request changes: %v", err)
	}
	design := findStageSnapshot(t, second, "design")
	if second.Status != dagrun.TaskPaused || second.ExecutionGeneration != 2 || second.PendingApproval == nil || second.PendingApproval.ID == first.PendingApproval.ID {
		t.Fatalf("second approval snapshot = %#v, want new paused generation", second)
	}
	if design.Attempt != 2 || len(design.Attempts) != 1 || !design.Attempts[0].Superseded {
		t.Fatalf("design = %#v, want superseded attempt 1", design)
	}
}

func approvalFlow() dagrun.Flow {
	return dagrun.Flow{
		Recovery: dagrun.RecoveryPolicy{MaxAttemptsPerStage: 3, MaxReworksPerTarget: 2, MaxTotalReworks: 2},
		WorkNodes: []dagrun.Stage{
			{ID: "design", Outputs: []string{"plan.md"}, CompletionApproval: &dagrun.CompletionApproval{Artifact: "plan.md", Timeout: time.Hour, OnTimeout: "fail-task"}},
			{ID: "implement", DependsOn: []string{"design"}, Inputs: []string{"plan.md"}, Outputs: []string{"change.md"}},
		},
	}
}

func TestTaskContextClonePreservesEmptyCollectionsForJSONContract(t *testing.T) {
	cloned := (dagrun.TaskContext{}).Clone()
	payload, err := json.Marshal(cloned)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), `"documents":null`) || strings.Contains(string(payload), `"workItems":null`) {
		t.Fatalf("Clone() encoded nullable collections: %s", payload)
	}
}

func TestEmptySnapshotJSONUsesEmptyStageCollection(t *testing.T) {
	payload, err := json.Marshal(dagrun.Snapshot{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(payload), `"worknodes":[]`) {
		t.Fatalf("empty Snapshot encoded nullable worknodes: %s", payload)
	}
}

func TestNewSnapshotFreezesTaskContextAndStageInputs(t *testing.T) {
	t.Parallel()

	frozenAt := time.Date(2026, time.August, 9, 6, 0, 0, 0, time.UTC)
	metadata := dagrun.TaskMetadata{
		WorkspaceID: "platform-engineering",
		Title:       "交付 Task Context",
		Context: dagrun.TaskContext{
			Objective: "交付 Task Context",
			Revision:  1,
			FrozenAt:  frozenAt,
			Documents: []dagrun.TaskDocument{{Kind: "prd", Title: "PRD", Source: "Confluence", URI: "https://example.com/prd", Version: "v3"}},
			WorkItems: []dagrun.WorkItem{{Provider: "Jira", Key: "FUSION-42", Title: "Task context", URI: "https://example.com/issues/42", Status: "In Progress"}},
		},
	}
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{{ID: "understand", Title: "理解需求", Inputs: []string{"task.documents"}, Outputs: []string{"requirements.md"}}}}
	snapshot := dagrun.NewSnapshot("task-1", flow, metadata)

	metadata.Context.Documents[0].Title = "mutated"
	flow.WorkNodes[0].Inputs[0] = "mutated"
	if snapshot.Context.Revision != 1 || !snapshot.Context.FrozenAt.Equal(frozenAt) || snapshot.Context.Documents[0].Title != "PRD" || snapshot.Context.WorkItems[0].Key != "FUSION-42" {
		t.Fatalf("task context = %#v, want frozen copy", snapshot.Context)
	}
	if got := snapshot.WorkNodes[0].Inputs; len(got) != 1 || got[0] != "task.documents" {
		t.Fatalf("stage inputs = %#v, want frozen copy", got)
	}
}

func TestRunnerRejectsStageWithoutRequiredResult(t *testing.T) {
	t.Parallel()

	runner := dagrun.NewRunner(incompleteExecutor{})
	snapshot, err := runner.Run(context.Background(), dagrun.RunRequest{
		TaskID: "invalid-artifacts",
		Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{
			{ID: "code", Title: "实现代码", Outputs: []string{"change.md"}},
		}},
		RootDir: t.TempDir(),
	})
	if err == nil {
		t.Fatal("run succeeded without result.md")
	}
	if got, want := err.Error(), "result.md"; !contains(got, want) {
		t.Fatalf("error = %q, want it to mention %q", got, want)
	}
	if snapshot.Status != dagrun.TaskFailed {
		t.Fatalf("task status = %q, want %q", snapshot.Status, dagrun.TaskFailed)
	}
	if snapshot.WorkNodes[0].Status != dagrun.StageFailed {
		t.Fatalf("stage status = %q, want %q", snapshot.WorkNodes[0].Status, dagrun.StageFailed)
	}
}

func TestRunnerRejectsResultWithoutStructuredStageSummary(t *testing.T) {
	t.Parallel()

	runner := dagrun.NewRunner(malformedSummaryExecutor{})
	snapshot, err := runner.Run(context.Background(), dagrun.RunRequest{
		TaskID: "invalid-stage-summary",
		Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{
			ID: "code", Title: "实现代码", Outputs: []string{"change.md"},
		}}},
		RootDir: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "missing heading \"# Stage Summary\"") {
		t.Fatalf("run error = %v, want missing Stage Summary heading", err)
	}
	if snapshot.Status != dagrun.TaskFailed || snapshot.WorkNodes[0].Status != dagrun.StageFailed {
		t.Fatalf("snapshot = %#v, want failed Task and Stage", snapshot)
	}
}

func TestRunnerRejectsStageSummaryThatOmitsValidatedArtifact(t *testing.T) {
	t.Parallel()

	runner := dagrun.NewRunner(missingArtifactSummaryExecutor{})
	_, err := runner.Run(context.Background(), dagrun.RunRequest{
		TaskID: "summary-missing-artifact",
		Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{
			ID: "code", Title: "实现代码", Outputs: []string{"change.md"},
		}}},
		RootDir: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "Files section does not list artifact path \"change.md\"") {
		t.Fatalf("run error = %v, want omitted Artifact path rejection", err)
	}
}

func TestRunnerRestartsOnlyFailedStageAndPreservesAttemptEvidence(t *testing.T) {
	t.Parallel()
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "understand", Outputs: []string{"requirements.md"}},
		{ID: "code", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"change.md"}},
		{ID: "deliver", DependsOn: []string{"code"}, Inputs: []string{"change.md"}, Outputs: []string{"delivery.md"}},
	}}
	executor := &restartExecutor{delegate: newBarrierExecutor(), calls: make(map[string]int)}
	runner := dagrun.NewRunner(executor)
	root := t.TempDir()
	initialGit := dagrun.GitSelection{ConnectorID: "company-git", CredentialRevision: 1}
	request := dagrun.RunRequest{TaskID: "task-restart", Flow: flow, RootDir: root, Metadata: dagrun.TaskMetadata{Git: initialGit}}
	failed, err := runner.Run(t.Context(), request)
	if err == nil || failed.Status != dagrun.TaskFailed || failed.WorkNodes[1].Attempt != 1 {
		t.Fatalf("first run = %#v, %v", failed, err)
	}
	refreshedGit := dagrun.GitSelection{ConnectorID: "company-git", ConnectorRevision: 2, CredentialRevision: 7}
	completed, err := runner.Restart(t.Context(), request, failed, "code", refreshedGit)
	if err != nil || completed.Status != dagrun.TaskCompleted {
		t.Fatalf("Restart() = %#v, %v", completed, err)
	}
	code := completed.WorkNodes[1]
	if code.Attempt != 2 || code.Git != refreshedGit || len(code.Attempts) != 1 || code.Attempts[0].Attempt != 1 || code.Attempts[0].Git != initialGit || code.Attempts[0].Status != dagrun.StageFailed {
		t.Fatalf("code attempt history = %#v", code)
	}
	if executor.calls["understand"] != 1 || executor.calls["code"] != 2 || executor.calls["deliver"] != 1 {
		t.Fatalf("stage calls = %#v, want completed upstream reused", executor.calls)
	}
}

func TestRunnerResumesFromCompletedStageAndSupersedesItsDownstream(t *testing.T) {
	t.Parallel()
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "understand", Outputs: []string{"requirements.md"}},
		{ID: "code", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"change.md"}},
		{ID: "review", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"review.md"}},
		{ID: "deliver", DependsOn: []string{"code", "review"}, Inputs: []string{"change.md", "review.md"}, Outputs: []string{"delivery.md"}},
	}}
	executor := &resumeExecutor{delegate: newBarrierExecutor(), calls: make(map[string]int), directives: make(map[string]*dagrun.ResumeDirective)}
	runner := dagrun.NewRunner(executor)
	root := t.TempDir()
	request := dagrun.RunRequest{TaskID: "task-resume", Flow: flow, RootDir: root}
	completed, err := runner.Run(t.Context(), request)
	if err != nil || completed.Status != dagrun.TaskCompleted || completed.ExecutionGeneration != 1 {
		t.Fatalf("Run() = %#v, %v", completed, err)
	}
	directive := newResumeDirective(t, "directive-1", "code", "补充边界测试，并保持现有 API 兼容。", "# Review notes\n\n覆盖取消与恢复。\n")
	resumed, err := runner.Resume(t.Context(), request, completed, "code", &directive, dagrun.GitSelection{ConnectorID: "refreshed"})
	if err != nil || resumed.Status != dagrun.TaskCompleted || resumed.ExecutionGeneration != 2 {
		t.Fatalf("Resume() = %#v, %v", resumed, err)
	}
	if executor.calls["understand"] != 1 || executor.calls["code"] != 2 || executor.calls["review"] != 1 || executor.calls["deliver"] != 2 {
		t.Fatalf("stage calls = %#v, want only target/downstream rerun", executor.calls)
	}
	code := resumed.WorkNodes[1]
	if code.Attempt != 2 || code.Directive == nil || code.Directive.Text != directive.Text || len(code.Attempts) != 1 {
		t.Fatalf("resumed code = %#v", code)
	}
	if archived := code.Attempts[0]; archived.Generation != 1 || archived.Status != dagrun.StageSuperseded || !archived.Superseded || archived.Directive != nil {
		t.Fatalf("archived code attempt = %#v", archived)
	}
	deliver := resumed.WorkNodes[3]
	if deliver.Attempt != 2 || len(deliver.Attempts) != 1 || deliver.Attempts[0].Status != dagrun.StageSuperseded || !deliver.Attempts[0].Superseded {
		t.Fatalf("resumed downstream = %#v", deliver)
	}
	if got := executor.directiveFor("code"); got == nil || got.Text != directive.Text || got.Markdown != directive.Markdown {
		t.Fatalf("target request directive = %#v", got)
	}
	if got := executor.directiveFor("deliver"); got != nil {
		t.Fatalf("downstream request unexpectedly received full directive: %#v", got)
	}
}

func TestRunnerResumeRejectsPendingTargetAndInvalidDirective(t *testing.T) {
	t.Parallel()
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "understand", Outputs: []string{"requirements.md"}},
		{ID: "code", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"change.md"}},
	}}
	runner := dagrun.NewRunner(newBarrierExecutor())
	previous := dagrun.NewSnapshot("task-resume-invalid", flow)
	valid := newResumeDirective(t, "directive-invalid", "code", "修正", "# more context\n")
	if _, err := runner.Resume(t.Context(), dagrun.RunRequest{TaskID: previous.TaskID, Flow: flow, RootDir: t.TempDir()}, previous, "code", &valid, dagrun.GitSelection{}); err == nil || !strings.Contains(err.Error(), "pending") {
		t.Fatalf("Resume() pending target error = %v", err)
	}

	completed, err := runner.Run(t.Context(), dagrun.RunRequest{TaskID: previous.TaskID, Flow: flow, RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	invalid := valid
	invalid.MarkdownSHA256 = strings.Repeat("0", 64)
	if _, err := runner.Resume(t.Context(), dagrun.RunRequest{TaskID: previous.TaskID, Flow: flow, RootDir: t.TempDir()}, completed, "code", &invalid, dagrun.GitSelection{}); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("Resume() invalid directive error = %v", err)
	}
	wrongTarget := valid
	wrongTarget.TargetWorkNodeID = "understand"
	if _, err := runner.Resume(t.Context(), dagrun.RunRequest{TaskID: previous.TaskID, Flow: flow, RootDir: t.TempDir()}, completed, "code", &wrongTarget, dagrun.GitSelection{}); err == nil || !strings.Contains(err.Error(), "target") {
		t.Fatalf("Resume() wrong target error = %v", err)
	}
}

func TestRunnerResumeAllowsRunningTargetAndInterruptedStage(t *testing.T) {
	t.Parallel()
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "understand", Outputs: []string{"requirements.md"}},
		{ID: "code", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"change.md"}},
		{ID: "deliver", DependsOn: []string{"code"}, Inputs: []string{"change.md"}, Outputs: []string{"delivery.md"}},
	}}
	executor := &resumeExecutor{delegate: newBarrierExecutor(), calls: make(map[string]int), directives: make(map[string]*dagrun.ResumeDirective)}
	runner := dagrun.NewRunner(executor)
	request := dagrun.RunRequest{TaskID: "task-resume-running", Flow: flow, RootDir: t.TempDir()}
	previous, err := runner.Run(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	previous.Status = dagrun.TaskRunning
	previous.WorkNodes[1].Status = dagrun.StageRunning
	previous.WorkNodes[2].Status = dagrun.StageRunning
	directive := newResumeDirective(t, "directive-running", "code", "从检查点重新执行。", "")
	resumed, err := runner.Resume(t.Context(), request, previous, "code", &directive, dagrun.GitSelection{}, "code", "deliver")
	if err != nil || resumed.Status != dagrun.TaskCompleted || resumed.ExecutionGeneration != 2 {
		t.Fatalf("Resume() = %#v, %v", resumed, err)
	}
	if code := resumed.WorkNodes[1]; code.Attempt != 2 || len(code.Attempts) != 1 || code.Attempts[0].Status != dagrun.StageSuperseded {
		t.Fatalf("running target evidence = %#v", code)
	}
	if deliver := resumed.WorkNodes[2]; deliver.Attempt != 2 || len(deliver.Attempts) != 1 || deliver.Attempts[0].Status != dagrun.StageSuperseded {
		t.Fatalf("interrupted stage must receive a new attempt, got %#v", deliver)
	}
}

func TestRunnerResumesFailedStage(t *testing.T) {
	t.Parallel()
	flow := dagrun.Flow{WorkNodes: []dagrun.Stage{
		{ID: "understand", Outputs: []string{"requirements.md"}},
		{ID: "code", DependsOn: []string{"understand"}, Inputs: []string{"requirements.md"}, Outputs: []string{"change.md"}},
	}}
	executor := &restartExecutor{delegate: newBarrierExecutor(), calls: make(map[string]int)}
	runner := dagrun.NewRunner(executor)
	request := dagrun.RunRequest{TaskID: "task-resume-failed", Flow: flow, RootDir: t.TempDir()}
	failed, err := runner.Run(t.Context(), request)
	if err == nil || failed.Status != dagrun.TaskFailed || failed.WorkNodes[1].Status != dagrun.StageFailed {
		t.Fatalf("Run() = %#v, %v", failed, err)
	}
	resumed, err := runner.Resume(t.Context(), request, failed, "code", nil, dagrun.GitSelection{})
	if err != nil || resumed.Status != dagrun.TaskCompleted || resumed.WorkNodes[1].Attempt != 2 || resumed.WorkNodes[1].Attempts[0].Status != dagrun.StageSuperseded {
		t.Fatalf("Resume() = %#v, %v", resumed, err)
	}
}

func TestResumeDirectiveValidationAndSnapshotCloneAreIsolated(t *testing.T) {
	t.Parallel()
	directive := newResumeDirective(t, "directive-clone", "code", "修正", "# context\n")
	if err := directive.Validate("code"); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	badSize := directive
	badSize.TextSize++
	if err := badSize.Validate("code"); err == nil || !strings.Contains(err.Error(), "size") {
		t.Fatalf("Validate() bad size = %v", err)
	}
	badTextSHA := directive
	badTextSHA.TextSHA256 = strings.Repeat("0", 64)
	if err := badTextSHA.Validate("code"); err == nil || !strings.Contains(err.Error(), "text sha256") {
		t.Fatalf("Validate() bad text sha256 = %v", err)
	}
	tooLarge := directive
	tooLarge.Markdown = ""
	tooLarge.Filename = ""
	tooLarge.MarkdownSHA256 = ""
	tooLarge.MarkdownSize = 0
	tooLarge.TextSHA256 = ""
	tooLarge.TextSize = 0
	tooLarge.Text = strings.Repeat("x", dagrun.MaxResumeDirectiveTextBytes+1)
	if err := tooLarge.Validate("code"); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("Validate() large text = %v", err)
	}
	snapshot := dagrun.Snapshot{ExecutionGeneration: 1, WorkNodes: []dagrun.StageSnapshot{{
		ID: "code", Directive: &directive, Attempts: []dagrun.StageAttemptSnapshot{{Attempt: 1, Generation: 1, Directive: &directive}},
	}}}
	cloned := snapshot.Clone()
	cloned.WorkNodes[0].Directive.Text = "mutated"
	cloned.WorkNodes[0].Attempts[0].Directive.Text = "mutated history"
	if snapshot.WorkNodes[0].Directive.Text != "修正" || snapshot.WorkNodes[0].Attempts[0].Directive.Text != "修正" {
		t.Fatalf("Snapshot.Clone() leaked directive mutation: %#v", snapshot)
	}
}

func newResumeDirective(t *testing.T, id, target, text, markdown string) dagrun.ResumeDirective {
	t.Helper()
	directive := dagrun.ResumeDirective{ID: id, TargetWorkNodeID: target, Text: text, TextSize: int64(len(text)), TextSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(text))), Markdown: markdown, Filename: "correction.md", CreatedBy: "user-1", CreatedAt: time.Date(2026, time.August, 12, 0, 0, 0, 0, time.UTC)}
	if markdown == "" {
		directive.Filename = ""
		return directive
	}
	directive.MarkdownSize = int64(len(markdown))
	directive.MarkdownSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(markdown)))
	return directive
}

type resumeExecutor struct {
	delegate   *barrierExecutor
	mu         sync.Mutex
	calls      map[string]int
	directives map[string]*dagrun.ResumeDirective
}

func (executor *resumeExecutor) Execute(ctx context.Context, request dagrun.StageRequest) error {
	executor.mu.Lock()
	executor.calls[request.Stage.ID]++
	if request.ResumeDirective != nil {
		directive := request.ResumeDirective.Clone()
		executor.directives[request.Stage.ID] = &directive
	} else {
		executor.directives[request.Stage.ID] = nil
	}
	executor.mu.Unlock()
	return executor.delegate.Execute(ctx, request)
}

func (executor *resumeExecutor) directiveFor(workNodeID string) *dagrun.ResumeDirective {
	executor.mu.Lock()
	defer executor.mu.Unlock()
	if directive := executor.directives[workNodeID]; directive != nil {
		cloned := directive.Clone()
		return &cloned
	}
	return nil
}

type restartExecutor struct {
	delegate *barrierExecutor
	mu       sync.Mutex
	calls    map[string]int
}

func (executor *restartExecutor) Execute(ctx context.Context, request dagrun.StageRequest) error {
	executor.mu.Lock()
	executor.calls[request.Stage.ID]++
	executor.mu.Unlock()
	if request.Stage.ID == "code" && request.Attempt == 1 {
		return errors.New("model returned an empty response")
	}
	return executor.delegate.Execute(ctx, request)
}

func TestRunnerRejectsStageWhenUnitGateFails(t *testing.T) {
	t.Parallel()

	workDir := t.TempDir()
	runner := dagrun.NewRunner(newBarrierExecutor())
	snapshot, err := runner.Run(context.Background(), dagrun.RunRequest{
		TaskID: "failed-unit-gate",
		Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{
			ID: "code", Title: "实现代码", Outputs: []string{"change.md"},
			UnitGate: &dagrun.UnitGate{Command: "sh", Args: []string{"-c", "printf 'gate failed' >&2; exit 7"}},
		}}},
		RootDir: t.TempDir(),
		WorkDir: workDir,
	})
	if err == nil || !contains(err.Error(), "unit gate") || !contains(err.Error(), "gate failed") {
		t.Fatalf("run error = %v, want unit gate output", err)
	}
	if snapshot.Status != dagrun.TaskFailed || snapshot.WorkNodes[0].Status != dagrun.StageFailed {
		t.Fatalf("snapshot did not fail after unit gate: %+v", snapshot)
	}
}

func TestRunnerEnforcesStageTimeout(t *testing.T) {
	t.Parallel()

	runner := dagrun.NewRunner(blockingExecutor{})
	started := time.Now()
	snapshot, err := runner.Run(context.Background(), dagrun.RunRequest{
		TaskID: "timed-out-stage",
		Flow: dagrun.Flow{WorkNodes: []dagrun.Stage{{
			ID: "code", Title: "实现代码", Outputs: []string{"change.md"}, Timeout: 30 * time.Millisecond,
		}}},
		RootDir: t.TempDir(),
	})
	if err == nil || !contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Fatalf("run error = %v, want stage deadline exceeded", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("stage timeout took %s", elapsed)
	}
	if snapshot.Status != dagrun.TaskFailed || snapshot.WorkNodes[0].Status != dagrun.StageFailed {
		t.Fatalf("snapshot did not fail on timeout: %+v", snapshot)
	}
}

type barrierExecutor struct {
	want     map[string]struct{}
	started  map[string]struct{}
	requests map[string]dagrun.StageRequest
	mu       sync.Mutex
	release  chan struct{}
	once     sync.Once
}

type retryOnceExecutor struct {
	mu       sync.Mutex
	calls    int
	delegate *barrierExecutor
}

type reviewVerdictExecutor struct {
	mu           sync.Mutex
	calls        map[string]int
	delegate     *barrierExecutor
	schemaDigest string
	reworkTarget string
}

func (e *reviewVerdictExecutor) Execute(ctx context.Context, request dagrun.StageRequest) error {
	e.mu.Lock()
	e.calls[request.Stage.ID]++
	call := e.calls[request.Stage.ID]
	e.mu.Unlock()
	if err := e.delegate.Execute(ctx, request); err != nil {
		return err
	}
	if request.Stage.ID != "review" {
		return nil
	}
	decision := "pass"
	targetWorkNodeID := ""
	reason := "review passed"
	findings := []map[string]any{}
	if call == 1 {
		decision = "rework"
		targetWorkNodeID = e.reworkTarget
		if targetWorkNodeID == "" {
			targetWorkNodeID = "implement"
		}
		reason = "tests are incomplete"
		findings = []map[string]any{{"id": "F-1", "severity": "medium", "blocking": true, "reason": "regression is uncovered"}}
	}
	inputDigests := make(map[string]string, len(request.InputArtifacts))
	for _, input := range request.InputArtifacts {
		inputDigests[input.Name] = input.SHA256
	}
	document, err := json.Marshal(map[string]any{
		"schemaVersion": "fusion.backend-tdd/v1", "schemaDigest": e.schemaDigest,
		"taskId": request.TaskID, "workNodeId": request.Stage.ID, "attempt": request.Attempt,
		"generatedAt": "2026-08-20T00:00:00Z", "inputDigests": inputDigests,
		"decision": decision, "targetWorkNodeId": targetWorkNodeID, "reason": reason, "findings": findings,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(request.OutputDir, "review-verdict.json"), append(document, '\n'), 0o644)
}

func (e *reviewVerdictExecutor) callCount(workNodeID string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls[workNodeID]
}

func (e *retryOnceExecutor) Execute(ctx context.Context, request dagrun.StageRequest) error {
	e.mu.Lock()
	e.calls++
	call := e.calls
	e.mu.Unlock()
	if call == 1 {
		return errors.New("adapter crashed")
	}
	return e.delegate.Execute(ctx, request)
}

func newBarrierExecutor(workNodeIDs ...string) *barrierExecutor {
	want := make(map[string]struct{}, len(workNodeIDs))
	for _, id := range workNodeIDs {
		want[id] = struct{}{}
	}
	return &barrierExecutor{
		want:     want,
		started:  make(map[string]struct{}, len(workNodeIDs)),
		requests: make(map[string]dagrun.StageRequest),
		release:  make(chan struct{}),
	}
}

func (e *barrierExecutor) Execute(ctx context.Context, request dagrun.StageRequest) error {
	e.mu.Lock()
	request.InputArtifacts = append([]dagrun.ResolvedArtifact(nil), request.InputArtifacts...)
	e.requests[request.Stage.ID] = request
	e.mu.Unlock()
	if _, ok := e.want[request.Stage.ID]; ok {
		e.mu.Lock()
		e.started[request.Stage.ID] = struct{}{}
		if len(e.started) == len(e.want) {
			e.once.Do(func() { close(e.release) })
		}
		e.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-e.release:
		}
	}

	if err := os.MkdirAll(request.OutputDir, 0o755); err != nil {
		return err
	}
	artifacts := make([]map[string]string, 0, len(request.Stage.Outputs))
	for _, name := range request.Stage.Outputs {
		if err := os.WriteFile(filepath.Join(request.OutputDir, name), []byte("demo output for "+request.Stage.ID+"\n"), 0o644); err != nil {
			return err
		}
		artifacts = append(artifacts, map[string]string{"name": name, "path": name})
	}
	manifest, err := json.Marshal(map[string]any{"artifacts": artifacts})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(request.AttemptDir, "artifacts.json"), append(manifest, '\n'), 0o644); err != nil {
		return fmt.Errorf("write artifacts manifest: %w", err)
	}
	paths := make([]string, 0, len(request.Stage.Outputs))
	for _, output := range request.Stage.Outputs {
		paths = append(paths, output)
	}
	return os.WriteFile(filepath.Join(request.AttemptDir, "result.md"), []byte(resultSummary(paths...)), 0o644)
}

func (e *barrierExecutor) inputsFor(workNodeID string) []dagrun.ResolvedArtifact {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]dagrun.ResolvedArtifact(nil), e.requests[workNodeID].InputArtifacts...)
}

func (e *barrierExecutor) parallelStagesMet() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.started) == len(e.want)
}

type incompleteExecutor struct{}

type blockingExecutor struct{}

type arrayManifestExecutor struct{}

type malformedSummaryExecutor struct{}

type missingArtifactSummaryExecutor struct{}

type jsonContractExecutor struct{ content string }

func (executor jsonContractExecutor) Execute(_ context.Context, request dagrun.StageRequest) error {
	name := request.Stage.Outputs[0]
	if err := os.WriteFile(filepath.Join(request.OutputDir, name), []byte(executor.content), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(request.AttemptDir, "result.md"), []byte(resultSummary(name)), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(request.AttemptDir, "artifacts.json"), []byte(`{"artifacts":[{"name":"`+name+`","path":"`+name+`"}]}`), 0o644)
}

func (arrayManifestExecutor) Execute(_ context.Context, request dagrun.StageRequest) error {
	if err := os.WriteFile(filepath.Join(request.OutputDir, "requirements.md"), []byte("requirements\n"), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(request.AttemptDir, "result.md"), []byte(resultSummary("requirements.md")), 0o644); err != nil {
		return err
	}
	return os.WriteFile(
		filepath.Join(request.AttemptDir, "artifacts.json"),
		[]byte("[{\"name\":\"requirements.md\",\"path\":\"requirements.md\"}]\n"),
		0o644,
	)
}

func (malformedSummaryExecutor) Execute(_ context.Context, request dagrun.StageRequest) error {
	if err := os.WriteFile(filepath.Join(request.OutputDir, "change.md"), []byte("change\n"), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(request.AttemptDir, "result.md"), []byte("# Result\n\nCompleted.\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(request.AttemptDir, "artifacts.json"), []byte("{\"artifacts\":[{\"name\":\"change.md\",\"path\":\"change.md\"}]}\n"), 0o644)
}

func (missingArtifactSummaryExecutor) Execute(_ context.Context, request dagrun.StageRequest) error {
	if err := os.WriteFile(filepath.Join(request.OutputDir, "change.md"), []byte("change\n"), 0o644); err != nil {
		return err
	}
	result := strings.Replace(resultSummary("change.md"), "`change.md`", "`other.md`", 1)
	if err := os.WriteFile(filepath.Join(request.AttemptDir, "result.md"), []byte(result), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(request.AttemptDir, "artifacts.json"), []byte("{\"artifacts\":[{\"name\":\"change.md\",\"path\":\"change.md\"}]}\n"), 0o644)
}

func resultSummary(paths ...string) string {
	files := make([]string, 0, len(paths))
	for _, path := range paths {
		files = append(files, "- `"+path+"` — declared artifact")
	}
	return "# Stage Summary\n\n## 结果 / Outcome\n\nCompleted.\n\n## 文件 / Files\n\n" + strings.Join(files, "\n") + "\n\n## 链接 / Links\n\n- 无 / None\n\n## 验证 / Verification\n\n- Checks passed.\n\n## 风险与后续 / Risks and follow-ups\n\n- 无 / None\n"
}

func (blockingExecutor) Execute(ctx context.Context, _ dagrun.StageRequest) error {
	<-ctx.Done()
	return ctx.Err()
}

func (incompleteExecutor) Execute(_ context.Context, request dagrun.StageRequest) error {
	if err := os.WriteFile(filepath.Join(request.OutputDir, "change.md"), []byte("change\n"), 0o644); err != nil {
		return err
	}
	return os.WriteFile(
		filepath.Join(request.AttemptDir, "artifacts.json"),
		[]byte("{\"artifacts\":[{\"name\":\"change.md\",\"path\":\"change.md\"}]}\n"),
		0o644,
	)
}

func contains(value, substring string) bool {
	for i := 0; i+len(substring) <= len(value); i++ {
		if value[i:i+len(substring)] == substring {
			return true
		}
	}
	return false
}

func findStageSnapshot(t *testing.T, snapshot dagrun.Snapshot, workNodeID string) dagrun.StageSnapshot {
	t.Helper()
	for _, stage := range snapshot.WorkNodes {
		if stage.ID == workNodeID {
			return stage
		}
	}
	t.Fatalf("snapshot is missing stage %q", workNodeID)
	return dagrun.StageSnapshot{}
}
