package toolchain

import (
	"context"
	"errors"
	"fmt"
	"go/version"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type Service struct {
	repository Repository
	now        func() time.Time
}

func New(repository Repository) (*Service, error) {
	if repository == nil {
		return nil, ErrInvalid
	}
	return &Service{repository: repository, now: time.Now}, nil
}

type PublishReleaseRequest struct {
	Release Release `json:"release"`
}

func (s *Service) PublishRelease(ctx context.Context, p identity.Principal, req PublishReleaseRequest) (Release, error) {
	if !p.HasRole(identity.RoleSystemAdmin) {
		return Release{}, ErrForbidden
	}
	v := req.Release
	v.PublishedBy = p.SubjectID
	v.PublishedAt = s.now().UTC()
	if v.Validate() != nil {
		return Release{}, ErrInvalid
	}
	return s.repository.PublishRelease(ctx, v)
}
func (s *Service) ListReleases(ctx context.Context, p identity.Principal) ([]Release, error) {
	if p.SubjectID == "" {
		return nil, ErrForbidden
	}
	return s.repository.ListReleases(ctx)
}

type SaveSourceProfileRequest struct {
	Profile          SourceProfile `json:"profile"`
	ExpectedRevision uint64        `json:"expectedRevision"`
}

func (s *Service) SaveSourceProfile(ctx context.Context, p identity.Principal, req SaveSourceProfileRequest) (SourceProfile, error) {
	if !p.HasRole(identity.RoleSystemAdmin) {
		return SourceProfile{}, ErrForbidden
	}
	v := req.Profile
	v.Name = strings.TrimSpace(v.Name)
	v.Endpoints = cloneEndpoints(v.Endpoints)
	v.Revision = 0
	v.UpdatedBy = p.SubjectID
	v.UpdatedAt = s.now().UTC()
	if v.Validate() != nil {
		return SourceProfile{}, ErrInvalid
	}
	return s.repository.SaveSourceProfile(ctx, v, req.ExpectedRevision)
}
func (s *Service) ListSourceProfiles(ctx context.Context, p identity.Principal) ([]SourceProfile, error) {
	if p.SubjectID == "" {
		return nil, ErrForbidden
	}
	return s.repository.ListSourceProfiles(ctx)
}

type SavePolicyRequest struct {
	Policy           WorkspacePolicy `json:"policy"`
	ExpectedRevision uint64          `json:"expectedRevision"`
}

func (s *Service) SavePolicy(ctx context.Context, p identity.Principal, req SavePolicyRequest) (WorkspacePolicy, error) {
	if !canManageWorkspace(p, req.Policy.WorkspaceID) {
		return WorkspacePolicy{}, ErrForbidden
	}
	v := clonePolicy(req.Policy)
	sort.Strings(v.AllowedReleaseIDs)
	v.Revision = 0
	v.UpdatedBy = p.SubjectID
	v.UpdatedAt = s.now().UTC()
	if v.Validate() != nil {
		return WorkspacePolicy{}, ErrInvalid
	}
	profile, err := s.repository.GetSourceProfile(ctx, v.SourceProfileID)
	if err != nil || profile.Validate() != nil {
		return WorkspacePolicy{}, ErrInvalid
	}
	for kind, id := range v.Defaults {
		release, e := s.repository.GetRelease(ctx, id)
		if e != nil || release.Kind != kind {
			return WorkspacePolicy{}, ErrInvalid
		}
	}
	return s.repository.SavePolicy(ctx, v, req.ExpectedRevision)
}
func (s *Service) GetPolicy(ctx context.Context, p identity.Principal, workspaceID string) (WorkspacePolicy, error) {
	if !p.HasRole(identity.RoleSystemAdmin) && !p.CanAccessWorkspace(workspaceID) {
		return WorkspacePolicy{}, ErrForbidden
	}
	return s.repository.GetPolicy(ctx, workspaceID)
}

type ResolveRequest struct {
	WorkspaceID, RepositoryRevision, Platform, RunnerImageDigest string
	Files                                                        map[string][]byte
}

func (s *Service) Resolve(ctx context.Context, req ResolveRequest) (Lock, error) {
	if !idPattern.MatchString(req.WorkspaceID) || !commitPattern.MatchString(req.RepositoryRevision) || !platformPattern.MatchString(req.Platform) || !digestPattern.MatchString(req.RunnerImageDigest) {
		return Lock{}, ErrInvalid
	}
	policy, err := s.repository.GetPolicy(ctx, req.WorkspaceID)
	if err != nil {
		return Lock{}, err
	}
	profile, err := s.repository.GetSourceProfile(ctx, policy.SourceProfileID)
	if err != nil {
		return Lock{}, err
	}
	requirements, err := Detect(req.Files)
	if err != nil {
		return Lock{}, err
	}
	allowed := map[string]struct{}{}
	for _, id := range policy.AllowedReleaseIDs {
		allowed[id] = struct{}{}
	}
	releases, err := s.repository.ListReleases(ctx)
	if err != nil {
		return Lock{}, err
	}
	byKind := map[Kind][]Release{}
	for _, release := range releases {
		if _, ok := allowed[release.ID]; ok && release.Platform == req.Platform && release.RunnerImageDigest == req.RunnerImageDigest {
			byKind[release.Kind] = append(byKind[release.Kind], release)
		}
	}
	components := make([]Component, 0, len(orderedKinds))
	for _, kind := range orderedKinds {
		requested := requirements.Versions[kind]
		var selected Release
		if requested == "" {
			selected, err = s.repository.GetRelease(ctx, policy.Defaults[kind])
			if err != nil || selected.Kind != kind || selected.Platform != req.Platform || selected.RunnerImageDigest != req.RunnerImageDigest {
				return Lock{}, noMatch(kind, "workspace_default", "default_release_incompatible", byKind[kind])
			}
		} else {
			for _, candidate := range byKind[kind] {
				if matchesVersion(kind, requested, candidate.Version) {
					if selected.ID != "" {
						return Lock{}, noMatch(kind, requested, "ambiguous_approved_versions", byKind[kind])
					}
					selected = candidate
				}
			}
			if selected.ID == "" {
				return Lock{}, noMatch(kind, requested, "version_unavailable", byKind[kind])
			}
		}
		components = append(components, Component{Kind: kind, ReleaseID: selected.ID, Version: selected.Version, Platform: selected.Platform, RunnerImageDigest: selected.RunnerImageDigest, Activation: cloneMap(selected.Activation)})
	}
	lock := Lock{SchemaVersion: LockSchemaVersion, RepositoryRevision: req.RepositoryRevision, PolicyRevision: policy.Revision, Platform: req.Platform, Inputs: requirements.Inputs, Components: components, SourceProfile: FrozenSourceProfile{ID: profile.ID, Revision: profile.Revision, Endpoints: cloneEndpoints(profile.Endpoints), PublicFallback: profile.PublicFallback, CredentialRef: profile.CredentialRef, CARef: profile.CARef}}
	if err := lock.Validate(); err != nil {
		return Lock{}, err
	}
	return lock, nil
}
func matchesVersion(kind Kind, requested, exact string) bool {
	// go.mod 的 go 指令是最低版本；toolchain 是建议版本，也允许使用更高的已批准版本。
	// 例如 go 1.25.0 → Go 1.26.5；最终 Lock 仍冻结唯一批准 Release 的精确版本与镜像摘要。
	if kind == Go {
		minimum, candidate := "go"+requested, "go"+exact
		return version.IsValid(minimum) && version.IsValid(candidate) && version.Compare(candidate, minimum) >= 0
	}
	if requested == exact {
		return true
	}
	if kind == Java && !strings.Contains(requested, ".") {
		return strings.HasPrefix(exact, requested+".")
	}
	return strings.HasPrefix(exact, requested+".")
}

// noMatch 只附带受校验的版本和固定原因码，不输出仓库正文、依赖源或凭据。
func noMatch(kind Kind, requested, reason string, candidates []Release) error {
	versions := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		versions = append(versions, candidate.Version)
	}
	sort.Strings(versions)
	if len(versions) > 8 {
		versions = append(versions[:8], "...")
	}
	return fmt.Errorf("%w: kind=%s required=%s reason=%s compatibleApprovedVersions=[%s]", ErrNoMatch, kind, requested, reason, strings.Join(versions, ","))
}

func canManageWorkspace(p identity.Principal, id string) bool {
	if p.HasRole(identity.RoleSystemAdmin) {
		return true
	}
	for _, m := range p.Memberships {
		if m.WorkspaceID == id && m.Role == identity.WorkspaceAdmin {
			return true
		}
	}
	return p.HasRole(identity.RoleWorkspaceAdmin) && p.CanAccessWorkspace(id)
}

// Bootstrap installs a deployment-owned OSS baseline without overwriting
// administrator resources. Workspaces receive a policy lazily.
func (s *Service) Bootstrap(ctx context.Context, releases []Release, profile SourceProfile) error {
	p := identity.Principal{SubjectID: "bootstrap", Roles: []identity.Role{identity.RoleSystemAdmin}}
	for _, release := range releases {
		if _, err := s.repository.GetRelease(ctx, release.ID); errors.Is(err, ErrNotFound) {
			if _, err = s.PublishRelease(ctx, p, PublishReleaseRequest{Release: release}); err != nil && !errors.Is(err, ErrReleaseExists) {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	if _, err := s.repository.GetSourceProfile(ctx, profile.ID); errors.Is(err, ErrNotFound) {
		if _, err = s.SaveSourceProfile(ctx, p, SaveSourceProfileRequest{Profile: profile}); err != nil && !errors.Is(err, ErrRevisionConflict) {
			return err
		}
	} else if err != nil {
		return err
	}
	return nil
}
func (s *Service) EnsureWorkspacePolicy(ctx context.Context, workspaceID string, releases []Release, profileID string) (WorkspacePolicy, error) {
	current, currentErr := s.repository.GetPolicy(ctx, workspaceID)
	if currentErr != nil && !errors.Is(currentErr, ErrNotFound) {
		return WorkspacePolicy{}, currentErr
	}
	allowed := make([]string, 0, len(releases))
	defaults := map[Kind]string{}
	for _, release := range releases {
		allowed = append(allowed, release.ID)
		defaults[release.Kind] = release.ID
	}
	p := identity.Principal{SubjectID: "bootstrap", Roles: []identity.Role{identity.RoleSystemAdmin}}
	sort.Strings(allowed)
	desired := WorkspacePolicy{WorkspaceID: workspaceID, AllowedReleaseIDs: allowed, Defaults: defaults, SourceProfileID: profileID}
	if currentErr == nil {
		// Deployment-owned defaults follow a newly built digest-pinned Runner;
		// administrator-managed policies never move implicitly.
		if current.UpdatedBy != "bootstrap" {
			return current, nil
		}
		// 预检和最终冻结会读取同一基线；配置未变化时不制造新的策略 revision。
		if current.SourceProfileID == desired.SourceProfileID && slices.Equal(current.AllowedReleaseIDs, desired.AllowedReleaseIDs) && maps.Equal(current.Defaults, desired.Defaults) {
			return current, nil
		}
		return s.SavePolicy(ctx, p, SavePolicyRequest{Policy: desired, ExpectedRevision: current.Revision})
	}
	return s.SavePolicy(ctx, p, SavePolicyRequest{Policy: desired})
}

func clonePolicy(v WorkspacePolicy) WorkspacePolicy {
	v.AllowedReleaseIDs = append([]string(nil), v.AllowedReleaseIDs...)
	v.Defaults = maps.Clone(v.Defaults)
	return v
}
