package remotetask

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	personalmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/personal"
	workflowmemory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/workflow"
)

type TaskMemoryContributionArtifact struct {
	WorkNodeID string `json:"workNodeId"`
	Attempt    int    `json:"attempt"`
	SHA256     string `json:"sha256"`
	Content    []byte `json:"content,omitempty"`
	Error      string `json:"error,omitempty"`
}

type TaskMemoryContributionDelivery struct {
	ID                  string                           `json:"id"`
	TaskID              string                           `json:"taskId"`
	WorkspaceID         string                           `json:"workspaceId"`
	ProjectID           string                           `json:"projectId,omitempty"`
	UserID              string                           `json:"userId"`
	FlowID              string                           `json:"flowId"`
	ExecutionGeneration int                              `json:"executionGeneration"`
	Artifacts           []TaskMemoryContributionArtifact `json:"artifacts"`
	Attempts            uint                             `json:"-"`
	Receipt             workflowmemory.CaptureReceipt    `json:"-"`
}

type terminalMemoryRepository interface {
	SaveTerminalWithMemoryContribution(context.Context, persistedRecord, uint64, TaskMemoryContributionDelivery) (persistedRecord, error)
}

type TaskMemoryContributionOutbox interface {
	ClaimTaskMemoryContributions(context.Context, string, uint, time.Duration, time.Time) ([]TaskMemoryContributionDelivery, error)
	CompleteTaskMemoryContribution(context.Context, string, string, time.Time) error
	RetryTaskMemoryContribution(context.Context, string, string, string, time.Time, bool) error
}

type taskMemoryContributionReceiptWriter interface {
	CompleteTaskMemoryContributionWithReceipt(context.Context, string, string, time.Time, workflowmemory.CaptureReceipt) error
	RetryTaskMemoryContributionWithReceipt(context.Context, string, string, string, time.Time, bool, workflowmemory.CaptureReceipt) error
}

type taskMemoryContributionStatusReader interface {
	GetTaskMemoryContributionStatus(context.Context, string, int) (*MemoryContributionStatus, error)
}

type WorkflowMemoryCapture interface {
	CaptureTaskContribution(context.Context, workflowmemory.CaptureTaskContributionRequest) (workflowmemory.CaptureReceipt, error)
}

type MemoryContributor func(context.Context, TaskMemoryContributionDelivery) (identity.Principal, error)

var ErrMemoryBeforeEpoch = errors.New("memory source predates native memory epoch")

type MemoryContributionRelay struct {
	authorize   MemoryContributor
	outbox      TaskMemoryContributionOutbox
	bridge      WorkflowMemoryCapture
	owner       string
	lease       time.Duration
	maxAttempts uint
	enabled     func(context.Context) (bool, error)
	now         func() time.Time
}

func NewMemoryContributionRelay(outbox TaskMemoryContributionOutbox, bridge WorkflowMemoryCapture, owner string, authorize MemoryContributor) (*MemoryContributionRelay, error) {
	owner = strings.TrimSpace(owner)
	if outbox == nil || bridge == nil || owner == "" || authorize == nil {
		return nil, errors.New("Task Memory Contribution relay configuration is invalid")
	}
	return &MemoryContributionRelay{authorize: authorize, outbox: outbox, bridge: bridge, owner: owner, lease: 3 * time.Minute, maxAttempts: 8, now: func() time.Time { return time.Now().UTC() }}, nil
}

// SetEnabled 在领取 outbox 前读取控制面开关。关闭时保留全部待投递记录。
func (r *MemoryContributionRelay) SetEnabled(enabled func(context.Context) (bool, error)) error {
	if enabled == nil {
		return errors.New("Task Memory Contribution enabled resolver is required")
	}
	r.enabled = enabled
	return nil
}

func (r *MemoryContributionRelay) RunOnce(ctx context.Context, limit uint) (int, error) {
	if r.enabled != nil {
		enabled, err := r.enabled(ctx)
		if err != nil {
			return 0, err
		}
		if !enabled {
			return 0, nil
		}
	}
	if limit == 0 {
		limit = 1
	}
	if limit > 1 {
		limit = 1
	}
	deliveries, err := r.outbox.ClaimTaskMemoryContributions(ctx, r.owner, limit, r.lease, r.now())
	if err != nil {
		return 0, err
	}
	processed := 0
	var runErr error
	for _, delivery := range deliveries {
		principal, admitErr := r.authorize(ctx, delivery)
		if errors.Is(admitErr, ErrMemoryBeforeEpoch) {
			if err = r.outbox.CompleteTaskMemoryContribution(ctx, delivery.ID, r.owner, r.now()); err != nil {
				runErr = errors.Join(runErr, err)
			}
			continue
		}
		err = admitErr
		receipt := delivery.Receipt
		artifacts := make([]workflowmemory.ContributionArtifact, 0, len(delivery.Artifacts))
		for _, artifact := range delivery.Artifacts {
			if artifact.Error != "" {
				err = fmt.Errorf("capture memory-contribution.json: %s", artifact.Error)
				break
			}
			artifacts = append(artifacts, workflowmemory.ContributionArtifact{WorkNodeID: artifact.WorkNodeID, Attempt: artifact.Attempt, SHA256: artifact.SHA256, Content: append([]byte(nil), artifact.Content...)})
		}
		if err == nil {
			captureCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
			var captured workflowmemory.CaptureReceipt
			captured, err = r.bridge.CaptureTaskContribution(captureCtx, workflowmemory.CaptureTaskContributionRequest{Principal: principal, TaskID: delivery.TaskID, WorkspaceID: delivery.WorkspaceID, ProjectID: delivery.ProjectID, FlowID: delivery.FlowID, ExecutionGeneration: delivery.ExecutionGeneration, Contributions: artifacts})
			receipt = mergeTaskMemoryReceipts(receipt, captured)
			cancel()
		}
		if err == nil {
			if writer, ok := r.outbox.(taskMemoryContributionReceiptWriter); ok {
				err = writer.CompleteTaskMemoryContributionWithReceipt(ctx, delivery.ID, r.owner, r.now(), receipt)
			} else {
				err = r.outbox.CompleteTaskMemoryContribution(ctx, delivery.ID, r.owner, r.now())
			}
			if err == nil {
				processed++
				continue
			}
		}
		permanent := errors.Is(err, workflowmemory.ErrInvalidContribution) || errors.Is(err, personalmemory.ErrSensitive) || len(delivery.Artifacts) == 0
		dead := permanent || delivery.Attempts+1 >= r.maxAttempts
		retryAt := r.now().Add(time.Second * time.Duration(1<<min(delivery.Attempts+1, 6)))
		var retryErr error
		if writer, ok := r.outbox.(taskMemoryContributionReceiptWriter); ok {
			retryErr = writer.RetryTaskMemoryContributionWithReceipt(ctx, delivery.ID, r.owner, boundedTaskMemoryError(err), retryAt, dead, receipt)
		} else {
			retryErr = r.outbox.RetryTaskMemoryContribution(ctx, delivery.ID, r.owner, boundedTaskMemoryError(err), retryAt, dead)
		}
		if retryErr != nil {
			runErr = errors.Join(runErr, retryErr)
		} else {
			runErr = errors.Join(runErr, err)
		}
		err = nil
	}
	return processed, runErr
}

func mergeTaskMemoryReceipts(previous, current workflowmemory.CaptureReceipt) workflowmemory.CaptureReceipt {
	if current.IdempotencyKey != "" {
		previous.IdempotencyKey = current.IdempotencyKey
	}
	previous.Disabled = previous.Disabled || current.Disabled
	previous.EvidenceCount = max(previous.EvidenceCount, current.EvidenceCount)
	previous.CandidateCount = max(previous.CandidateCount, current.CandidateCount)
	indices := make(map[string]int, len(previous.Results))
	for index, result := range previous.Results {
		indices[result.Scope+"\x00"+result.ProjectID+"\x00"+result.ID] = index
	}
	for _, result := range current.Results {
		key := result.Scope + "\x00" + result.ProjectID + "\x00" + result.ID
		if index, exists := indices[key]; exists {
			if result.Revision > previous.Results[index].Revision {
				previous.Results[index] = result
			}
			continue
		}
		indices[key] = len(previous.Results)
		previous.Results = append(previous.Results, result)
	}
	return previous
}

func (r *MemoryContributionRelay) Run(ctx context.Context, interval time.Duration, limit uint, onError func(error)) {
	if interval <= 0 {
		interval = time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if _, err := r.RunOnce(ctx, limit); err != nil && ctx.Err() == nil && onError != nil {
			onError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func collectTaskMemoryContribution(ctx context.Context, runner runnerport.Client, snapshot TaskSnapshot) *TaskMemoryContributionDelivery {
	if runner == nil || snapshot.Status != TaskCompleted || snapshot.CreatedByUserID == "" {
		return nil
	}
	delivery := &TaskMemoryContributionDelivery{ID: fmt.Sprintf("task-memory-%s-%d", snapshot.TaskID, snapshot.ExecutionGeneration), TaskID: snapshot.TaskID, WorkspaceID: snapshot.WorkspaceID, ProjectID: snapshot.ProjectID, UserID: snapshot.CreatedByUserID, FlowID: snapshot.FlowID, ExecutionGeneration: snapshot.ExecutionGeneration, Artifacts: []TaskMemoryContributionArtifact{}}
	for _, worknode := range snapshot.WorkNodes {
		if worknode.Status != StageCompleted {
			continue
		}
		for _, artifact := range worknode.Artifacts {
			if artifact.Name != workflowmemory.ArtifactName && filepath.Base(artifact.Path) != workflowmemory.ArtifactName {
				continue
			}
			captured := TaskMemoryContributionArtifact{WorkNodeID: worknode.ID, Attempt: worknode.Attempt, SHA256: artifact.SHA256}
			if artifact.Size <= 0 || artifact.Size > 8<<10 {
				captured.Error = "artifact exceeds the 8 KiB contribution limit"
			} else {
				path := filepath.ToSlash(filepath.Join("outputs", filepath.Clean(artifact.Path)))
				chunk, err := runner.ReadStageFile(ctx, runnerport.ReadStageFileRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: snapshot.WorkspaceID, TaskID: snapshot.TaskID}, WorkNodeID: worknode.ID, Scope: runnerport.StageFileArtifacts, Path: path, Offset: 0, Limit: int32(8 << 10)})
				if err != nil || !chunk.EOF || chunk.Digest != "" && chunk.Digest != artifact.SHA256 {
					captured.Error = boundedTaskMemoryError(errors.Join(err, errors.New("artifact content or digest is unavailable")))
				} else {
					captured.Content = append([]byte(nil), chunk.Content...)
				}
			}
			delivery.Artifacts = append(delivery.Artifacts, captured)
		}
	}
	if len(delivery.Artifacts) == 0 {
		return nil
	}
	return delivery
}

func boundedTaskMemoryError(err error) string {
	value := strings.TrimSpace(fmt.Sprint(err))
	runes := []rune(value)
	if len(runes) > 2000 {
		return string(runes[:2000])
	}
	return value
}
