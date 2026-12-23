package taskcontract

import (
	"strings"

	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
)

const (
	ExecutionSandboxPool  = "sandbox_pool"
	ExecutionLocalMachine = "local_machine"
)

// ExecutionTarget 固定一次任务的执行位置；机器身份只定位目标，不能替代用户和 Workspace 授权。
// 空值沿用池执行；local_machine 必须有机器 ID，重试不得自动更换目标。
type ExecutionTarget struct {
	Kind      string `json:"kind,omitempty"`
	MachineID string `json:"machineId,omitempty"`
}

func (t ExecutionTarget) IsLocal() bool { return t.Kind == ExecutionLocalMachine }

// Validate 拒绝互斥字段和未知目标。例如空值合法；池附带 machineId 返回非法意图。
func (t ExecutionTarget) Validate() error {
	switch t.Kind {
	case "", ExecutionSandboxPool:
		if t.MachineID == "" {
			return nil
		}
	case ExecutionLocalMachine:
		if len(t.MachineID) > 0 && len(t.MachineID) <= 128 && strings.TrimSpace(t.MachineID) == t.MachineID && !strings.ContainsAny(t.MachineID, "/\\\x00\r\n\t") {
			return nil
		}
	}
	return executioncore.ErrInvalidIntent
}
