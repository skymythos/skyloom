package agentsservice

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// 结果投递状态。pending 包含等待入队及重试；failed 不再重试；skipped 表示成功后明确静默。
const (
	DeliveryPending = "pending"
	DeliverySent    = "sent"
	DeliveryFailed  = "failed"
	DeliverySkipped = "skipped"
)

// deliveryTargetUnavailable 是结果去向不再是本工作区已启用的群或私聊绑定时的失败原因。
const deliveryTargetUnavailable = "deliverTo is not an enabled group binding of the workspace"

// deliveryUserUnavailable 是结果去向不再是本工作区已知成员时的失败原因。
const deliveryUserUnavailable = "deliverTo is not a known user in the workspace"

// RunDelivery 是一个终态 Run 的 IM 投递状态，由 IM 发件箱投影而来。
type RunDelivery struct {
	Status    string    `json:"status"`
	Attempts  int       `json:"attempts"`
	LastError string    `json:"lastError,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// RunDeliveries 读取一个 Run 的群消息发件箱状态。还没有入队时 found 为 false。端口不
// 使用 conversation 的类型，原因同 GroupChats。
type RunDeliveries interface {
	FlowDelivery(ctx context.Context, workspaceID, runID string) (delivery RunDelivery, found bool, err error)
}

// RunDetail 是 run-get 的返回值：Run 加上只读的投递投影。
type RunDetail struct {
	automation.Run
	Delivery *RunDelivery `json:"delivery,omitempty"`
}

// GetRunDetail 读取一个 Run 并附上 IM 投递状态。没有 deliverTo 或还没到终态的 Run
// 不带 delivery。
func (s *Service) GetRunDetail(ctx context.Context, p iam.Principal, workspace, id string) (RunDetail, error) {
	run, err := s.GetRun(ctx, p, workspace, id)
	if err != nil {
		return RunDetail{}, err
	}
	delivery, err := s.runDelivery(ctx, run)
	if err != nil {
		return RunDetail{}, err
	}
	return RunDetail{Run: run, Delivery: delivery}, nil
}

// runDelivery 先判断明确静默，其余以发件箱行为准；无行时区分等待入队和去向失效。
func (s *Service) runDelivery(ctx context.Context, run automation.Run) (*RunDelivery, error) {
	if (run.DeliverTo == nil && run.Origin == nil) || !terminalRunStatus(run.Status) {
		return nil, nil
	}
	if run.NotificationSuppressed() {
		return &RunDelivery{Status: DeliverySkipped, UpdatedAt: run.UpdatedAt}, nil
	}
	if s.Deliveries != nil {
		delivery, found, err := s.Deliveries.FlowDelivery(ctx, run.WorkspaceID, run.ID)
		if source, ok := s.Deliveries.(interface {
			FlowDeliveryAtGeneration(context.Context, string, string, uint64) (RunDelivery, bool, error)
		}); ok && (run.Origin != nil || run.DeliverTo != nil && run.DeliverTo.PlatformBotID != "") {
			delivery, found, err = source.FlowDeliveryAtGeneration(ctx, run.WorkspaceID, run.ID, runGeneration(run))
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
		}
		if found {
			return &delivery, nil
		}
	}
	unqueued := RunDelivery{Status: DeliveryPending, UpdatedAt: run.UpdatedAt}
	if run.Origin != nil {
		return &unqueued, nil
	}
	enabled, err := s.targetEnabled(ctx, run)
	if err != nil {
		return nil, err
	}
	if !enabled {
		unqueued.Status, unqueued.LastError = DeliveryFailed, deliveryUnavailable(run.DeliverTo)
	}
	return &unqueued, nil
}

func deliveryUnavailable(target *automation.DeliverTarget) string {
	if target != nil && target.ExternalUserID != "" && target.ExternalChatID == "" {
		return deliveryUserUnavailable
	}
	return deliveryTargetUnavailable
}

// targetEnabled 报告 Run 冻结的去向当前是否仍可投递。
func (s *Service) targetEnabled(ctx context.Context, run automation.Run) (bool, error) {
	if run.DeliverTo != nil && run.DeliverTo.PlatformBotID != "" {
		err := s.validatePlatformDelivery(ctx, run.WorkspaceID, *run.DeliverTo)
		if errors.Is(err, ErrForbidden) || errors.Is(err, ErrInvalid) {
			return false, nil
		}
		return err == nil, err
	}
	if s.GroupChats == nil {
		return false, nil
	}
	kind, id, ok := deliverKind(run.DeliverTo)
	if !ok {
		return false, nil
	}
	known, err := s.knownDeliverIDs(ctx, run.WorkspaceID, kind)
	if err != nil {
		return false, err
	}
	return slices.Contains(known, id), nil
}
