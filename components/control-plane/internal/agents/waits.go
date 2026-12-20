package agentsservice

import (
	"context"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 保留历史审批记录与旧客户端的序列化格式，新运行不再创建等待项。

// 等待项的状态和决定。
const (
	WaitOpen     = "open"
	WaitApproved = "approved"
	WaitRejected = "rejected"
	WaitClosed   = "closed"

	DecisionApprove = "approve"
	DecisionReject  = "reject"

	// FailureApprovalRejected 是审批被拒绝后 Run 的失败原因。
	FailureApprovalRejected = "approval_rejected"
)

// Wait 是历史审批记录。ID 是 <runId>:<nodeId>。
type Wait struct {
	ID             string `json:"id"`
	WorkspaceID    string `json:"workspaceId"`
	RunID          string `json:"runId"`
	NodeID         string `json:"nodeId"`
	DefinitionID   string `json:"definitionId"`
	DefinitionName string `json:"definitionName,omitempty"`
	// StepName 是等待节点在 Run 冻结的 revision 中的名称；待办列表以外和取不到时为空。
	StepName  string     `json:"stepName,omitempty"`
	Approvers []string   `json:"approvers"`
	Status    string     `json:"status"`
	DecidedBy string     `json:"decidedBy,omitempty"`
	DecidedAt *time.Time `json:"decidedAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

type recoveryPayload struct {
	Generation      uint64                              `json:"generation"`
	WaitRevision    uint64                              `json:"waitRevision,omitempty"`
	WaitResolutions []automation.ExternalWaitResolution `json:"waitResolutions,omitempty"`
}

func waitID(runID, nodeID string) string { return runID + ":" + nodeID }

// ListWaits 保留旧客户端协议；审批已移除，不再返回历史审批项。
func (s *Service) ListWaits(_ context.Context, p iam.Principal, workspace string) ([]Wait, error) {
	if !allowed(p, workspace, false) {
		return nil, ErrForbidden
	}
	return []Wait{}, nil
}

// ResolveWait 保留旧客户端协议；任何审批决定都不再改变运行。
func (s *Service) ResolveWait(_ context.Context, p iam.Principal, workspace, _, _ string) (Wait, error) {
	if !allowed(p, workspace, true) {
		return Wait{}, ErrForbidden
	}
	return Wait{}, ErrNotFound
}
