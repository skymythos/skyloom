package capabilityregistry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

// Registry is the application service. It intentionally contains all
// capability lifecycle semantics while MetadataRepository owns durable state.
// Memory is therefore only a test double; production injects
// PostgresRepository and an independent BlobStore.
type Registry struct {
	metadata MetadataRepository
	blobs    BlobStore
	now      func() time.Time
}

func New(metadata MetadataRepository, blobs BlobStore) (*Registry, error) {
	if metadata == nil || blobs == nil {
		return nil, ErrInvalid
	}
	return &Registry{metadata: metadata, blobs: blobs, now: time.Now}, nil
}

var (
	employeeCultivationSkillNamePattern = regexp.MustCompile(`(?i)^employee-[a-z0-9]+-cultivation-[a-z0-9-]+$`)
	formedEmployeeSkillNamePattern      = regexp.MustCompile(`(?i)^formed-[a-z0-9-]{20,}$`)
	trainedEmployeeSkillNamePattern     = regexp.MustCompile(`(?i)^trained-[a-z0-9]{20,}$`)
	manifestOriginInternalPattern       = regexp.MustCompile(`(?m)^\s*origin:\s*employee_internal(?:\s|$)`)
)

// IsEmployeeInternalSkillName 判断 Skill 名称是否符合员工训练或经验形成自动产出的命名模式。
func IsEmployeeInternalSkillName(name string) bool {
	trimmed := strings.TrimSpace(name)
	return employeeCultivationSkillNamePattern.MatchString(trimmed) || formedEmployeeSkillNamePattern.MatchString(trimmed) || trainedEmployeeSkillNamePattern.MatchString(trimmed)
}

// IsEmployeeInternalSkill 判断能力是否为员工训练或经验形成自动产出的内部 Skill。
func IsEmployeeInternalSkill(c Capability) bool {
	if c.Kind != KindSkill {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(c.Tags["origin"]), "employee_internal") {
		return true
	}
	for _, release := range c.Releases {
		if manifestOriginInternalPattern.MatchString(release.Manifest.Raw) {
			return true
		}
	}
	if c.Draft != nil && manifestOriginInternalPattern.MatchString(c.Draft.Manifest.Raw) {
		return true
	}
	owner := strings.ToLower(strings.TrimSpace(c.Owner))
	if strings.HasPrefix(owner, "employee-") || strings.HasPrefix(owner, "employee:") {
		return true
	}
	return IsEmployeeInternalSkillName(c.Name)
}

func (r *Registry) List(ctx context.Context, principal identity.Principal, request ListRequest) ([]Capability, error) {
	publicOnly := request.WorkspaceID == "__public__"
	if request.WorkspaceID == "" || publicOnly && principal.SubjectID == "" || !publicOnly && !principal.IsPlatformAdmin() && !principal.CanAccessWorkspace(request.WorkspaceID) {
		return nil, ErrForbidden
	}
	if request.Kind != "" && request.Kind != KindSkill && request.Kind != KindMCP {
		return nil, ErrInvalid
	}
	result, err := r.metadata.ListVisible(ctx, request.WorkspaceID, request.Kind)
	if err != nil {
		return nil, err
	}
	visible := result[:0]
	for index := range result {
		copied := &result[index]
		if copied.Deleted || !activeCapabilityIdentity(*copied) || publicOnly && copied.Scope != ScopePublic {
			continue
		}
		if !request.IncludeInternal && IsEmployeeInternalSkill(*copied) {
			continue
		}
		hadReleases := len(copied.Releases) > 0
		if !canEdit(principal, *copied) {
			copied.Draft = nil
		}
		if !request.IncludeDeprecated {
			copied.Releases = activeReleases(copied.Releases)
			if copied.Draft == nil && len(copied.Releases) == 0 && hadReleases {
				continue
			}
		}
		visible = append(visible, *copied)
	}
	result = visible
	sort.Slice(result, func(i, j int) bool {
		if result[i].Kind == result[j].Kind {
			return result[i].Name < result[j].Name
		}
		return result[i].Kind < result[j].Kind
	})
	return result, nil
}

func (r *Registry) SaveDraft(ctx context.Context, principal identity.Principal, request SaveDraftRequest) (Capability, error) {
	if err := validateIdentity(request.Scope, request.WorkspaceID, request.Kind, request.Name); err != nil {
		return Capability{}, err
	}
	manifest, err := parseManifest(request.Manifest)
	if err != nil || manifest.Kind != request.Kind || manifest.Name != request.Name {
		return Capability{}, ErrInvalid
	}
	if !canEditScope(principal, request.Scope, request.WorkspaceID) {
		return Capability{}, ErrForbidden
	}
	var blob *Blob
	if request.BlobBase64 != "" {
		payload, err := base64.StdEncoding.DecodeString(request.BlobBase64)
		if err != nil || int64(len(payload)) > MaxBundleBytes {
			return Capability{}, ErrInvalid
		}
		if request.Kind == KindSkill {
			compiler, compilerErr := skillbundle.New(skillbundle.DefaultLimits)
			if compilerErr != nil {
				return Capability{}, compilerErr
			}
			files, compilerErr := compiler.FilesFromZIP(payload)
			if compilerErr != nil {
				return Capability{}, ErrInvalid
			}
			compiled, compilerErr := compiler.Compile(files)
			if compilerErr != nil || compiled.Metadata.Name != manifest.Name || compiled.Metadata.Version != "" && compiled.Metadata.Version != manifest.Version {
				return Capability{}, ErrInvalid
			}
			payload = compiled.Archive
		}
		stored, err := r.blobs.Put(ctx, bytes.NewReader(payload), MaxBundleBytes)
		if err != nil {
			return Capability{}, err
		}
		blob = &stored
	}
	if request.Kind == KindSkill && blob == nil {
		return Capability{}, ErrInvalid
	}
	key := capabilityKey(request.Scope, request.WorkspaceID, request.Kind, request.Name)
	capability, loadErr := r.metadata.Load(ctx, key)
	if errors.Is(loadErr, ErrNotFound) && request.Kind == KindSkill {
		if existing, findErr := r.managedSkill(ctx, request.Scope, request.WorkspaceID, request.Name); findErr == nil {
			capability, loadErr = existing, nil
		}
	}
	if errors.Is(loadErr, ErrNotFound) {
		if request.ExpectedRevision != 0 {
			return Capability{}, ErrRevisionConflict
		}
		capability = Capability{ID: key, Scope: request.Scope, WorkspaceID: request.WorkspaceID, OwnerUserID: principal.SubjectID, CreatedAt: r.now().UTC(), Kind: request.Kind, Name: request.Name, Tags: map[string]string{}, Releases: []Release{}}
	} else if loadErr != nil {
		return Capability{}, loadErr
	}
	if !canEdit(principal, capability) {
		return Capability{}, ErrForbidden
	}
	current := uint64(0)
	if capability.Draft != nil {
		current = capability.Draft.Revision
	}
	if current != request.ExpectedRevision {
		return Capability{}, ErrRevisionConflict
	}
	currentTag := capability.TagRevision
	capability.DisplayName = strings.TrimSpace(request.DisplayName)
	if capability.DisplayName == "" {
		capability.DisplayName = request.Name
	}
	capability.Owner = manifest.Owner
	r.recordUpdate(&capability, principal)
	capability.Draft = &Draft{DisplayName: capability.DisplayName, Manifest: manifest, Blob: blob, Revision: current + 1, UpdatedAt: capability.UpdatedAt}
	if err := r.metadata.Store(ctx, capability, ExpectedRevisions{Draft: &current, Tag: &currentTag}); err != nil {
		return Capability{}, err
	}
	return capability, nil
}

func (r *Registry) Publish(ctx context.Context, principal identity.Principal, request PublishRequest) (Capability, error) {
	if err := validateIdentity(request.Scope, request.WorkspaceID, request.Kind, request.Name); err != nil || !validVersion(request.Version) {
		return Capability{}, ErrInvalid
	}
	capability, err := r.loadByIdentityOrManagedSkill(ctx, request.Scope, request.WorkspaceID, request.Kind, request.Name)
	if err != nil {
		return Capability{}, err
	}
	if !canEdit(principal, capability) {
		return Capability{}, ErrForbidden
	}
	if capability.Draft == nil {
		return Capability{}, ErrNotFound
	}
	if capability.Draft.Revision != request.ExpectedRevision || (request.UpdateLatest && capability.TagRevision != request.ExpectedTagRevision) {
		return Capability{}, ErrRevisionConflict
	}
	expectedTag := capability.TagRevision
	if capability.Draft.Manifest.Version != request.Version {
		return Capability{}, ErrInvalid
	}
	for _, release := range capability.Releases {
		if release.Version == request.Version {
			return Capability{}, ErrVersionExists
		}
	}
	if capability.Kind == KindSkill && capability.Draft.Blob == nil {
		return Capability{}, ErrInvalid
	}
	manifestHash := sha256.Sum256([]byte(capability.Draft.Manifest.Raw))
	release := Release{Version: request.Version, Manifest: capability.Draft.Manifest, ManifestSHA: hex.EncodeToString(manifestHash[:]), PublishedAt: r.now().UTC()}
	if capability.Draft.Blob != nil {
		release.SHA256, release.Size = capability.Draft.Blob.SHA256, capability.Draft.Blob.Size
	} else {
		release.SHA256 = release.ManifestSHA
	}
	capability.Releases = append([]Release{release}, capability.Releases...)
	capability.Draft = nil
	if request.UpdateLatest {
		capability.Tags["latest"] = request.Version
		capability.Tags["published"] = request.Version
		delete(capability.Tags, "preview")
		capability.TagRevision++
	}
	r.recordUpdate(&capability, principal)
	expectedDraft := request.ExpectedRevision
	if err := r.metadata.Store(ctx, capability, ExpectedRevisions{Draft: &expectedDraft, Tag: &expectedTag}); err != nil {
		return Capability{}, err
	}
	return capability, nil
}

func (r *Registry) Deprecate(ctx context.Context, principal identity.Principal, request MutationRequest) (Capability, error) {
	return r.mutate(ctx, principal, request, false)
}

// Delete removes a Capability from discovery and future resolution while
// retaining immutable Release metadata and blobs for historical Task evidence.
func (r *Registry) Delete(ctx context.Context, principal identity.Principal, request DeleteRequest) error {
	if err := validateIdentity(request.Scope, request.WorkspaceID, request.Kind, request.Name); err != nil {
		return err
	}
	capability, err := r.GetManaged(ctx, principal, request.Scope, request.WorkspaceID, request.Kind, request.Name)
	if err != nil {
		return err
	}
	if !canDeleteContext(ctx, principal, capability) {
		return ErrForbidden
	}
	currentDraft := draftRevision(capability.Draft)
	if currentDraft != request.ExpectedDraftRevision || capability.TagRevision != request.ExpectedTagRevision {
		return ErrRevisionConflict
	}
	if capability.SourceRevision > 0 || capability.Kind == KindSkill && request.SourceRevision > 0 {
		capability.Deleted = true
		capability.Draft = nil
		capability.Tags = map[string]string{}
		capability.TagRevision++
		capability.SourceRevision++
		if request.SourceRevision > capability.SourceRevision {
			capability.SourceRevision = request.SourceRevision
		}
		r.recordUpdate(&capability, principal)
		return r.metadata.Store(ctx, capability, ExpectedRevisions{Draft: &currentDraft, Tag: &request.ExpectedTagRevision})
	}
	if len(capability.Releases) == 0 {
		return r.metadata.Delete(ctx, capability.ID, ExpectedRevisions{Draft: &currentDraft, Tag: &request.ExpectedTagRevision})
	}
	now := r.now().UTC()
	capability.Draft = nil
	capability.Tags = map[string]string{}
	for index := range capability.Releases {
		if capability.Releases[index].YankedAt == nil {
			capability.Releases[index].YankedAt = &now
		}
	}
	capability.TagRevision++
	r.recordUpdate(&capability, principal)
	return r.metadata.Store(ctx, capability, ExpectedRevisions{Draft: &currentDraft, Tag: &request.ExpectedTagRevision})
}

func (r *Registry) loadByIdentityOrManagedSkill(ctx context.Context, scope Scope, workspaceID string, kind Kind, name string) (Capability, error) {
	capability, err := r.metadata.Load(ctx, capabilityKey(scope, workspaceID, kind, name))
	if errors.Is(err, ErrNotFound) && kind == KindSkill {
		return r.managedSkill(ctx, scope, workspaceID, name)
	}
	return capability, err
}

func (r *Registry) Yank(ctx context.Context, principal identity.Principal, request MutationRequest) (Capability, error) {
	return r.mutate(ctx, principal, request, true)
}

func (r *Registry) mutate(ctx context.Context, principal identity.Principal, request MutationRequest, yank bool) (Capability, error) {
	if err := validateIdentity(request.Scope, request.WorkspaceID, request.Kind, request.Name); err != nil || !validVersion(request.Version) {
		return Capability{}, ErrInvalid
	}
	capability, err := r.loadByIdentityOrManagedSkill(ctx, request.Scope, request.WorkspaceID, request.Kind, request.Name)
	if err != nil {
		return Capability{}, err
	}
	if !canEdit(principal, capability) || yank && !canDeleteContext(ctx, principal, capability) {
		return Capability{}, ErrForbidden
	}
	if capability.TagRevision != request.ExpectedTagRevision {
		return Capability{}, ErrRevisionConflict
	}
	var target *Release
	for index := range capability.Releases {
		if capability.Releases[index].Version == request.Version {
			target = &capability.Releases[index]
			break
		}
	}
	if target == nil {
		return Capability{}, ErrNotFound
	}
	now := r.now().UTC()
	if yank {
		target.YankedAt = &now
	} else {
		target.DeprecatedAt = &now
	}
	if yank && capability.Tags["published"] == request.Version {
		delete(capability.Tags, "published")
		for _, candidate := range sortedNewest(capability.Releases) {
			if candidate.YankedAt == nil && !isSavedSnapshotVersion(candidate.Version) {
				capability.Tags["published"] = candidate.Version
				break
			}
		}
	}
	if yank && capability.Tags["latest"] == request.Version {
		delete(capability.Tags, "latest")
		for _, candidate := range sortedNewest(capability.Releases) {
			if candidate.YankedAt == nil {
				capability.Tags["latest"] = candidate.Version
				break
			}
		}
	}
	capability.TagRevision++
	r.recordUpdate(&capability, principal)
	expectedTag, expectedDraft := request.ExpectedTagRevision, draftRevision(capability.Draft)
	if err := r.metadata.Store(ctx, capability, ExpectedRevisions{Draft: &expectedDraft, Tag: &expectedTag}); err != nil {
		return Capability{}, err
	}
	return capability, nil
}

func (r *Registry) Resolve(ctx context.Context, principal identity.Principal, request ResolveRequest) (ResolveResult, error) {
	if request.WorkspaceID == "" || !principal.IsPlatformAdmin() && !principal.CanAccessWorkspace(request.WorkspaceID) || len(request.References) == 0 {
		return ResolveResult{}, ErrInvalid
	}
	result := ResolveResult{Locks: []CapabilityLock{}, Warnings: []string{}}
	selected := map[string]string{}
	for _, reference := range request.References {
		if err := validateReference(reference); err != nil {
			return ResolveResult{}, err
		}
		capability, err := r.visibleCapability(ctx, request.WorkspaceID, reference.Kind, reference.Name)
		if err != nil {
			return ResolveResult{}, fmt.Errorf("%w: %s/%s", err, reference.Kind, reference.Name)
		}
		if capability.Deleted {
			return ResolveResult{}, ErrNotFound
		}
		release, err := findRelease(capability, reference.Version)
		if err != nil {
			return ResolveResult{}, fmt.Errorf("%w: %s/%s@%s", err, reference.Kind, reference.Name, reference.Version)
		}
		if release.YankedAt != nil {
			return ResolveResult{}, ErrYanked
		}
		key := string(reference.Kind) + ":" + reference.Name
		if previous, exists := selected[key]; exists && previous != release.Version {
			return ResolveResult{}, fmt.Errorf("%w: %s resolves to both %s and %s", ErrResolution, key, previous, release.Version)
		}
		selected[key] = release.Version
		if release.DeprecatedAt != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("%s %s is deprecated", reference.Name, release.Version))
		}
		result.Locks = append(result.Locks, CapabilityLock{Kind: reference.Kind, Name: reference.Name, Scope: capability.Scope, WorkspaceID: capability.WorkspaceID, OwnerUserID: capability.OwnerUserID, Version: release.Version, SHA256: release.SHA256, ManifestSHA256: release.ManifestSHA, Reference: reference, RefreshSkillOnRework: reference.Kind == KindSkill && reference.RefreshSkillOnRework})
	}
	return result, nil
}

func (r *Registry) visibleCapability(ctx context.Context, workspaceID string, kind Kind, name string) (Capability, error) {
	value, err := r.visibleCapabilityInScope(ctx, ScopeWorkspace, workspaceID, kind, name)
	if !errors.Is(err, ErrNotFound) {
		return value, err
	}
	return r.visibleCapabilityInScope(ctx, ScopePublic, workspaceID, kind, name)
}

func (r *Registry) visibleCapabilityInScope(ctx context.Context, scope Scope, workspaceID string, kind Kind, name string) (Capability, error) {
	keyWorkspaceID := workspaceID
	if scope == ScopePublic {
		keyWorkspaceID = ""
	}
	value, err := r.metadata.Load(ctx, capabilityKey(scope, keyWorkspaceID, kind, name))
	if err == nil && matchesVisibleCapability(value, scope, workspaceID) {
		return value, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return Capability{}, err
	}
	if kind != KindSkill {
		return Capability{}, ErrNotFound
	}
	return r.managedSkill(ctx, scope, workspaceID, name)
}

func (r *Registry) recordUpdate(value *Capability, principal identity.Principal) {
	value.UpdatedBy, value.UpdatedAt = principal.SubjectID, r.now().UTC()
}
