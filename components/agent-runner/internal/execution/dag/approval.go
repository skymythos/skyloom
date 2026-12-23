package dagrun

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type ApprovalDecision string

const (
	ApprovalApprove        ApprovalDecision = "approve"
	ApprovalRequestChanges ApprovalDecision = "request_changes"
	ApprovalReject         ApprovalDecision = "reject"
	ApprovalTimeout        ApprovalDecision = "timeout"
)

type PendingApproval struct {
	ID          string           `json:"id"`
	WorkNodeID  string           `json:"workNodeId"`
	Attempt     int              `json:"attempt"`
	Generation  int              `json:"generation"`
	Artifact    ArtifactSnapshot `json:"artifact"`
	RequestedAt time.Time        `json:"requestedAt"`
	ExpiresAt   time.Time        `json:"expiresAt"`
}

type ApprovalRecord struct {
	RequestedAt         time.Time        `json:"requestedAt,omitempty"`
	ExecutionGeneration int              `json:"executionGeneration,omitempty"`
	ArtifactDigest      string           `json:"artifactDigest,omitempty"`
	WorkNodeID          string           `json:"workNodeId,omitempty"`
	CommandID           string           `json:"commandId"`
	ApprovalID          string           `json:"approvalId"`
	Decision            ApprovalDecision `json:"decision"`
	Reason              string           `json:"reason,omitempty"`
	DecidedAt           time.Time        `json:"decidedAt"`
}

type ApprovalCommand struct {
	ExpectedExecutionGeneration uint64           `json:"expectedExecutionGeneration,omitempty"`
	ExpectedArtifactDigest      string           `json:"expectedArtifactDigest,omitempty"`
	ExpectedRequestedAt         time.Time        `json:"expectedRequestedAt,omitempty"`
	ExpectedWorkNodeID          string           `json:"expectedWorkNodeId,omitempty"`
	CommandID                   string           `json:"commandId"`
	ApprovalID                  string           `json:"approvalId"`
	Decision                    ApprovalDecision `json:"decision"`
	Reason                      string           `json:"reason,omitempty"`
}

func (r *Runner) DecideApproval(ctx context.Context, request RunRequest, previous Snapshot, command ApprovalCommand) (Snapshot, error) {
	previous = previous.Clone()
	if previous.TaskID != request.TaskID {
		return previous, errors.New("approval snapshot does not belong to task")
	}
	if command.CommandID == "" || command.ApprovalID == "" {
		return previous, errors.New("approval commandId and approvalId are required")
	}
	for _, record := range previous.ApprovalJournal {
		if record.CommandID == command.CommandID {
			if record.ApprovalID != command.ApprovalID || record.Decision != command.Decision {
				return previous, errors.New("approval commandId was already used with different content")
			}
			return previous, nil
		}
	}
	pending := previous.PendingApproval
	if previous.Status != TaskPaused || pending == nil {
		return previous, errors.New("task has no pending approval")
	}
	if pending.ID != command.ApprovalID || pending.Generation != executionGeneration(previous) {
		return previous, errors.New("approval does not match the pending execution generation")
	}
	if err := ValidateApprovalPreconditions(previous, command); err != nil {
		return previous, err
	}
	if time.Now().After(pending.ExpiresAt) {
		command.Decision = ApprovalTimeout
		if command.Reason == "" {
			command.Reason = "approval deadline exceeded"
		}
	}
	switch command.Decision {
	case ApprovalApprove:
	case ApprovalRequestChanges, ApprovalReject:
		if command.Reason == "" {
			return previous, fmt.Errorf("%s decision requires reason", command.Decision)
		}
	case ApprovalTimeout:
		if command.Reason == "" {
			command.Reason = "approval deadline exceeded"
		}
	default:
		return previous, fmt.Errorf("unsupported approval decision %q", command.Decision)
	}
	previous.ApprovalJournal = append(previous.ApprovalJournal, ApprovalRecord{
		CommandID: command.CommandID, ApprovalID: command.ApprovalID, Decision: command.Decision,
		RequestedAt: pending.RequestedAt, ExecutionGeneration: pending.Generation, ArtifactDigest: pending.Artifact.SHA256, WorkNodeID: pending.WorkNodeID,
		Reason: command.Reason, DecidedAt: time.Now().UTC(),
	})
	previous.PendingApproval = nil
	switch command.Decision {
	case ApprovalApprove:
		previous.Status = TaskRunning
		publishSnapshot(request.OnSnapshot, previous)
		return r.run(ctx, request, previous)
	case ApprovalRequestChanges:
		next, applied, err := applyTransition(request.Flow, previous, transitionRequest{
			ID: "approval-changes:" + command.CommandID, Kind: "approval_request_changes",
			SourceWorkNodeID: pending.WorkNodeID, SourceAttempt: pending.Attempt,
			TargetWorkNodeID: pending.WorkNodeID, Reason: command.Reason, EvidenceSHA256: pending.Artifact.SHA256,
			Git: previous.Git,
		})
		if err != nil {
			previous.Status = TaskFailed
			publishSnapshot(request.OnSnapshot, previous)
			return previous, err
		}
		if !applied {
			return previous, errors.New("duplicate approval transition cannot make progress")
		}
		publishSnapshot(request.OnSnapshot, next)
		return r.run(ctx, request, next)
	case ApprovalReject, ApprovalTimeout:
		previous.Status = TaskFailed
		publishSnapshot(request.OnSnapshot, previous)
		return previous, nil
	default:
		panic("approval decision validated above")
	}
}

func approvalAlreadyGranted(snapshot Snapshot, approvalID string) bool {
	for _, record := range snapshot.ApprovalJournal {
		if record.ApprovalID == approvalID && record.Decision == ApprovalApprove {
			return true
		}
	}
	return false
}

// ValidateApprovalPreconditions 在持有执行转换锁时和写决定前重复验证冻结请求。
// 旧入口没有新增字段时保留兼容；统一交互必须提供完整条件。
func ValidateApprovalPreconditions(snapshot Snapshot, command ApprovalCommand) error {
	pending := snapshot.PendingApproval
	if pending == nil || pending.ID != command.ApprovalID {
		return errors.New("approval is no longer pending")
	}
	if command.ExpectedExecutionGeneration != 0 && (command.ExpectedExecutionGeneration != uint64(executionGeneration(snapshot)) || command.ExpectedExecutionGeneration != uint64(pending.Generation)) {
		return errors.New("approval generation changed")
	}
	if command.ExpectedArtifactDigest != "" || !command.ExpectedRequestedAt.IsZero() || command.ExpectedWorkNodeID != "" {
		if command.ExpectedArtifactDigest == "" || command.ExpectedRequestedAt.IsZero() || command.ExpectedWorkNodeID == "" || pending.Artifact.SHA256 != command.ExpectedArtifactDigest || !pending.RequestedAt.Equal(command.ExpectedRequestedAt) || pending.WorkNodeID != command.ExpectedWorkNodeID {
			return errors.New("approval request incarnation changed")
		}
	}
	return nil
}
