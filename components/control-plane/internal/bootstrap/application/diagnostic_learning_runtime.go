package application

import (
	"context"
	"errors"
	"log/slog"
	"time"

	workspaceagent "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/chat"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/employeelearning"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/diagnosticexecution"
)

type diagnosticLearningRuntime struct {
	runtimeDisabled bool
	executions      *diagnosticexecution.Service
	principals      collaborationPrincipals
	sources         employeeLearningSources
	learning        *employeelearning.Service
}

func (r diagnosticLearningRuntime) reconcile(ctx context.Context) error {
	if r.executions == nil {
		return nil
	}
	if err := r.executions.PurgeExpired(ctx, 100); err != nil {
		return err
	}
	if r.runtimeDisabled {
		return nil
	}
	if r.principals == nil || r.learning == nil {
		return employee.ErrUnavailable
	}
	receipts, err := r.executions.ClaimPending(ctx, "diagnostic-learning", 5*time.Minute, 1)
	if err != nil {
		return err
	}
	var joined error
	for _, receipt := range receipts {
		workCtx, cancel := context.WithTimeout(ctx, 4*time.Minute)
		processErr := r.capture(workCtx, receipt)
		cancel()
		joined = errors.Join(joined, r.settle(ctx, receipt, processErr))
	}
	return joined
}

func (r diagnosticLearningRuntime) capture(ctx context.Context, receipt diagnosticexecution.Receipt) error {
	principal, err := r.principals.ResolveActivePrincipal(ctx, receipt.Scope.UserID)
	if err != nil {
		return err
	}
	if !diagnosticLearningOwner(principal, receipt.Scope.UserID, receipt.Scope.Target.WorkspaceID) {
		return employee.ErrForbidden
	}
	source := diagnosticLearningSource(receipt)
	assigned, err := r.assignedSource(ctx, principal, source)
	if err != nil {
		return err
	}
	evidence, err := r.learning.Capture(ctx, principal, assigned.EmployeeID, source)
	if err != nil {
		return err
	}
	if _, err = r.learning.ReconcileAdoptions(ctx, principal, assigned.EmployeeID, source); err != nil {
		return err
	}
	return r.learning.Distill(ctx, principal, assigned.EmployeeID, evidence)
}

func (r diagnosticLearningRuntime) assignedSource(ctx context.Context, principal iam.Principal, source employeelearning.Source) (employeelearning.AssignedSource, error) {
	detail, assigned, err := r.sources.diagnosticAssignment(ctx, principal, source)
	if err != nil {
		return assigned, err
	}
	// 执行终态可能早于宿主 Turn；等待来源正文稳定后再冻结证据指纹。
	for _, turn := range detail.Turns {
		if turn.ID == source.TurnID && diagnosticFeedbackTerminal(turn.Status) {
			return assigned, nil
		}
	}
	return assigned, employee.ErrNotReady
}

func (r diagnosticLearningRuntime) settle(ctx context.Context, receipt diagnosticexecution.Receipt, processErr error) error {
	state := "pending"
	if processErr == nil {
		state = "completed"
	} else if diagnosticLearningInaccessible(processErr) {
		state = "skipped"
		processErr = nil
	}
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return errors.Join(processErr, r.executions.CompleteLearning(settleCtx, receipt.ID, receipt.LeaseToken, state))
}

// reconcileConversation 处理晚到的原始用户确认；保留原员工归属，不重复提炼来源正文。
func (r diagnosticLearningRuntime) reconcileConversation(ctx context.Context, principal iam.Principal, workspace, conversation string) error {
	if r.runtimeDisabled || r.executions == nil {
		return nil
	}
	if r.learning == nil {
		return employee.ErrUnavailable
	}
	if conversation == "" || !diagnosticLearningOwner(principal, principal.SubjectID, workspace) {
		return employee.ErrForbidden
	}
	query := diagnosticexecution.OriginQuery{UserID: principal.SubjectID, WorkspaceID: workspace, ConversationID: conversation, Limit: 100}
	var joined error
	for {
		receipts, cursor, err := r.originPage(ctx, query)
		if err != nil {
			return errors.Join(joined, err)
		}
		joined = errors.Join(joined, r.reconcileReceipts(ctx, principal, receipts))
		if cursor == "" {
			return joined
		}
		query.Cursor = cursor
	}
}

func (r diagnosticLearningRuntime) reconcileReceipts(ctx context.Context, principal iam.Principal, receipts []diagnosticexecution.Receipt) error {
	var joined error
	for _, receipt := range receipts {
		source := diagnosticLearningSource(receipt)
		assigned, err := r.assignedSource(ctx, principal, source)
		if err == nil {
			_, err = r.learning.ReconcileAdoptions(ctx, principal, assigned.EmployeeID, source)
		}
		if !diagnosticLearningInaccessible(err) {
			joined = errors.Join(joined, err)
		}
	}
	return joined
}

func (r diagnosticLearningRuntime) originPage(ctx context.Context, query diagnosticexecution.OriginQuery) ([]diagnosticexecution.Receipt, string, error) {
	if r.executions.Repository == nil {
		return nil, "", diagnosticexecution.ErrInvalid
	}
	page, err := r.executions.ForOriginPage(ctx, query)
	return page.Receipts, page.NextCursor, err
}

func diagnosticLearningOwner(principal iam.Principal, user, workspace string) bool {
	return user != "" && principal.SubjectID == user && principal.Status == iam.UserActive && !principal.IsService() && principal.CanAccessWorkspace(workspace)
}

func diagnosticLearningInaccessible(err error) bool {
	return errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) ||
		errors.Is(err, workspaceagent.ErrForbidden) || errors.Is(err, workspaceagent.ErrNotFound) || errors.Is(err, diagnosticexecution.ErrDenied)
}

func runDiagnosticLearning(ctx context.Context, runtime *diagnosticLearningRuntime) {
	if runtime == nil {
		return
	}
	lastFailure := ""
	delay := time.Duration(0)
	for {
		err := runtime.reconcile(ctx)
		if ctx.Err() != nil {
			return
		}
		lastFailure = observeConversationLearning(slog.Default(), lastFailure, "diagnostic_sources", err)
		delay = diagnosticLearningDelay(err, delay)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func diagnosticLearningDelay(err error, previous time.Duration) time.Duration {
	if err == nil {
		return 5 * time.Second
	}
	return min(time.Minute, max(5*time.Second, previous*2))
}
