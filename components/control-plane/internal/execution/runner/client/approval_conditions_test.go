package runnerclient

import (
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
	"testing"
	"time"
)

func TestApprovalClientCarriesAtomicConditionsToActualGRPCPort(t *testing.T) {
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret")
	requested := time.Now().UTC()
	_, err := client.ApplyCommand(t.Context(), runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, RequestedByUserID: "actor", IdempotencyKey: "source-command", Command: runnerport.ApprovalDecisionCommand{ApprovalID: "approval-1", ExpectedExecutionGeneration: 3, Decision: runnerport.ApprovalApprove, ExpectedArtifactDigest: "digest", ExpectedRequestedAt: requested, ExpectedWorkNodeID: "review"}})
	if err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	command := server.commands[0].GetCommand().GetApprovalDecision()
	if command.GetExpectedArtifactDigest() != "digest" || !command.GetExpectedRequestedAt().AsTime().Equal(requested) || command.GetExpectedWorkNodeId() != "review" || server.commands[0].GetIdempotencyKey() != "source-command" {
		t.Fatalf("lost guard conditions: %+v", command)
	}
}

func TestApprovalReadModelDistinguishesExactAndLegacyRequestVersion(t *testing.T) {
	requested := time.Date(2026, 9, 29, 3, 4, 5, 123456789, time.UTC)
	projection := &runnerv1.ExecutionProjection{TaskId: "task", WorkspaceId: "workspace", Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_PAUSED, PendingApproval: &runnerv1.PendingApprovalProjection{ApprovalId: "request", WorkNodeId: "review", ExecutionGeneration: 4, Artifact: &runnerv1.ArtifactProjection{Digest: "digest"}, RequestedAtUnixMillis: requested.UnixMilli(), RequestedAt: timestamppb.New(requested)}}
	result, err := execution(projection)
	if err != nil || !result.PendingApproval.RequestVersionSupported || !result.PendingApproval.RequestedAt.Equal(requested) {
		t.Fatalf("precise projection lost %+v %v", result, err)
	}
	projection.PendingApproval.RequestedAt = nil
	result, err = execution(projection)
	if err != nil || result.PendingApproval.RequestVersionSupported {
		t.Fatalf("legacy projection trusted for guarded command %+v %v", result, err)
	}
}

func TestApprovalClientCarriesPublishCredential(t *testing.T) {
	server := &recordingRunnerV1{}
	client := newTestV1Client(t, server, "runner-secret")
	publish := runnerport.PublishConfig{GitToken: "fresh-token", Provider: "github", APIBaseURL: "https://api.github.example"}
	_, err := client.ApplyCommand(t.Context(), runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: "workspace-1", TaskID: "task-1"}, RequestedByUserID: "actor", IdempotencyKey: "approve", Command: runnerport.ApprovalDecisionCommand{ApprovalID: "approval-1", ExpectedExecutionGeneration: 3, Decision: runnerport.ApprovalApprove, Publish: publish}})
	if err != nil {
		t.Fatal(err)
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	got := server.commands[0].GetCommand().GetApprovalDecision().GetPublish()
	if got.GetGitToken() != "fresh-token" || got.GetProvider() != "github" || got.GetApiBaseUrl() != "https://api.github.example" {
		t.Fatalf("approval publish = %+v", got)
	}
}
