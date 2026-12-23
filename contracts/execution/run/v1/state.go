// Package executionrun 定义 Runner 的持久运行身份与恢复证据，不包含产品用例或凭据。
package executionrun

import (
	"encoding/json"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"sort"
	"time"
)

// Fence 分离执行谱系、环境代次和当前写入者；任一旧值都不能提交新事件。
type Fence struct {
	RunID               string `json:"runId"`
	ExecutionGeneration uint64 `json:"executionGeneration"`
	RuntimeGeneration   uint64 `json:"runtimeGeneration"`
	WriterEpoch         uint64 `json:"writerEpoch"`
}

// Attempt 是不可复用的调用身份。started 之后缺少终态只能标记 unknown，不能推断安全重放。
type Attempt struct {
	RunID      string          `json:"runId"`
	ID         string          `json:"id"`
	NodeID     string          `json:"nodeId"`
	Number     int             `json:"number"`
	Generation uint64          `json:"generation"`
	Superseded bool            `json:"superseded,omitempty"`
	Status     string          `json:"status"`
	Model      string          `json:"model,omitempty"`
	Output     json.RawMessage `json:"output,omitempty"`
	Error      string          `json:"error,omitempty"`
	StartedAt  time.Time       `json:"startedAt,omitempty"`
	FinishedAt time.Time       `json:"finishedAt,omitempty"`
}

// Run 是共同事务权威；Projection 是与journal同事务提交的产品读模型，禁止含临时凭据。
type Run struct {
	Observations []observation.Fact `json:"observations,omitempty"`
	Fence
	WorkspaceID        string                     `json:"workspaceId"`
	Kind               string                     `json:"kind"`
	PlanDigest         string                     `json:"planDigest"`
	Status             string                     `json:"status"`
	Sequence           uint64                     `json:"sequence"`
	Attempts           []Attempt                  `json:"attempts,omitempty"`
	Projection         json.RawMessage            `json:"projection"`
	Commands           map[string]uint64          `json:"commands,omitempty"`
	CommandProjections map[string]json.RawMessage `json:"commandProjections,omitempty"`
}

type Event struct {
	Sequence  uint64    `json:"sequence"`
	Fence     Fence     `json:"fence"`
	Type      string    `json:"type"`
	AttemptID string    `json:"attemptId,omitempty"`
	At        time.Time `json:"at"`
}

type Recovery struct {
	CanResume       bool     `json:"canResume"`
	Reason          string   `json:"reason,omitempty"`
	UnknownAttempts []string `json:"unknownAttempts,omitempty"`
}

// RecoveryFor 只允许复用成功节点与从未调用的节点；未知/失败/已取消的调用不承诺副作用可重放。
func RecoveryFor(run Run) Recovery {
	result := Recovery{CanResume: run.Status != "running" && run.Status != "canceling" && run.Status != "succeeded"}
	latest := map[string]Attempt{}
	for _, attempt := range run.Attempts {
		if prior, ok := latest[attempt.NodeID]; !ok || prior.Number < attempt.Number {
			latest[attempt.NodeID] = attempt
		}
	}
	for _, attempt := range latest {
		switch attempt.Status {
		case "running", "unknown":
			result.UnknownAttempts = append(result.UnknownAttempts, attempt.ID)
			result.CanResume = false
			result.Reason = "attempt outcome is unknown; automatic replay is disabled"
		case "failed", "canceled":
			result.CanResume = false
			if result.Reason == "" {
				result.Reason = "an executed attempt requires an explicit new run"
			}
		}
	}
	if !result.CanResume && result.Reason == "" {
		result.Reason = "run is active or already succeeded"
	}
	sort.Strings(result.UnknownAttempts)
	return result
}
