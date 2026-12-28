package environmentconfig

import (
	"context"
	"errors"
	"fmt"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

// savedTemplateRelease 将当前已保存的配置冻结为内部快照，用户无需额外发布。
func (s *Service) savedTemplateRelease(ctx context.Context, artifact ArtifactRef) (Release, error) {
	template, err := s.repository.GetTemplate(ctx, artifact)
	if err != nil {
		return Release{}, err
	}
	if artifact.Kind == ArtifactAgent && !validAgentAddressVariableContent(template.Content) {
		return Release{}, ErrInvalid
	}
	if artifact.Kind == ArtifactMCP && !legacyMCPOAuthOnly(template.Content) {
		return Release{}, ErrInvalid
	}
	version := fmt.Sprintf("0.0.0-template.%d", template.Revision)
	release := Release{Artifact: artifact, Version: version, Content: template.Content, PlatformKeys: template.PlatformKeys, OwnKeys: template.OwnKeys, Digest: digestRelease(template, version), PublishedBy: template.UpdatedBy, PublishedAt: template.UpdatedAt}
	saved, err := s.repository.SaveRelease(ctx, release)
	if !errors.Is(err, ErrVersionExists) {
		return saved, err
	}
	saved, err = s.repository.GetRelease(ctx, artifact, version)
	if err != nil {
		return Release{}, err
	}
	if saved.Digest != release.Digest {
		return Release{}, ErrRevisionConflict
	}
	return saved, nil
}

func (s *Service) previewTemplate(ctx context.Context, p iam.Principal, a ArtifactRef, templateVersion string) (Template, bool, bool, error) {
	if templateVersion == "" {
		t, userScoped, err := s.template(ctx, p, a)
		return t, userScoped, err == nil, err
	}
	release, userScoped, err := s.release(ctx, p, a, templateVersion)
	if err == nil {
		return Template{Content: release.Content, PlatformKeys: release.PlatformKeys, OwnKeys: release.OwnKeys}, userScoped, true, nil
	}
	if a.Kind != ArtifactSkill || !errors.Is(err, ErrNotFound) {
		return Template{}, false, false, err
	}
	tpl, tplUserScoped, tplErr := s.template(ctx, p, a)
	if tplErr == nil {
		return tpl, tplUserScoped, true, nil
	}
	if errors.Is(tplErr, ErrNotFound) {
		return Template{}, false, false, nil
	}
	return Template{}, false, false, tplErr
}
