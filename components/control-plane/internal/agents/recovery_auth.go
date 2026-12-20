package agentsservice

import (
	"context"
	"errors"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

// authorizeRecovery 在每次执行恢复命令前复核授权和冻结计划：发起人和 Run 执行主体
// 都必须仍可写工作区，Run 代次和冻结摘要必须与命令一致；发起人必须是
// Run 创建者或工作区管理者，环境沿用 Run 冻结的快照。
// 拒绝以 ErrForbidden、ErrConflict 等错误返回；ErrUnavailable 表示稍后重试。
func (s *Service) authorizeRecovery(ctx context.Context, c recovery.Command) (automation.Run, automation.Revision, error) {
	if s.Principals == nil || s.Resolve == nil {
		return automation.Run{}, automation.Revision{}, ErrUnavailable
	}
	run, err := s.recoveryTarget(ctx, c)
	if err != nil {
		return run, automation.Revision{}, err
	}
	revision, err := s.revisionFor(ctx, run)
	if err != nil {
		return run, revision, err
	}
	return run, revision, s.checkFrozenPlan(ctx, c.WorkspaceID, run, revision)
}

// recoveryTarget 读取命令指向的 Run。发起人必须仍可写工作区，并且是创建者或工作区管理者；
// Run 代次必须等于命令代次，或者已经由这个命令推进一代。
func (s *Service) recoveryTarget(ctx context.Context, c recovery.Command) (automation.Run, error) {
	actor, err := s.writablePrincipal(ctx, c.ActorID, c.WorkspaceID)
	if err != nil {
		return automation.Run{}, err
	}
	run, err := s.Store.GetRun(ctx, c.WorkspaceID, c.RunID)
	if err != nil {
		return run, err
	}
	if actor.SubjectID != run.CreatedBy && !actor.CanManageWorkspace(c.WorkspaceID) {
		return run, ErrForbidden
	}
	if g := runGeneration(run); g != c.ExpectedGeneration && g != c.ExpectedGeneration+1 {
		return run, ErrConflict
	}
	return run, nil
}

// writablePrincipal 读取当前身份，并确认它仍可写工作区。
func (s *Service) writablePrincipal(ctx context.Context, subject, workspace string) (iam.Principal, error) {
	p, err := s.Principals(ctx, subject)
	if err != nil {
		switch {
		case errors.Is(err, iam.ErrAuthenticationFailed):
			return p, errors.Join(ErrForbidden, err)
		case errors.Is(err, ErrForbidden), errors.Is(err, ErrNotFound):
			return p, err
		default:
			return p, errors.Join(ErrUnavailable, err)
		}
	}
	if p.SubjectID != subject {
		return p, ErrForbidden
	}
	if !allowed(p, workspace, true) {
		return p, ErrForbidden
	}
	return p, nil
}

// checkFrozenPlan 以本次运行固定的执行主体复核 Hub 授权和摘要。
func (s *Service) checkFrozenPlan(ctx context.Context, workspace string, run automation.Run, revision automation.Revision) error {
	expected := revision.Definition.RunAs
	if run.Origin != nil {
		expected = run.CreatedBy
	}
	if s.Principals == nil || run.RunAs == "" || run.RunAs != expected {
		return ErrForbidden
	}
	if revision.Digest != run.Digest {
		return ErrConflict
	}
	executor, err := s.writablePrincipal(ctx, run.RunAs, workspace)
	if err != nil {
		return err
	}
	return s.verifyHubPlan(ctx, executor, revision)
}

func (s *Service) verifyHubPlan(ctx context.Context, executor iam.Principal, revision automation.Revision) error {
	if s.Resolve == nil || automation.Verify(revision) != nil {
		return ErrConflict
	}
	if revision.Schema == automation.ManagedAgentVersion {
		return s.verifyManagedPlan(ctx, executor, revision)
	}
	def, err := s.resolveHubAgentsAs(ctx, executor, revision.Definition)
	if err != nil {
		return err
	}
	if err = s.checkEnvironmentScope(ctx, executor, def); err != nil {
		return err
	}
	locks, err := s.Resolve(iam.WithPrincipal(ctx, executor), executor, def)
	if err != nil {
		return err
	}
	if checked, err := automation.Freeze(def, append(locks, frozenCapabilityLocks(revision)...)); err != nil || checked.Digest != revision.Digest {
		return ErrConflict
	}
	return nil
}

func (s *Service) AuthorizePublishedStep(ctx context.Context, workspace, runID, actor, digest, nodeID string, ref automation.ManagedAgentReference, executionDigest string) error {
	run, err := s.Store.GetRun(ctx, workspace, runID)
	if err != nil {
		return err
	}
	if run.RunAs != actor || run.Digest != digest || run.WorkspaceID != workspace {
		return ErrForbidden
	}
	revision, err := s.revisionFor(ctx, run)
	if err != nil {
		return err
	}
	if revision.Schema != automation.ManagedAgentVersion {
		return ErrConflict
	}
	if err = s.checkFrozenPlan(ctx, workspace, run, revision); err != nil {
		return err
	}
	return verifyPublishedStep(revision.Definition.Graph.WorkNodes, nodeID, ref, executionDigest)
}

func verifyPublishedStep(nodes []automation.Node, nodeID string, ref automation.ManagedAgentReference, executionDigest string) error {
	for _, node := range nodes {
		if node.ID == nodeID && node.ManagedAgentRef != nil && ref == *node.ManagedAgentRef && node.ExecutionDigest == executionDigest {
			return nil
		}
	}
	return ErrConflict
}
