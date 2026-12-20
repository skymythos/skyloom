package environmentconfig

import (
	"context"
	"errors"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func personalEnvironmentID(user string) string { return "personal:" + user }
func canManageEnvironmentRecord(p iam.Principal, v Environment) bool {
	if v.OwnerUserID != "" {
		return p.SubjectID != "" && !p.IsService() && p.SubjectID == v.OwnerUserID
	}
	return canManageEnvironment(p, v.WorkspaceID)
}

// PersonalEnvironment 只创建当前用户的独立默认环境，不复用或修改平台级 default。
func (s *Service) PersonalEnvironment(ctx context.Context, p iam.Principal) (Environment, error) {
	if p.SubjectID == "" || p.IsService() {
		return Environment{}, ErrForbidden
	}
	id := personalEnvironmentID(p.SubjectID)
	env, err := s.GetEnvironment(ctx, p, id)
	if err == nil {
		return env, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return Environment{}, err
	}
	env, err = s.SaveEnvironment(ctx, p, SaveEnvironmentRequest{Environment: Environment{Scope: ScopePersonal, Name: "我的默认环境"}})
	if errors.Is(err, ErrRevisionConflict) {
		return s.GetEnvironment(ctx, p, id)
	}
	return env, err
}

func (s *Service) authorizeEnvironmentUse(ctx context.Context, p iam.Principal, id, workspaceID string) (Environment, error) {
	env, err := s.GetEnvironment(ctx, p, id)
	if err != nil {
		return Environment{}, err
	}
	if workspaceID != "" && env.WorkspaceID != "" && env.WorkspaceID != workspaceID {
		return Environment{}, ErrForbidden
	}
	allowed, err := s.canResolveValues(ctx, p, env)
	if err != nil {
		return Environment{}, err
	}
	if !allowed {
		return Environment{}, ErrForbidden
	}
	return env, nil
}
