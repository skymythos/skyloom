package runnerclient

import (
	"errors"
	"strings"
	"testing"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestExecutionAndWatchEventPreserveFrozenRevisionAndResult(t *testing.T) {
	projection := &runnerv1.ExecutionProjection{
		TaskId: "task", WorkspaceId: "workspace", Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_COMPLETED,
		Worknodes: []*runnerv1.StageProjection{{
			WorkNodeId: "implement", Status: runnerv1.StageStatus_STAGE_STATUS_COMPLETED,
			Attempt: 6, CodeRevision: "revision-6", Result: "Published PR #42",
		}},
	}
	snapshot, err := execution(projection)
	if err != nil || snapshot.WorkNodes[0].CodeRevision != "revision-6" || snapshot.WorkNodes[0].Result != "Published PR #42" {
		t.Fatalf("execution = %#v, %v", snapshot, err)
	}
	watched, err := event(&runnerv1.ExecutionEvent{
		TaskId: "task", Sequence: 1, Type: runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_TASK_COMPLETED, Projection: projection,
	})
	if err != nil || watched.Execution == nil || watched.Execution.WorkNodes[0].CodeRevision != "revision-6" {
		t.Fatalf("watch event = %#v, %v", watched, err)
	}
}

func TestExecutionProjectionValidatesWorkspaceCheckpointReference(t *testing.T) {
	valid := &runnerv1.ExecutionProjection{TaskId: "task", WorkspaceId: "workspace", Status: runnerv1.ExecutionStatus_EXECUTION_STATUS_RUNNING, WorkspaceCheckpointJson: []byte(`{"id":"cp-1","sha256":"` + strings.Repeat("a", 64) + `"}`)}
	got, err := execution(valid)
	if err != nil || got.Checkpoint == nil || got.Checkpoint.ID != "cp-1" {
		t.Fatalf("valid checkpoint = %#v, %v", got.Checkpoint, err)
	}
	for _, raw := range [][]byte{[]byte(`{"id":"cp-1","sha256":"bad"}`), []byte(`{"id":" ","sha256":"` + strings.Repeat("a", 64) + `"}`), []byte(`{"id":"cp-1","sha256":"` + strings.Repeat("A", 64) + `"}`), []byte(`{"id":"cp-1","sha256":"` + strings.Repeat("a", 64) + `","extra":true}`)} {
		invalid := proto.Clone(valid).(*runnerv1.ExecutionProjection)
		invalid.WorkspaceCheckpointJson = raw
		if _, err := execution(invalid); !errors.Is(err, runnerport.ErrProtocolViolation) {
			t.Fatalf("invalid checkpoint %s error = %v", raw, err)
		}
	}
}

func TestMapV1ErrorRedactsRemoteInvalidArgumentAndKeepsLocalCause(t *testing.T) {
	const secret = "runner-secret-must-not-leak"
	remote, detailErr := status.New(codes.InvalidArgument, "frozen execution manifest is invalid: bearer "+secret).WithDetails(&runnerv1.RunnerErrorDetail{Reason: runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_EXECUTION_MANIFEST_INVALID})
	if detailErr != nil {
		t.Fatal(detailErr)
	}
	err := mapV1Error(nil, "start execution", remote.Err())
	if !errors.Is(err, runnerport.ErrExecutionManifestInvalid) {
		t.Fatalf("mapV1Error() errors.Is(ErrExecutionManifestInvalid) = false: %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("mapV1Error() leaked remote secret: %q", err)
	}
	if got, want := err.Error(), "invalid frozen execution manifest"; got != want {
		t.Fatalf("mapV1Error() = %q, want %q", got, want)
	}
}

func TestMapV1ErrorKeepsStableInvalidArgumentDetailWithoutRemoteText(t *testing.T) {
	const secret = "runner-secret-must-not-leak"
	remote, err := status.New(codes.InvalidArgument, "runtime archive rejected: bearer "+secret).WithDetails(&runnerv1.RunnerErrorDetail{Reason: runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_RUNTIME_ARCHIVE_INVALID})
	if err != nil {
		t.Fatal(err)
	}
	mapped := mapV1Error(nil, "import runtime", remote.Err())
	if !errors.Is(mapped, runnerport.ErrRuntimeArchiveInvalid) {
		t.Fatalf("mapV1Error() errors.Is(ErrRuntimeArchiveInvalid) = false: %v", mapped)
	}
	if strings.Contains(mapped.Error(), secret) {
		t.Fatalf("mapV1Error() leaked remote secret: %q", mapped)
	}
}

func TestMapV1ErrorRedactsUnhandledRemoteFailureAndKeepsLocalCause(t *testing.T) {
	const secret = "runner-secret-must-not-leak"
	err := mapV1Error(nil, "start execution", status.Error(codes.Internal, "remote supervisor failed with bearer "+secret))
	if !errors.Is(err, runnerport.ErrRemoteFailure) {
		t.Fatalf("mapV1Error() errors.Is(ErrRemoteFailure) = false: %v", err)
	}
	if got, want := status.Code(err), codes.Internal; got != want {
		t.Fatalf("mapV1Error() status code = %v, want %v", got, want)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("mapV1Error() leaked remote secret: %q", err)
	}
	if got, want := err.Error(), "runner v1 start execution failed"; got != want {
		t.Fatalf("mapV1Error() = %q, want %q", got, want)
	}
}
