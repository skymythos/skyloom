package autopilot

import (
	"context"
	"errors"
	"regexp"
	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

var blockerTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

type skillBlockerError struct {
	code string
	err  error
}

func (e skillBlockerError) Error() string { return e.err.Error() }
func (e skillBlockerError) Unwrap() error { return e.err }

func formatSkillUnavailableBlocker(ctx context.Context, s *Service, p iam.Principal, raw string, err error) error {
	label := skillBlockerLabel(ctx, s, p, raw)
	if label == "" {
		return err
	}
	return skillBlockerError{code: "workspace_skill_unavailable:" + label, err: err}
}

func skillBlockerLabel(ctx context.Context, s *Service, p iam.Principal, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if ref, err := automation.ParseCapabilityRef(trimmed); err == nil {
		if name := publishedAssetBlockerName(ctx, s, p, ref.AssetID); name != "" {
			return name
		}
		return sanitizeBlockerToken(ref.AssetID)
	}
	candidate := strings.TrimPrefix(trimmed, "skill/")
	if parts := strings.Split(candidate, ":"); len(parts) == 4 && parts[2] == "skill" {
		candidate = parts[3]
	}
	if at := strings.LastIndex(candidate, "@"); at > 0 {
		candidate = candidate[:at]
	}
	return sanitizeBlockerToken(candidate)
}

func publishedAssetBlockerName(ctx context.Context, s *Service, p iam.Principal, assetID string) string {
	if s == nil || s.GetPublishedAsset == nil {
		return ""
	}
	asset, err := s.GetPublishedAsset(ctx, p, assetID)
	if err != nil {
		return ""
	}
	return sanitizeBlockerToken(asset.Name)
}

func sanitizeBlockerToken(value string) string {
	trimmed := strings.TrimSpace(value)
	if !blockerTokenPattern.MatchString(trimmed) {
		return ""
	}
	return trimmed
}

func resolveDraftOrPublishedSkill(ctx context.Context, s *Service, p iam.Principal, workspaceID, raw string) (automation.Capability, error) {
	if _, parseErr := automation.ParseCapabilityRef(raw); parseErr != nil && s.ResolveLegacySkill != nil {
		return resolveLegacyDraftSkill(ctx, s, p, workspaceID, raw)
	}
	skill, err := s.resolvePublishedSkill(ctx, p, workspaceID, raw)
	if releaseResourceRejected(err) {
		return automation.Capability{}, formatSkillUnavailableBlocker(ctx, s, p, raw, err)
	}
	return skill, err
}

func resolveLegacyDraftSkill(ctx context.Context, s *Service, p iam.Principal, workspaceID, raw string) (automation.Capability, error) {
	value, err := s.ResolveLegacySkill(ctx, p, workspaceID, raw)
	if mapped := mapLegacySkillError(err); mapped != nil {
		if releaseResourceRejected(mapped) {
			return automation.Capability{}, formatSkillUnavailableBlocker(ctx, s, p, raw, mapped)
		}
		return automation.Capability{}, mapped
	}
	if !validResolvedPublishedSkill(value) {
		return automation.Capability{}, formatSkillUnavailableBlocker(ctx, s, p, raw, ErrInvalid)
	}
	return automation.Capability{Kind: value.Ref.Kind, Ref: value.Ref.String(), SHA256: value.Digest, Name: value.Name}, nil
}

func mapLegacySkillError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, assetlibrary.ErrInvalid), errors.Is(err, assetlibrary.ErrNotFound):
		return ErrInvalid
	case errors.Is(err, assetlibrary.ErrForbidden):
		return ErrForbidden
	default:
		return ErrUnavailable
	}
}

func validResolvedPublishedSkill(value assetlibrary.ResolvedCapability) bool {
	return !value.Deprecated && value.Name != "" && value.Ref.Kind == automation.CapabilitySkill && validPublicationDigest("sha256:"+value.Digest)
}
