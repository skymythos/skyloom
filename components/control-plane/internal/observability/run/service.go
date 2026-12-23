// Package observabilityrun owns the Workspace-level durable index for Agent
// execution observability. A Run deliberately outlives its source Task.
package observabilityrun

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
	"sort"
	"strings"
	"time"
)

const (
	DetailRetention = 7 * 24 * time.Hour
	IndexRetention  = 90 * 24 * time.Hour

	// AggregateSchemaVersion advances whenever the durable Run index changes
	// how a summary is projected from GreptimeDB. Older rows are refreshed once
	// instead of serving a permanently stale token total.
	AggregateSchemaVersion = 2
)

var ErrRunNotFound = errors.New("observability run not found")

// The workload kinds a Run can carry. WorkloadID is the execution container of
// that kind: the Flow Run for a Workflow, the Conversation for every
// conversational kind.
const (
	WorkloadKindWorkflow           = "workflow"
	WorkloadKindDevelopmentMachine = "development_machine"
	WorkloadKindAssistant          = "assistant"
	WorkloadKindServerlessAgentBot = "serverless_agent_bot"
	WorkloadKindManagedAgent       = "managed_agent"
)

type Availability string

const (
	AvailabilityAvailable Availability = "available"
	AvailabilityDegraded  Availability = "degraded"
	AvailabilityPartial   Availability = "partial"
	AvailabilityExpired   Availability = "expired"
	AvailabilityPurged    Availability = "purged"
)

// Run is the durable index row of one Agent execution. TaskID is the
// execution unit the Run was opened for — for a conversational workload that
// is the Turn ID — and WorkloadID is its container, for a conversational
// workload the Conversation ID. RuntimeID is also written for personal PDE
// Turns; the chat and Environment fields remain only on historical Agent Cowork
// rows (workload kind agent_cowork).
type Run struct {
	ExecutionGeneration uint64             `json:"executionGeneration,omitempty"`
	PendingFacts        []observation.Fact `json:"pendingFacts,omitempty"`
	RunID               string             `json:"runId"`
	WorkspaceID         string             `json:"workspaceId"`
	TaskID              string             `json:"taskId"`
	ProjectID           string             `json:"projectId,omitempty"`
	OwnerUserID         string             `json:"ownerUserId,omitempty"`
	RuntimeID           string             `json:"runtimeId,omitempty"`
	ChatProvider        string             `json:"chatProvider,omitempty"`
	ExternalChatID      string             `json:"externalChatId,omitempty"`
	EnvironmentID       string             `json:"environmentId,omitempty"`
	EnvironmentRev      uint64             `json:"environmentRevision,omitempty"`
	Title               string             `json:"title"`
	Repository          string             `json:"repository,omitempty"`
	FlowID              string             `json:"flowId,omitempty"`
	FlowVersion         string             `json:"flowVersion,omitempty"`
	WorkloadKind        string             `json:"workloadKind"`
	WorkloadID          string             `json:"workloadId,omitempty"`
	ProviderID          string             `json:"providerId,omitempty"`
	ModelID             string             `json:"modelId,omitempty"`
	Status              string             `json:"status"`
	Availability        Availability       `json:"availability"`
	TraceID             string             `json:"traceId,omitempty"`
	StartedAt           time.Time          `json:"startedAt"`
	EndedAt             *time.Time         `json:"endedAt,omitempty"`
	DeletedAt           *time.Time         `json:"deletedAt,omitempty"`
	DetailExpiresAt     time.Time          `json:"detailExpiresAt"`
	IndexExpiresAt      time.Time          `json:"indexExpiresAt"`
	DurationMillis      int64              `json:"durationMillis"`
	Turns               int                `json:"turns"`
	ToolCalls           int                `json:"toolCalls"`
	InputTokens         int64              `json:"inputTokens"`
	OutputTokens        int64              `json:"outputTokens"`
	UnclassifiedTokens  int64              `json:"unclassifiedTokens"`
	ReasoningTokens     int64              `json:"reasoningTokens"`
	CacheReadTokens     int64              `json:"cacheReadTokens"`
	CacheWriteTokens    int64              `json:"cacheWriteTokens"`
	AggregateVersion    int                `json:"aggregateVersion,omitempty"`
	EstimatedCostUSD    float64            `json:"estimatedCostUsd"`
	UsageKnown          bool               `json:"usageKnown"`
	CostKnown           bool               `json:"costKnown"`
	SourceEpoch         string             `json:"sourceEpoch,omitempty"`
	SourceRevision      uint64             `json:"sourceRevision,omitempty"`
	PurgedAt            *time.Time         `json:"purgedAt,omitempty"`
	PurgedByUserID      string             `json:"purgedByUserId,omitempty"`
}

type EnsureRequest struct {
	WorkspaceID, TaskID, ProjectID, OwnerUserID, Title, Repository, FlowID, FlowVersion, ProviderID, ModelID string
	WorkloadKind, WorkloadID                                                                                 string
	Status                                                                                                   string
	StartedAt                                                                                                time.Time
}

type TraceUpdate struct {
	TraceID string
	Partial bool
}

// UsageUpdate records incremental or terminal token, turn, duration, and trace progress for a Run.
type UsageUpdate struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	Turns            int
	DurationMillis   int64
	TraceID          string
}

type Repository interface {
	Upsert(context.Context, Run) (Run, error)
	Get(context.Context, string) (Run, error)
	GetByTask(context.Context, string) (Run, error)
	List(context.Context, string) ([]Run, error)
}

type Service struct {
	repository Repository
	now        func() time.Time
	Facts      observability.FactStore
}

func NewService(repository Repository, now func() time.Time) *Service {
	if now == nil {
		now = time.Now
	}
	return &Service{repository: repository, now: now}
}

func (s *Service) Ensure(ctx context.Context, request EnsureRequest) (Run, error) {
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.TaskID) == "" {
		return Run{}, errors.New("observability run workspace and task are required")
	}
	if existing, err := s.repository.GetByTask(ctx, request.TaskID); err == nil {
		if existing.WorkspaceID != request.WorkspaceID {
			return Run{}, ErrRunNotFound
		}
		changed := false
		if existing.ProjectID == "" && request.ProjectID != "" {
			existing.ProjectID = request.ProjectID
			changed = true
		}
		if existing.WorkloadKind == "" && request.WorkloadKind != "" {
			existing.WorkloadKind = request.WorkloadKind
			changed = true
		}
		if existing.WorkloadID == "" && request.WorkloadID != "" {
			existing.WorkloadID = request.WorkloadID
			changed = true
		}
		if changed {
			return s.repository.Upsert(ctx, existing)
		}
		return existing, nil
	} else if !errors.Is(err, ErrRunNotFound) {
		return Run{}, err
	}
	startedAt := s.now().UTC()
	if !request.StartedAt.IsZero() && request.StartedAt.Before(startedAt) {
		startedAt = request.StartedAt.UTC()
	}
	runID, err := randomRunID()
	if err != nil {
		return Run{}, err
	}
	status := strings.TrimSpace(request.Status)
	if status == "" {
		status = "running"
	}
	return s.repository.Upsert(ctx, Run{RunID: runID, WorkspaceID: request.WorkspaceID, TaskID: request.TaskID, ProjectID: request.ProjectID, OwnerUserID: request.OwnerUserID, Title: request.Title, Repository: request.Repository, FlowID: request.FlowID, FlowVersion: request.FlowVersion, WorkloadKind: request.WorkloadKind, WorkloadID: request.WorkloadID, ProviderID: request.ProviderID, ModelID: request.ModelID, Status: status, Availability: AvailabilityDegraded, StartedAt: startedAt, DetailExpiresAt: startedAt.Add(DetailRetention), IndexExpiresAt: startedAt.Add(IndexRetention)})
}

func (s *Service) MarkTaskDeleted(ctx context.Context, workspaceID, taskID string) error {
	run, err := s.repository.GetByTask(ctx, taskID)
	if errors.Is(err, ErrRunNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if run.WorkspaceID != workspaceID {
		return ErrRunNotFound
	}
	now := s.now().UTC()
	run.DeletedAt = &now
	run.Availability = AvailabilityPartial
	_, err = s.repository.Upsert(ctx, run)
	return err
}

// MarkTerminal durably closes a Run even when no trace payload was exported.
// It preserves existing availability and aggregates so creation/preflight
// failures remain honest degraded records while still participating in
// terminal success-rate denominators.
func (s *Service) MarkTerminal(ctx context.Context, workspaceID, taskID, status string, endedAt time.Time) (Run, error) {
	status = strings.TrimSpace(status)
	if status != "completed" && status != "failed" && status != "canceled" {
		return Run{}, errors.New("observability run terminal status is invalid")
	}
	run, err := s.repository.GetByTask(ctx, taskID)
	if err != nil || run.WorkspaceID != workspaceID {
		return Run{}, ErrRunNotFound
	}
	if run.EndedAt != nil && (run.Status == "completed" || run.Status == "failed" || run.Status == "canceled") {
		return s.present(run), nil
	}
	if endedAt.IsZero() {
		endedAt = s.now().UTC()
	} else {
		endedAt = endedAt.UTC()
	}
	if endedAt.Before(run.StartedAt) {
		endedAt = run.StartedAt
	}
	run.Status = status
	run.EndedAt = &endedAt
	run.DurationMillis = endedAt.Sub(run.StartedAt).Milliseconds()
	run.DetailExpiresAt = endedAt.Add(DetailRetention)
	run.IndexExpiresAt = endedAt.Add(IndexRetention)
	return s.repository.Upsert(ctx, run)
}

func (s *Service) UpdateTrace(ctx context.Context, workspaceID, runID string, update TraceUpdate) (Run, error) {
	run, err := s.repository.Get(ctx, runID)
	if err != nil {
		return Run{}, err
	}
	if run.WorkspaceID != workspaceID {
		return Run{}, ErrRunNotFound
	}
	run.TraceID = update.TraceID
	if run.DeletedAt == nil {
		run.Availability = AvailabilityAvailable
	}
	if update.Partial {
		run.Availability = AvailabilityPartial
	}

	if _, err := s.repository.Upsert(ctx, run); err != nil {
		return Run{}, err
	}
	return s.Get(ctx, workspaceID, runID)
}

// RecordUsage persists incremental or final model token, turn, and duration metrics for a Run.
func (s *Service) RecordUsage(ctx context.Context, workspaceID, taskID string, update UsageUpdate) (Run, error) {
	run, err := s.repository.GetByTask(ctx, taskID)
	if err != nil || run.WorkspaceID != workspaceID {
		return Run{}, ErrRunNotFound
	}
	applyUsageUpdate(&run, update)
	return s.repository.Upsert(ctx, run)
}

func applyUsageUpdate(run *Run, update UsageUpdate) {
	run.InputTokens = max(run.InputTokens, max(update.InputTokens, 0))
	run.OutputTokens = max(run.OutputTokens, max(update.OutputTokens, 0))
	run.CacheReadTokens = max(run.CacheReadTokens, max(update.CacheReadTokens, 0))
	run.CacheWriteTokens = max(run.CacheWriteTokens, max(update.CacheWriteTokens, 0))
	run.Turns = max(run.Turns, max(update.Turns, 0))
	if update.DurationMillis > 0 {
		run.DurationMillis = max(run.DurationMillis, update.DurationMillis)
	}
	run.UsageKnown = run.UsageKnown || hasRecordedTokens(run)
	traceID := strings.TrimSpace(update.TraceID)
	if traceID == "" {
		return
	}
	run.TraceID = traceID
	if run.DeletedAt == nil && run.Availability == AvailabilityDegraded {
		run.Availability = AvailabilityPartial
	}
}

func hasRecordedTokens(run *Run) bool {
	return run.InputTokens > 0 || run.OutputTokens > 0 || run.CacheReadTokens > 0 || run.CacheWriteTokens > 0
}

func (s *Service) Get(ctx context.Context, workspaceID, runID string) (Run, error) {
	run, err := s.repository.Get(ctx, runID)
	if err != nil || run.WorkspaceID != workspaceID {
		return Run{}, ErrRunNotFound
	}
	values := []Run{run}
	if err := s.hydrateFacts(ctx, workspaceID, values); err != nil {
		return Run{}, err
	}
	return s.present(values[0]), nil
}

func (s *Service) GetByTask(ctx context.Context, workspaceID, taskID string) (Run, error) {
	run, err := s.repository.GetByTask(ctx, taskID)
	if err != nil || run.WorkspaceID != workspaceID {
		return Run{}, ErrRunNotFound
	}
	values := []Run{run}
	if err := s.hydrateFacts(ctx, workspaceID, values); err != nil {
		return Run{}, err
	}
	return s.present(values[0]), nil
}

func (s *Service) List(ctx context.Context, workspaceID string) ([]Run, error) {
	values, err := s.repository.List(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	now := s.now().UTC()
	result := make([]Run, 0, len(values))
	for _, run := range values {
		if now.Before(run.IndexExpiresAt) || run.PurgedAt != nil {
			result = append(result, s.present(run))
		}
	}
	if err := s.hydrateFacts(ctx, workspaceID, result); err != nil {
		return nil, err
	}
	sort.SliceStable(result, func(i, j int) bool { return result[i].StartedAt.After(result[j].StartedAt) })
	return result, nil
}

func (s *Service) Purge(ctx context.Context, workspaceID, runID, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return errors.New("observability purge actor is required")
	}
	run, err := s.Get(ctx, workspaceID, runID)
	if err != nil {
		return err
	}
	now := s.now().UTC()
	run.PurgedAt, run.PurgedByUserID, run.Availability = &now, userID, AvailabilityPurged
	_, err = s.repository.Upsert(ctx, run)
	return err
}

func (s *Service) present(run Run) Run {
	run.PendingFacts = nil
	if run.PurgedAt != nil {
		run.Availability = AvailabilityPurged
		return run
	}
	if !s.now().UTC().Before(run.DetailExpiresAt) {
		run.Availability = AvailabilityExpired
	}
	return run
}

func randomRunID() (string, error) {
	value := make([]byte, 16)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return "run-" + hex.EncodeToString(value), nil
}

var (
	PreserveSourceFields       = preserveSourceFields
	PreserveExecutionLifecycle = preserveExecutionLifecycle
	ApplySource                = applySource
	FactIdentity               = factIdentity
)
