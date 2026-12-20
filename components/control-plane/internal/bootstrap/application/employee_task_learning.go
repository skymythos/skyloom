package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

// taskHistoricalSources 枚举本人创建的独立 Task 持久 WorkNode Attempt。
// 同一 Task 的失败重试可产生不同证据，但 WorkID 始终是 TaskID，不能累计成多个独立工作。
func (a employeeLearningSources) taskHistoricalSources(ctx context.Context, p iam.Principal, root, workspace, project string) ([]employeelearning.AssignedSource, error) {
	if a.tasks == nil || a.employees == nil || root == "" || p.IsService() || p.Status != iam.UserActive || !p.CanAccessWorkspace(workspace) {
		return nil, employee.ErrUnavailable
	}
	rootEmployee, err := a.employees.EnsureRoot(ctx, p)
	if err != nil {
		return nil, err
	}
	if rootEmployee.EmployeeID != root || rootEmployee.OwnerUserID != p.SubjectID {
		return nil, employee.ErrForbidden
	}
	out := []employeelearning.AssignedSource{}
	catalog, ok := a.tasks.(interface {
		HistoricalLearningSnapshots(context.Context, string) ([]taskcontract.Snapshot, error)
	})
	if !ok {
		return nil, employee.ErrUnavailable
	}
	listedTasks, err := catalog.HistoricalLearningSnapshots(ctx, workspace)
	if err != nil {
		return nil, err
	}
	for _, listed := range listedTasks {
		if listed.CreatedByUserID != p.SubjectID || listed.WorkspaceID != workspace || listed.TaskID == "" || project != "" && listed.ProjectID != project {
			continue
		}
		// 每条重读权威记录；终态使用冻结 generation，避免归档/重跑后的 live 路由覆盖旧证据。
		var current taskcontract.Snapshot
		var err error
		if frozen, ok := a.tasks.(interface {
			LearningSnapshot(context.Context, string, string, int) (taskcontract.Snapshot, error)
		}); ok && listed.ExecutionGeneration > 0 && (listed.Status == taskcontract.TaskCompleted || listed.Status == taskcontract.TaskFailed || listed.Status == taskcontract.TaskCanceled) {
			current, err = frozen.LearningSnapshot(ctx, workspace, listed.TaskID, listed.ExecutionGeneration)
		} else {
			current, err = a.tasks.Snapshot(ctx, workspace, listed.TaskID)
		}
		if err != nil {
			return nil, err
		}
		if current.CreatedByUserID != p.SubjectID || current.WorkspaceID != workspace || current.TaskID != listed.TaskID || current.ProjectID != listed.ProjectID {
			return nil, employee.ErrForbidden
		}
		out = append(out, assignedTaskAttempts(root, current)...)
	}
	return out, nil
}

func assignedTaskAttempts(root string, task taskcontract.Snapshot) []employeelearning.AssignedSource {
	out := []employeelearning.AssignedSource{}
	for _, stage := range task.WorkNodes {
		if stage.ID == "" {
			continue
		}
		for _, attempt := range stage.Attempts {
			if taskAttemptOutcome(attempt.Status) != "" && attempt.Attempt > 0 && attempt.Generation > 0 {
				out = append(out, assignedTaskAttempt(root, task, stage.ID, attempt.Attempt, attempt.Generation))
			}
		}
		if taskAttemptOutcome(stage.Status) != "" && stage.Attempt > 0 && stage.Generation > 0 {
			already := false
			for _, attempt := range stage.Attempts {
				if attempt.Attempt == stage.Attempt && attempt.Generation == stage.Generation {
					already = true
					break
				}
			}
			if !already {
				out = append(out, assignedTaskAttempt(root, task, stage.ID, stage.Attempt, stage.Generation))
			}
		}
	}
	return out
}

func assignedTaskAttempt(root string, task taskcontract.Snapshot, workNode string, attempt, generation int) employeelearning.AssignedSource {
	ref := employeelearning.Source{
		TaskID: task.TaskID, WorkNodeID: workNode, Attempt: attempt, Generation: generation, TaskSnapshotGeneration: task.ExecutionGeneration,
		WorkspaceID: task.WorkspaceID, ProjectID: task.ProjectID,
		ConversationID: "task:" + task.TaskID,
		TurnID:         fmt.Sprintf("worknode:%s:terminal:%010d:g:%010d:a:%010d", workNode, task.ExecutionGeneration, generation, attempt),
	}
	for _, stage := range task.WorkNodes {
		if stage.ID == workNode && stage.Agent.EmployeeID != "" {
			return employeelearning.AssignedSource{EmployeeID: stage.Agent.EmployeeID, Source: ref}
		}
	}
	return employeelearning.AssignedSource{EmployeeID: root, Source: ref}
}

func taskAttemptOutcome(status taskcontract.StageStatus) string {
	switch status {
	case taskcontract.StageCompleted:
		return "success"
	case taskcontract.StageFailed:
		return "failure"
	default:
		return ""
	}
}

// resolveTaskSource 只接受从当前 Task Snapshot 可重建的精确 attempt 引用。
// 旧失败证据读取旧 attempt 字段，后来的成功不能反写其 outcome；源正文不依赖页面消息。
func (a employeeLearningSources) resolveTaskSource(ctx context.Context, p iam.Principal, s employeelearning.Source) (employeelearning.ResolvedSource, error) {
	if a.tasks == nil || a.employees == nil {
		return employeelearning.ResolvedSource{}, employee.ErrUnavailable
	}
	if p.SubjectID == "" || p.IsService() || p.Status != iam.UserActive || !p.CanAccessWorkspace(s.WorkspaceID) || s.AudienceKind != "" || s.AudienceID != "" || s.DelegationID != "" || s.TaskID == "" || s.WorkNodeID == "" || s.Attempt < 1 || s.Generation < 1 || s.TaskSnapshotGeneration < 1 {
		return employeelearning.ResolvedSource{}, employee.ErrForbidden
	}
	root, err := a.employees.EnsureRoot(ctx, p)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	var current taskcontract.Snapshot
	if frozen, ok := a.tasks.(interface {
		LearningSnapshot(context.Context, string, string, int) (taskcontract.Snapshot, error)
	}); ok {
		current, err = frozen.LearningSnapshot(ctx, s.WorkspaceID, s.TaskID, s.TaskSnapshotGeneration)
	} else {
		current, err = a.tasks.Snapshot(ctx, s.WorkspaceID, s.TaskID)
	}
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	if current.TaskID != s.TaskID || current.WorkspaceID != s.WorkspaceID || current.ProjectID != s.ProjectID || current.CreatedByUserID != p.SubjectID || root.OwnerUserID != p.SubjectID || s != assignedTaskAttempt(root.EmployeeID, current, s.WorkNodeID, s.Attempt, s.Generation).Source {
		return employeelearning.ResolvedSource{}, employee.ErrForbidden
	}
	for _, stage := range current.WorkNodes {
		if stage.ID != s.WorkNodeID {
			continue
		}
		assigned := root.EmployeeID
		if stage.Agent.EmployeeID != "" {
			directory, ok := a.employees.(interface {
				Get(context.Context, iam.Principal, string, employee.ExecutionScope) (employee.View, error)
			})
			if !ok {
				return employeelearning.ResolvedSource{}, employee.ErrUnavailable
			}
			owner, err := directory.Get(ctx, p, stage.Agent.EmployeeID, employee.ExecutionScope{WorkspaceID: s.WorkspaceID, ProjectID: s.ProjectID})
			if err != nil {
				return employeelearning.ResolvedSource{}, err
			}
			if owner.OwnerUserID != p.SubjectID {
				return employeelearning.ResolvedSource{}, employee.ErrForbidden
			}
			assigned = owner.EmployeeID
		}
		for _, attempt := range stage.Attempts {
			if attempt.Attempt == s.Attempt && attempt.Generation == s.Generation {
				return resolvedTaskAttempt(assigned, current, stage.Title, attempt.Status, attempt.Result, attempt.Failure, s.TaskID)
			}
		}
		if stage.Attempt == s.Attempt && stage.Generation == s.Generation {
			return resolvedTaskAttempt(assigned, current, stage.Title, stage.Status, stage.Result, stage.Failure, s.TaskID)
		}
	}
	return employeelearning.ResolvedSource{}, employee.ErrNotFound
}

func resolvedTaskAttempt(employeeID string, task taskcontract.Snapshot, stageTitle string, status taskcontract.StageStatus, result, failure, workID string) (employeelearning.ResolvedSource, error) {
	outcome := taskAttemptOutcome(status)
	if outcome == "" {
		return employeelearning.ResolvedSource{}, employee.ErrNotReady
	}
	text := strings.Builder{}
	text.WriteString("Task: " + task.Title + "\n")
	text.WriteString("Workflow: " + task.FlowID + " @ " + task.FlowVersion + "\n")
	text.WriteString("WorkNode: " + stageTitle + "\n")
	text.WriteString("执行权威结果: " + outcome + "\n")
	if result != "" {
		text.WriteString("执行结果: " + result + "\n")
	}
	if failure != "" {
		text.WriteString("失败详情: " + failure + "\n")
	}
	return employeelearning.ResolvedSource{OccurredAt: task.Context.FrozenAt, EmployeeID: employeeID, WorkID: workID, Outcome: outcome, Text: text.String(), Title: workRecordTitle(task.Title), WorkAssociation: "resolved", TestsExecuted: false}, nil
}
