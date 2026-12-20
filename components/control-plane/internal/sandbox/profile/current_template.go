package environmentconfig

import (
	"context"
	"errors"
	"fmt"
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
