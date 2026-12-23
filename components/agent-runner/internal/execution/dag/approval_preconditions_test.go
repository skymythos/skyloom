package dagrun

import (
	"context"
	"testing"
	"time"
)

func TestApprovalIncarnationConditionsRejectReusedRequest(t *testing.T) {
	now := time.Now().UTC()
	pending := &PendingApproval{ID: "same-id", Generation: 3, WorkNodeID: "review", Artifact: ArtifactSnapshot{SHA256: "digest"}, RequestedAt: now, ExpiresAt: now.Add(time.Hour)}
	snapshot := Snapshot{TaskID: "task", Status: TaskPaused, ExecutionGeneration: 3, PendingApproval: pending}
	command := ApprovalCommand{CommandID: "command", ApprovalID: "same-id", Decision: ApprovalReject, Reason: "changes", ExpectedExecutionGeneration: 3, ExpectedArtifactDigest: "digest", ExpectedRequestedAt: now, ExpectedWorkNodeID: "review"}
	for _, change := range []func(*ApprovalCommand){func(c *ApprovalCommand) { c.ExpectedRequestedAt = now.Add(-time.Second) }, func(c *ApprovalCommand) { c.ExpectedArtifactDigest = "old" }, func(c *ApprovalCommand) { c.ExpectedExecutionGeneration = 2 }, func(c *ApprovalCommand) { c.ExpectedWorkNodeID = "other" }} {
		wrong := command
		change(&wrong)
		got, err := new(Runner).DecideApproval(context.Background(), RunRequest{TaskID: "task"}, snapshot, wrong)
		if err == nil || len(got.ApprovalJournal) != 0 || got.PendingApproval == nil {
			t.Fatalf("mismatched incarnation applied: %+v %v", got, err)
		}
	}
	got, err := new(Runner).DecideApproval(context.Background(), RunRequest{TaskID: "task"}, snapshot, command)
	if err != nil || len(got.ApprovalJournal) != 1 || got.ApprovalJournal[0].Decision != ApprovalReject {
		t.Fatalf("current request rejected: %+v %v", got, err)
	}
}
