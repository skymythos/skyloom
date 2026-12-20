package environmentconfig

import (
	"context"
	"errors"
	"strings"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	artifacttemplate "github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifacttemplate"
)

// ResolvePersonalForUse 由个人连接或个人开发机入口显式调用；通用工作区解析不回退个人环境。
// default 的旧定义继续读取旧存储；新 envRef 定义改绑本人环境，旧 artifact 引用仍读取原存储。
func (s *Service) ResolvePersonalForUse(ctx context.Context, p iam.Principal, r ResolveRequest) (UseSnapshot, error) {
	request, err := s.personalResolutionRequest(ctx, p, r)
	if err != nil {
		return UseSnapshot{}, err
	}
	return s.ResolveForUse(ctx, p, request)
}
func (s *Service) personalResolutionRequest(ctx context.Context, p iam.Principal, r ResolveRequest) (ResolveRequest, error) {
	if r.EnvironmentID != "default" {
		return s.explicitPersonalRequest(ctx, p, r)
	}
	replay, found, err := s.personalReplayRequest(ctx, p, r)
	if err != nil || found {
		return replay, err
	}
	usesEnvironment, err := s.personalDefinitionUsesEnvironment(ctx, p, r)
	if err != nil || !usesEnvironment {
		return r, err
	}
	env, err := s.PersonalEnvironment(ctx, p)
	if err != nil {
		return r, err
	}
	r.EnvironmentID = env.ID
	r.LegacyEnvironmentID = "default"
	return r, nil
}
func (s *Service) explicitPersonalRequest(ctx context.Context, p iam.Principal, r ResolveRequest) (ResolveRequest, error) {
	env, err := s.GetEnvironment(ctx, p, r.EnvironmentID)
	if err != nil {
		return r, err
	}
	if env.OwnerUserID != "" {
		r.LegacyEnvironmentID = "default"
	}
	return r, nil
}
func (s *Service) personalReplayRequest(ctx context.Context, p iam.Principal, r ResolveRequest) (ResolveRequest, bool, error) {
	if r.UseID == "" {
		return r, false, nil
	}
	old, err := s.repository.GetSnapshotByUseID(ctx, p.SubjectID, r.UseID)
	if errors.Is(err, ErrNotFound) {
		return r, false, nil
	}
	if err != nil {
		return r, false, err
	}
	if old.EnvironmentID != personalEnvironmentID(p.SubjectID) {
		return r, false, nil
	}
	r.EnvironmentID = old.EnvironmentID
	r.LegacyEnvironmentID = "default"
	return r, true, nil
}
func (s *Service) personalDefinitionUsesEnvironment(ctx context.Context, p iam.Principal, r ResolveRequest) (bool, error) {
	artifact, err := ref(r.ArtifactKind, r.ArtifactID, r.ArtifactVersion, r.WorkspaceID)
	if err != nil {
		return false, err
	}
	if err = s.authorizer.AuthorizeArtifact(ctx, p, artifact, ActionUse); err != nil {
		return false, ErrForbidden
	}
	artifact.WorkspaceID = ""
	release, _, err := s.release(ctx, p, artifact, r.TemplateVersion)
	if err != nil {
		return false, err
	}
	refs, err := artifacttemplate.BindingReferencesJSON(release.Content)
	if err != nil {
		return false, ErrInvalid
	}
	for _, ref := range refs {
		if strings.HasPrefix(ref, "env.") {
			return true, nil
		}
	}
	return false, nil
}
