package observabilityrun

import (
	"context"
	"errors"
	"math"
	"strings"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var ErrSourceConflict = errors.New("observability source identity or epoch conflict")
var ErrInvalidSource = errors.New("invalid observability source snapshot")

type sourceRepository interface {
	ApplySourceSnapshot(context.Context, Run) (Run, error)
}

// ApplySourceSnapshot 将可信 owner 的 PDE Turn 快照按 epoch/revision 原子投影。
// 同一 epoch 的旧 revision 和重放不改行；不同 epoch 或 owner/workspace/turn 绑定拒绝。
// 例如 revision=2 已入库后 revision=1 到达，返回 revision=2 的行而不回退。
func (s *Service) ApplySourceSnapshot(ctx context.Context, owner string, source api.ObservabilitySnapshot) (Run, error) {
	if owner == "" || !validSource(source) {
		return Run{}, ErrInvalidSource
	}
	writer, ok := s.repository.(sourceRepository)
	if !ok {
		return Run{}, errors.New("observability source repository unavailable")
	}
	run := sourceRun(owner, source)
	if source.SourceDeleted {
		observed := s.now().UTC()
		run.DeletedAt = &observed
	}
	stored, err := writer.ApplySourceSnapshot(ctx, run)
	if err != nil {
		return Run{}, err
	}
	if source.Revision < stored.SourceRevision {
		return stored, nil
	}
	if s.Facts != nil {
		facts := source.Facts
		if len(facts) == 0 {
			facts = legacyFacts(run)
		}
		if err := s.WriteFacts(ctx, source.WorkspaceID, source.TurnID, facts); err != nil {
			return Run{}, err
		}
	}
	return stored, nil
}

func validSource(v api.ObservabilitySnapshot) bool {
	return validSourceIdentity(v) && validSourceUsage(v) && validSourceTiming(v)
}

func validSourceIdentity(v api.ObservabilitySnapshot) bool {
	return v.SchemaVersion == 1 && v.SourceEpoch != "" && v.Revision != 0 && v.WorkspaceID != "" &&
		v.ConversationID != "" && v.TurnID != "" && v.RunID == api.ObservabilityRunID(v.WorkspaceID, v.TurnID)
}

func validSourceUsage(v api.ObservabilitySnapshot) bool {
	return v.InputTokens >= 0 && v.OutputTokens >= 0 && v.ReasoningTokens >= 0 && v.CacheReadTokens >= 0 &&
		v.CacheWriteTokens >= 0 && v.ToolCalls >= 0 && !math.IsNaN(v.EstimatedCostUSD) && !math.IsInf(v.EstimatedCostUSD, 0) && v.EstimatedCostUSD >= 0
}

func validSourceTiming(v api.ObservabilitySnapshot) bool {
	if !validSourceChronology(v) {
		return false
	}
	switch v.Status {
	case "queued", "running":
		return v.EndedAt == nil
	case "succeeded", "failed":
		return v.EndedAt != nil
	case "canceled":
		return true // 取消已提交、原生进程尚未退出时允许等待 StoppedAt。
	default:
		return false
	}
}

func validSourceChronology(v api.ObservabilitySnapshot) bool {
	if v.CreatedAt.IsZero() {
		return false
	}
	if !v.StartedAt.IsZero() && v.StartedAt.Before(v.CreatedAt) {
		return false
	}
	if v.EndedAt == nil {
		return true
	}
	started := v.CreatedAt
	if !v.StartedAt.IsZero() {
		started = v.StartedAt
	}
	return !v.EndedAt.Before(started)
}

func sourceRun(owner string, v api.ObservabilitySnapshot) Run {
	started := v.StartedAt.UTC()
	if started.IsZero() {
		started = v.CreatedAt.UTC()
	}
	status := strings.TrimSpace(v.Status)
	if status == "succeeded" {
		status = "completed"
	}
	run := Run{RunID: v.RunID, WorkspaceID: v.WorkspaceID, TaskID: v.TurnID, OwnerUserID: owner, Title: "开发会话",
		RuntimeID: v.RuntimeID, WorkloadKind: WorkloadKindDevelopmentMachine, WorkloadID: v.ConversationID,
		ProviderID: v.ProviderID, ModelID: v.ModelID, Status: status, Availability: AvailabilityDegraded,
		StartedAt: started, DetailExpiresAt: started.Add(DetailRetention), IndexExpiresAt: started.Add(IndexRetention),
		Turns: 1, ToolCalls: v.ToolCalls, InputTokens: v.InputTokens, OutputTokens: v.OutputTokens,
		ReasoningTokens: v.ReasoningTokens, CacheReadTokens: v.CacheReadTokens, CacheWriteTokens: v.CacheWriteTokens,
		UsageKnown: v.UsageKnown, EstimatedCostUSD: v.EstimatedCostUSD, CostKnown: v.CostKnown,
		SourceEpoch: v.SourceEpoch, SourceRevision: v.Revision}
	if v.EndedAt != nil {
		ended := v.EndedAt.UTC()
		run.EndedAt = &ended
		run.DurationMillis = ended.Sub(started).Milliseconds()
		run.DetailExpiresAt, run.IndexExpiresAt = ended.Add(DetailRetention), ended.Add(IndexRetention)
	}
	return run
}

func sourceIdentityMatches(current, incoming Run) bool {
	return current.RunID == incoming.RunID && current.TaskID == incoming.TaskID && current.WorkspaceID == incoming.WorkspaceID &&
		current.OwnerUserID == incoming.OwnerUserID && current.WorkloadKind == incoming.WorkloadKind &&
		current.WorkloadID == incoming.WorkloadID && current.SourceEpoch == incoming.SourceEpoch
}

// mergeSourceFields 仅覆盖来源拥有的字段；已确认的详情、删除与清除标记沿用当前行。
func mergeSourceFields(current, incoming Run) Run {
	if current.DeletedAt == nil && incoming.DeletedAt != nil {
		current.DeletedAt = incoming.DeletedAt
	}
	current.SourceRevision = incoming.SourceRevision
	current.RuntimeID, current.ProviderID, current.ModelID = incoming.RuntimeID, incoming.ProviderID, incoming.ModelID
	current.Status, current.StartedAt, current.EndedAt = incoming.Status, incoming.StartedAt, incoming.EndedAt
	current.DurationMillis, current.Turns, current.ToolCalls = incoming.DurationMillis, incoming.Turns, incoming.ToolCalls
	current.InputTokens, current.OutputTokens = incoming.InputTokens, incoming.OutputTokens
	current.ReasoningTokens, current.CacheReadTokens, current.CacheWriteTokens = incoming.ReasoningTokens, incoming.CacheReadTokens, incoming.CacheWriteTokens
	current.UsageKnown, current.CostKnown, current.EstimatedCostUSD = incoming.UsageKnown, incoming.CostKnown, incoming.EstimatedCostUSD
	current.DetailExpiresAt, current.IndexExpiresAt = incoming.DetailExpiresAt, incoming.IndexExpiresAt
	return current
}

func applySource(current, incoming Run) (Run, error) {
	if !sourceIdentityMatches(current, incoming) {
		return Run{}, ErrSourceConflict
	}
	if incoming.SourceRevision <= current.SourceRevision || current.EndedAt != nil && incoming.EndedAt == nil {
		return current, nil
	}
	return mergeSourceFields(current, incoming), nil
}

// preserveSourceFields 防止旧的 GET 刷新或其他整行 Upsert 覆盖已经提交的来源版本。
func preserveSourceFields(current, incoming Run) Run {
	incoming.PendingFacts = current.PendingFacts
	if incoming.TraceID == "" {
		incoming.TraceID = current.TraceID
	}
	if incoming.AggregateVersion < current.AggregateVersion {
		incoming.AggregateVersion = current.AggregateVersion
	}
	if current.SourceRevision > 0 {
		incoming.WorkspaceID, incoming.TaskID, incoming.OwnerUserID = current.WorkspaceID, current.TaskID, current.OwnerUserID
		incoming.WorkloadKind, incoming.WorkloadID, incoming.SourceEpoch = current.WorkloadKind, current.WorkloadID, current.SourceEpoch
		incoming = mergeSourceFields(incoming, current)
	}
	if current.PurgedAt != nil {
		incoming.PurgedAt, incoming.PurgedByUserID, incoming.Availability = current.PurgedAt, current.PurgedByUserID, AvailabilityPurged
	} else if current.Availability == AvailabilityAvailable && incoming.Availability != AvailabilityPurged {
		incoming.Availability = AvailabilityAvailable
	}
	if current.DeletedAt != nil {
		incoming.DeletedAt = current.DeletedAt
	}
	return incoming
}
