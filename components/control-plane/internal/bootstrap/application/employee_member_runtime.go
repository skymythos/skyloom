package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration/managedruntime"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaborationrun"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
)

// EmployeeMemberInstructions 从服务器已冻结的member槽恢复专业员工；异步执行不依赖browser上下文。
// 方法正文仅写入Runner上下文，PG的委派指令只有固定引用/摘要。
func (a *roleAutoRuntime) EmployeeMemberInstructions(ctx context.Context, p iam.Principal, input managedruntime.StartRequest) ([]workspaceagent.InstructionSource, bool, error) {
	if a == nil || a.repo == nil {
		return nil, false, nil
	}
	d, err := a.repo.GetDelegation(ctx, input.InvocationID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	root, err := a.repo.GetRoot(ctx, d.RootID)
	if err != nil {
		return nil, false, err
	}
	if root.OwnerUserID != p.SubjectID || root.WorkspaceID != input.Workspace.WorkspaceID || root.ConversationID != input.Workspace.ConversationID || d.TargetSessionID != input.SessionID {
		return nil, false, employee.ErrForbidden
	}
	scope := employeeRootScope(root)
	group := scope.AudienceKind == "group"
	if group {
		verdict, checkErr := a.authority.CheckAuthority(ctx, root)
		if checkErr != nil {
			return nil, true, checkErr
		}
		if !verdict.Valid {
			return nil, true, employee.ErrForbidden
		}
	}
	members, err := a.repo.ListParticipants(ctx, root.ID)
	if err != nil {
		return nil, group, err
	}
	out := []workspaceagent.InstructionSource{}
	selectedEmployee := ""
	methodEmployee := ""
	for _, member := range members {
		if member.SessionID != input.SessionID {
			continue
		}
		if member.EmployeeID != "" {
			selectedEmployee = member.EmployeeID
			if a.employees == nil || a.learning == nil {
				return nil, group, employee.ErrUnavailable
			}
			v, e := a.employees.Get(ctx, p, member.EmployeeID, scope)
			if e != nil {
				return nil, group, e
			}
			if v.Lifecycle != employee.Active || v.EmployeeID != member.AgentID {
				return nil, group, employee.ErrNotReady
			}
			out = append(out, workspaceagent.InstructionSource{Kind: "employee_identity", ID: v.EmployeeID, Name: v.DisplayName, Version: fmt.Sprint(v.Revision), Enabled: true, Content: "当前执行归属专业员工「" + v.DisplayName + "」。严格遵守固定角色职责及当前授权。"})
			experiences, e := a.learning.Experience(ctx, p, employee.ExperienceQuery{EmployeeID: v.EmployeeID, ExecutionScope: scope, State: "active", Size: 100})
			if e != nil {
				return nil, group, e
			}
			if experiences.HasMore {
				return nil, group, employee.ErrUnavailable
			}
			for _, entry := range experiences.Items {
				out = append(out, workspaceagent.InstructionSource{Kind: "employee_experience", ID: entry.ID, Name: entry.Title, Version: fmt.Sprint(entry.Revision), Enabled: true, Content: entry.Content})
			}
		}
		break
	}
	if strings.HasPrefix(input.Instruction, "SkyMythos 固定方法引用：") {
		if a.learning == nil {
			return nil, group, employee.ErrUnavailable
		}
		raw := strings.TrimPrefix(strings.SplitN(input.Instruction, "\n", 2)[0], "SkyMythos 固定方法引用：")
		var ref struct {
			EmployeeID    string `json:"employeeId"`
			EntryID       string `json:"entryId"`
			Revision      uint64 `json:"revision"`
			ContentDigest string `json:"contentDigest"`
		}
		if json.Unmarshal([]byte(raw), &ref) != nil {
			return nil, group, employee.ErrInvalid
		}
		method, e := a.learning.PrepareMethod(ctx, p, ref.EmployeeID, ref.EntryID, ref.Revision, scope)
		if e != nil {
			return nil, group, e
		}
		digest := sha256.Sum256([]byte(method.Content))
		if hex.EncodeToString(digest[:]) != ref.ContentDigest {
			return nil, group, employee.ErrRevisionConflict
		}
		// 冻结引用和实际委派必须绑定同一输入摘要，用户伪造marker不能产生Applied。
		uses, e := a.learning.MethodDelegations(ctx, p, ref.EmployeeID, root.ID, "", ref.EntryID, ref.Revision)
		if e != nil {
			return nil, group, e
		}
		found := false
		for _, use := range uses {
			if use.DelegationID == d.ID && use.InputSHA256 == d.InputSHA256 {
				found = true
			}
		}
		if !found {
			return nil, group, employee.ErrForbidden
		}
		methodEmployee = ref.EmployeeID
		if selectedEmployee == "" {
			selectedEmployee = ref.EmployeeID
		}
		out = append(out, workspaceagent.InstructionSource{Kind: "employee_method_execution", ID: ref.EntryID, Name: method.Title, Version: fmt.Sprint(method.Revision), Digest: ref.ContentDigest, Enabled: true, Content: "本次工作必须实际执行下述固定方法，产出真实成果并提供测试证据；阅读或自述采用不能算完成。\n" + method.Content})
	}
	if selectedEmployee != "" {
		if err = a.learning.FreezeRuntimeSnapshot(ctx, p, employeelearning.RuntimeSnapshot{InvocationID: d.ID, EmployeeID: selectedEmployee, WorkID: root.ID, InputSHA256: d.InputSHA256, Sources: out}); err != nil {
			return nil, group, err
		}
	}
	if methodEmployee != "" && methodEmployee != selectedEmployee {
		if err = a.learning.FreezeRuntimeSnapshot(ctx, p, employeelearning.RuntimeSnapshot{InvocationID: d.ID, EmployeeID: methodEmployee, WorkID: root.ID, InputSHA256: d.InputSHA256, Sources: out}); err != nil {
			return nil, group, err
		}
	}
	return out, group, nil
}

func (a *roleAutoRuntime) employeeDelegationSource(ctx context.Context, p iam.Principal, id string) (employeelearning.AssignedSource, collaborationrun.Root, collaborationrun.Delegation, error) {
	d, err := a.repo.GetDelegation(ctx, id)
	if err != nil {
		return employeelearning.AssignedSource{}, collaborationrun.Root{}, d, err
	}
	root, err := a.repo.GetRoot(ctx, d.RootID)
	if err != nil {
		return employeelearning.AssignedSource{}, root, d, err
	}
	if root.OwnerUserID != p.SubjectID || p.Status != iam.UserActive || !p.CanAccessWorkspace(root.WorkspaceID) {
		return employeelearning.AssignedSource{}, root, d, employee.ErrForbidden
	}
	members, err := a.repo.ListParticipants(ctx, root.ID)
	if err != nil {
		return employeelearning.AssignedSource{}, root, d, err
	}
	for _, member := range members {
		if member.SessionID == d.TargetSessionID && member.EmployeeID != "" {
			scope := employeeRootScope(root)
			turn := d.SourceTurnID
			if turn == "" {
				turn = root.SourceTurnID
			}
			if a.employees == nil {
				return employeelearning.AssignedSource{}, root, d, employee.ErrUnavailable
			}
			view, getErr := a.employees.Get(ctx, p, member.EmployeeID, scope)
			err = getErr
			if err != nil {
				return employeelearning.AssignedSource{}, root, d, err
			}
			if view.Lifecycle != employee.Active {
				return employeelearning.AssignedSource{}, root, d, employee.ErrForbidden
			}
			for _, reason := range view.Readiness.Reasons {
				if reason == "role_unavailable" || reason == "group_scope_not_shared" {
					return employeelearning.AssignedSource{}, root, d, employee.ErrForbidden
				}
				if reason == "role_check_unavailable" {
					return employeelearning.AssignedSource{}, root, d, employee.ErrUnavailable
				}
			}
			return employeelearning.AssignedSource{EmployeeID: member.EmployeeID, Source: employeelearning.Source{DelegationID: id, WorkspaceID: root.WorkspaceID, ProjectID: scope.ProjectID, ConversationID: root.ConversationID, TurnID: turn, AudienceKind: scope.AudienceKind, AudienceID: scope.AudienceID}}, root, d, nil
		}
	}
	return employeelearning.AssignedSource{}, root, d, employee.ErrNotFound
}
func (a *roleAutoRuntime) EmployeeDelegationSources(ctx context.Context, p iam.Principal, ws, project string) ([]employeelearning.AssignedSource, error) {
	if a == nil || a.repo == nil {
		return nil, employee.ErrUnavailable
	}
	out := []employeelearning.AssignedSource{}
	cursor := ""
	for {
		ids, err := a.repo.EmployeeDelegations(ctx, p.SubjectID, ws, project, cursor, 100)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			v, _, _, e := a.employeeDelegationSource(ctx, p, id)
			if errors.Is(e, employee.ErrForbidden) || errors.Is(e, employee.ErrNotFound) {
				continue
			}
			if e != nil {
				return nil, e
			}
			out = append(out, v)
		}
		if len(ids) < 100 {
			break
		}
		cursor = ids[len(ids)-1]
	}
	return out, nil
}
func (a *roleAutoRuntime) ResolveEmployeeDelegation(ctx context.Context, p iam.Principal, s employeelearning.Source) (employeelearning.ResolvedSource, error) {
	assigned, root, d, err := a.employeeDelegationSource(ctx, p, s.DelegationID)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	if assigned.Source != s {
		return employeelearning.ResolvedSource{}, employee.ErrForbidden
	}
	if !d.State.RealTerminal() || d.ExecutionID == "" || d.CompletionID == "" {
		return employeelearning.ResolvedSource{}, employee.ErrNotReady
	}
	if a.control.executions == nil {
		return employeelearning.ResolvedSource{}, employee.ErrUnavailable
	}
	target, err := autoExecutionTarget(root.OwnerUserID, d.Execution)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	execution, err := a.control.executions.Get(ctx, p, root.WorkspaceID, root.ConversationID, d.ExecutionID, &target)
	if err != nil {
		return employeelearning.ResolvedSource{}, err
	}
	if execution.ID != d.ExecutionID {
		return employeelearning.ResolvedSource{}, employee.ErrForbidden
	}
	// 账本终态与原Runner观测必须一致；尚在运行的旧环境不能被误写为失败经验。
	if execution.State != managedruntime.StateCompleted && execution.State != managedruntime.StateFailed {
		return employeelearning.ResolvedSource{}, employee.ErrNotReady
	}
	if d.State == collaborationrun.DelegationSucceeded && execution.State != managedruntime.StateCompleted {
		return employeelearning.ResolvedSource{}, employee.ErrUnavailable
	}
	outcome := "failure"
	if d.State == collaborationrun.DelegationSucceeded && execution.State == managedruntime.StateCompleted {
		outcome = "success"
	} else if d.State == collaborationrun.DelegationCancelled {
		outcome = "cancelled"
	}
	v := employeelearning.ResolvedSource{OccurredAt: d.CreatedAt, EmployeeID: assigned.EmployeeID, WorkID: root.ID, WorkAssociation: "resolved", Outcome: outcome, Text: "专业成员执行权威结果：" + outcome + "\n失败信息：" + d.LastError + "\n实际执行输出：\n" + execution.Text}
	delivery, err := a.repo.CurrentDelivery(ctx, root.ID)
	if errors.Is(err, collaborationrun.ErrNotFound) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	v.TestsExecuted = outcome == "success" && delivery.RootID == root.ID && delivery.Tested && delivery.RequirementRevision == d.RequirementRevision && delivery.RequirementRevision == root.RequirementRevision && delivery.ArtifactDigest != "" && delivery.ReviewReceiptID != ""
	return v, nil
}
