package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	remotetask "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/orchestration"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

type taskLearningReferences interface {
	ClaimTaskEmployeeLearning(context.Context, int, time.Duration) ([]remotetask.TaskEmployeeLearningRef, error)
	CompleteTaskEmployeeLearning(context.Context, remotetask.TaskEmployeeLearningRef) error
	RetryTaskEmployeeLearning(context.Context, remotetask.TaskEmployeeLearningRef, time.Duration) error
	BlockTaskEmployeeLearning(context.Context, remotetask.TaskEmployeeLearningRef) error
	BlockedTaskEmployeeLearning(context.Context) ([]remotetask.TaskEmployeeLearningRef, error)
	ResumeTaskEmployeeLearning(context.Context, remotetask.TaskEmployeeLearningRef) error
}

type taskLearningRuntime struct {
	runtimeDisabled bool
	refs            taskLearningReferences
	credentials     interface {
		CheckPersonalCredential(context.Context, iam.Principal) error
	}
	tasks interface {
		LearningSnapshot(context.Context, string, string, int) (taskcontract.Snapshot, error)
	}
	principals collaborationPrincipals
	employees  interface {
		EnsureRoot(context.Context, iam.Principal) (employee.Instance, error)
	}
	learning interface {
		Capture(context.Context, iam.Principal, string, employeelearning.Source) (employeelearning.Evidence, error)
		ReconcileAdoptions(context.Context, iam.Principal, string, employeelearning.Source) ([]employeelearning.AdoptionResult, error)
		Distill(context.Context, iam.Principal, string, employeelearning.Evidence) error
	}
}

func (r taskLearningRuntime) reconcile(ctx context.Context) error {
	if r.runtimeDisabled {
		return nil
	}
	if r.refs == nil || r.tasks == nil || r.employees == nil || r.learning == nil {
		return nil
	}
	if err := r.resumeCredentialBlocked(ctx); err != nil {
		return err
	}
	refs, err := r.refs.ClaimTaskEmployeeLearning(ctx, 1, 5*time.Minute)
	if err != nil {
		return err
	}
	var joined error
	for _, ref := range refs {
		if ctx.Err() != nil {
			return errors.Join(joined, ctx.Err())
		}
		workCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		processErr := r.capture(workCtx, ref)
		cancel()
		settleCtx, settleCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		if errors.Is(processErr, employee.ErrPersonalCredentialRequired) {
			joined = errors.Join(joined, processErr, r.refs.BlockTaskEmployeeLearning(settleCtx, ref))
		} else if processErr == nil || errors.Is(processErr, employee.ErrForbidden) || errors.Is(processErr, employee.ErrNotFound) {
			joined = errors.Join(joined, r.refs.CompleteTaskEmployeeLearning(settleCtx, ref))
		} else {
			delay := time.Duration(1<<min(ref.Attempts, 6)) * 5 * time.Second
			joined = errors.Join(joined, processErr, r.refs.RetryTaskEmployeeLearning(settleCtx, ref, delay))
		}
		settleCancel()
	}
	return joined
}

func (r taskLearningRuntime) capture(ctx context.Context, ref remotetask.TaskEmployeeLearningRef) error {
	principal, err := r.principals.ResolveActivePrincipal(ctx, ref.UserID)
	if err != nil || !authorizedLearningOwner(principal, ref) {
		return employee.ErrForbidden
	}
	snapshot, err := r.tasks.LearningSnapshot(ctx, ref.WorkspaceID, ref.TaskID, ref.ExecutionGeneration)
	if err != nil {
		return err
	}
	if snapshot.TaskID != ref.TaskID || snapshot.WorkspaceID != ref.WorkspaceID || snapshot.CreatedByUserID != ref.UserID || snapshot.ExecutionGeneration != ref.ExecutionGeneration || snapshot.Status != taskcontract.TaskCompleted && snapshot.Status != taskcontract.TaskFailed && snapshot.Status != taskcontract.TaskCanceled {
		return employee.ErrForbidden
	}
	root, err := r.employees.EnsureRoot(ctx, principal)
	if err != nil {
		return err
	}
	if root.OwnerUserID != ref.UserID {
		return employee.ErrForbidden
	}
	for _, source := range assignedTaskAttempts(root.EmployeeID, snapshot) {
		evidence, err := r.learning.Capture(ctx, principal, source.EmployeeID, source.Source)
		if err != nil {
			return err
		}
		if _, err = r.learning.ReconcileAdoptions(ctx, principal, source.EmployeeID, source.Source); err != nil {
			return err
		}
		if err = r.learning.Distill(ctx, principal, source.EmployeeID, evidence); err != nil {
			return err
		}
	}
	return nil
}

func runTaskLearning(ctx context.Context, learning taskLearningRuntime) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	lastFailure := ""
	for {
		err := learning.reconcile(ctx)
		if ctx.Err() != nil {
			return
		}
		lastFailure = observeConversationLearning(slog.Default(), lastFailure, "task_sources", err)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// resumeCredentialBlocked 只在个人 Key 已可用后恢复原学习引用，不消耗缺 Key 任务的重试次数。
func (r taskLearningRuntime) resumeCredentialBlocked(ctx context.Context) error {
	if r.runtimeDisabled {
		return nil
	}
	if r.credentials == nil {
		return nil
	}
	refs, err := r.refs.BlockedTaskEmployeeLearning(ctx)
	if err != nil {
		return err
	}
	var joined error
	for _, ref := range refs {
		p, err := r.principals.ResolveActivePrincipal(ctx, ref.UserID)
		if err != nil || !authorizedLearningOwner(p, ref) {
			continue
		}
		if err = r.credentials.CheckPersonalCredential(llmgateway.WithWorkspaceModelScope(ctx, ref.WorkspaceID), p); errors.Is(err, employee.ErrPersonalCredentialRequired) {
			continue
		} else if err != nil {
			joined = errors.Join(joined, err)
			continue
		}
		joined = errors.Join(joined, r.refs.ResumeTaskEmployeeLearning(ctx, ref))
	}
	return joined
}

func authorizedLearningOwner(p iam.Principal, ref remotetask.TaskEmployeeLearningRef) bool {
	return p.SubjectID == ref.UserID && p.Status == iam.UserActive && !p.IsService() && p.CanAccessWorkspace(ref.WorkspaceID)
}
