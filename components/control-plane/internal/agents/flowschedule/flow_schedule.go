package flowschedule

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
)

// FlowTargetPrefix 是定时编排的目标 ID 前缀，也是它的 CronJob 名称前缀。
const FlowTargetPrefix = "fusion-flow-"

// FlowSchedules 列出需要 CronJob 的编排：已发布、触发方式为 schedule、未删除。
type FlowSchedules interface {
	ListFlowSchedules(ctx context.Context) ([]agentsservice.FlowSchedule, error)
}

// flowState 是已应用到集群的定时编排状态。
type flowState struct {
	generation uint64
	suspend    bool
}

// FlowTargetID 返回定时编排的目标 ID。定义 ID 只在工作区内唯一，所以散列的输入包括工作区。
func FlowTargetID(workspaceID, definitionID string) string {
	sum := sha256.Sum256([]byte(workspaceID + "\x00" + definitionID))
	return FlowTargetPrefix + hex.EncodeToString(sum[:])[:16]
}

// FlowTarget 把定时编排转换成渲染目标。代次是最新发布的版本号；暂停的编排暂停 CronJob。
func FlowTarget(schedule agentsservice.FlowSchedule) RenderTarget {
	timezone := schedule.Timezone
	if timezone == "" {
		timezone = "UTC"
	}
	return RenderTarget{ID: FlowTargetID(schedule.WorkspaceID, schedule.DefinitionID), WorkspaceID: schedule.WorkspaceID,
		Schedule: schedule.Cron, Timezone: timezone, Generation: schedule.Revision, Suspend: schedule.Paused,
		IngressPath: agentsservice.FlowScheduleIngressPath(schedule.WorkspaceID, schedule.DefinitionID),
		Data:        map[string]any{"workspaceId": schedule.WorkspaceID, "definitionId": schedule.DefinitionID}}
}

// ReconcileFlows 把每个定时编排应用到集群。本进程已应用相同代次和暂停状态的编排被跳过。
// 名称不带代次，改版时原地更新同名对象。一个编排失败不阻止其它编排，
// 返回值合并全部失败。
func (r *Reconciler) ReconcileFlows(ctx context.Context) error {
	schedules, err := r.flows.ListFlowSchedules(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, schedule := range schedules {
		target := FlowTarget(schedule)
		state := flowState{generation: target.Generation, suspend: target.Suspend}
		if r.flowSettled(target.ID, state) {
			continue
		}
		if err = r.applyFlow(ctx, schedule, target); err != nil {
			failures = append(failures, err)
			continue
		}
		r.mu.Lock()
		r.flowApplied[target.ID] = state
		r.mu.Unlock()
	}
	return errors.Join(failures...)
}

func (r *Reconciler) flowSettled(id string, state flowState) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	applied, ok := r.flowApplied[id]
	return ok && applied == state
}

func (r *Reconciler) applyFlow(ctx context.Context, schedule agentsservice.FlowSchedule, target RenderTarget) error {
	secret, err := agentsservice.FlowScheduleSecret(r.rootSecret, schedule.WorkspaceID, schedule.DefinitionID)
	if err != nil {
		r.logFailure(target.ID, err)
		return err
	}
	return r.applyTarget(ctx, target, secret)
}

// liveIDs 返回仍需要 CronJob 的定时编排的目标 ID。不以 FlowTargetPrefix 开头的 ID 属于已退役的
// 助手例行任务，永远不在结果中，所以 Collect 删除它们的对象。
func (r *Reconciler) liveIDs(ctx context.Context) (map[string]bool, error) {
	schedules, err := r.flows.ListFlowSchedules(ctx)
	if err != nil {
		return nil, err
	}
	live := map[string]bool{}
	for _, schedule := range schedules {
		live[FlowTargetID(schedule.WorkspaceID, schedule.DefinitionID)] = true
	}
	return live, nil
}
