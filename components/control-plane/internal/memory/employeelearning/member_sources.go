package employeelearning

import (
	"context"
	"errors"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/employee"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// ReconcileMemberSources 以真实成员执行引用恢复专业贡献，不能将Root最终回复归给成员。
// 每个source独立幂等；未完成Root、撤权或执行环境暂不可达不会伪造成功。
func (s *Service) ReconcileMemberSources(ctx context.Context, p iam.Principal, emp string) error {
	catalog, ok := s.cfg.Sources.(interface {
		EmployeeDelegationSources(context.Context, iam.Principal, string, string) ([]AssignedSource, error)
	})
	if !ok {
		return nil
	}
	if err := s.access(ctx, p, emp, ""); err != nil {
		return err
	}
	sources, err := catalog.EmployeeDelegationSources(ctx, p, "", "")
	if err != nil {
		return err
	}
	var first error
	for _, source := range sources {
		if source.EmployeeID != emp || source.Source.DelegationID == "" {
			continue
		}
		e, err := s.Capture(ctx, p, emp, source.Source)
		if errors.Is(err, employee.ErrNotReady) || errors.Is(err, employee.ErrForbidden) || errors.Is(err, employee.ErrNotFound) {
			continue
		}
		if err == nil {
			err = s.Distill(ctx, p, emp, e)
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}
