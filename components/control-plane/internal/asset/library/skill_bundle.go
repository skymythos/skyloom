package assetlibrary

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"

	registry "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/capability/registry"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"github.com/google/uuid"
)

// GetInstallableSkillBundle 读取已授权的 Marketplace Skill 版本并核验它的包摘要。
func (s *Service) GetInstallableSkillBundle(ctx context.Context, p identity.Principal, request registry.ReleaseBundleRequest) (registry.InstallableSkillBundle, error) {
	if _, err := uuid.Parse(request.CapabilityID); err != nil {
		return registry.InstallableSkillBundle{}, ErrNotFound
	}
	if request.Version == "" || request.Version == "current" {
		return registry.InstallableSkillBundle{}, ErrInvalid
	}
	if !p.CanAccessWorkspace(request.WorkspaceID) {
		return registry.InstallableSkillBundle{}, ErrForbidden
	}
	value, err := s.loadAsset(ctx, request.CapabilityID)
	if errors.Is(err, ErrNotFound) {
		value, err = s.getRegistrySkillAsset(ctx, p, request.CapabilityID)
	}
	if err != nil {
		return registry.InstallableSkillBundle{}, err
	}
	release, err := workspaceRelease(request.WorkspaceID, value, KindSkill, request.Version)
	if errors.Is(err, ErrNotFound) {
		return registry.InstallableSkillBundle{}, registry.ErrNotFound
	}
	if err != nil {
		return registry.InstallableSkillBundle{}, err
	}
	return s.readSkillBundle(ctx, value.Name, release)
}

func (s *Service) readSkillBundle(ctx context.Context, name string, release Release) (registry.InstallableSkillBundle, error) {
	content, err := ParsePackageContent(release.Content)
	if err != nil || content.Name != name || content.Digest != release.Digest || !validDigest(release.Digest) {
		return registry.InstallableSkillBundle{}, ErrInvalid
	}
	if s.packages == nil {
		return registry.InstallableSkillBundle{}, ErrPackageStoreUnavailable
	}
	reader, metadata, err := s.packages.Open(ctx, release.Digest)
	if err != nil {
		return registry.InstallableSkillBundle{}, err
	}
	archive, err := readVerifiedSkillArchive(reader, metadata, content.Size, release.Digest)
	if err != nil {
		return registry.InstallableSkillBundle{}, err
	}
	compiled, err := compilePackage(KindSkill, archive)
	if err != nil {
		return registry.InstallableSkillBundle{}, err
	}
	if compiled.Metadata.Name != name {
		return registry.InstallableSkillBundle{}, ErrInvalid
	}
	return registry.InstallableSkillBundle{Name: name, SHA256: release.Digest, Files: compiled.Files}, nil
}

func readVerifiedSkillArchive(reader io.ReadCloser, metadata registry.Blob, size int64, digest string) ([]byte, error) {
	archive, readErr := io.ReadAll(io.LimitReader(reader, maxArchiveBytes(packageLimits[KindSkill])+1))
	if err := errors.Join(readErr, reader.Close()); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(archive)
	if int64(len(archive)) > maxArchiveBytes(packageLimits[KindSkill]) || size != int64(len(archive)) ||
		metadata.Size != size || metadata.SHA256 != digest || hex.EncodeToString(sum[:]) != digest {
		return nil, registry.ErrBlobIntegrity
	}
	return archive, nil
}
