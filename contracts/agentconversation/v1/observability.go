package agentconversationv1

import (
	"crypto/sha256"
	"encoding/hex"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"time"
)

const OperationObservabilityPending = "observability.pending"
const OperationObservabilityAck = "observability.ack"
const OperationObservabilityBinding = "observability.binding"

// ObservabilitySnapshot 是单轮执行的元数据投影；UsageKnown/CostKnown 区分未知与有效零值。
// 同一 SourceEpoch、TurnID 下 Revision 递增，消费者应按版本覆盖旧投影。
type ObservabilitySnapshot struct {
	Facts            []observation.Fact `json:"facts,omitempty"`
	SchemaVersion    int                `json:"schemaVersion"`
	SourceEpoch      string             `json:"sourceEpoch"`
	Revision         uint64             `json:"revision"`
	WorkspaceID      string             `json:"workspaceId"`
	ConversationID   string             `json:"conversationId"`
	TurnID           string             `json:"turnId"`
	RunID            string             `json:"runId"`
	RuntimeID        string             `json:"runtimeId"`
	ProviderID       string             `json:"providerId"`
	ModelID          string             `json:"modelId"`
	Status           string             `json:"status"`
	SourceDeleted    bool               `json:"sourceDeleted"`
	CreatedAt        time.Time          `json:"createdAt"`
	StartedAt        time.Time          `json:"startedAt"`
	EndedAt          *time.Time         `json:"endedAt"`
	InputTokens      int64              `json:"inputTokens"`
	OutputTokens     int64              `json:"outputTokens"`
	ReasoningTokens  int64              `json:"reasoningTokens"`
	CacheReadTokens  int64              `json:"cacheReadTokens"`
	CacheWriteTokens int64              `json:"cacheWriteTokens"`
	ToolCalls        int                `json:"toolCalls"`
	UsageKnown       bool               `json:"usageKnown"`
	EstimatedCostUSD float64            `json:"estimatedCostUsd"`
	CostKnown        bool               `json:"costKnown"`
}

// ObservabilityBinding 是控制面确认本地 owner 与会话归属所需的最小元数据。
// 已软删会话仍返回 Deleted=true，供摘要索引收敛；它不开放正文。
type ObservabilityBinding struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	UserID         string `json:"userId"`
	Type           string `json:"type"`
	Deleted        bool   `json:"deleted"`
}

// ObservabilityAck 确认同一来源版本；旧 Revision 的确认不能吞掉新变化。
type ObservabilityAck struct {
	SourceEpoch string `json:"sourceEpoch"`
	Revision    uint64 `json:"revision"`
}

// ObservabilityRunID 根据 workspace 和 turn 生成稳定运行标识，避免同名 Turn 跨工作区冲突。
func ObservabilityRunID(workspace, turn string) string {
	sum := sha256.Sum256([]byte("fusion.observability.run.v1\x00" + workspace + "\x00" + turn))
	return "run-" + hex.EncodeToString(sum[:16])
}
