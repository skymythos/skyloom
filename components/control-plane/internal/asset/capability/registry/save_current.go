package capabilityregistry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

// SaveCurrentRequest 用工作区修订号保存当前可用 Skill；版本由内容摘要生成。
type SaveCurrentRequest struct {
	CapabilityID string
	Scope        Scope
	WorkspaceID  string
	// OwnerUserID 与 CreatedAt 由已鉴权的服务端草稿提供，不接收客户端作者声明。
	OwnerUserID      string
	CreatedAt        time.Time
	Name             string
	DisplayName      string
	Owner            string
	Revision         uint64
	Files            []skillbundle.File
	SourceManifest   string
	PreferredVersion string
	MarkPublished    bool
}

// SavedSnapshotVersion 为内容快照生成紧凑的 SemVer 预发布版本号，避免超长摘要触发下游长度上限。
func SavedSnapshotVersion(digest string) string {
	short := strings.TrimSpace(digest)
	if len(short) > 12 {
		short = short[:12]
	}
	return "0.0.0-saved." + short
}

// SaveCurrent 原子保存已校验的运行快照和 latest 引用，保留历史内容与 CAS 边界。
func (r *Registry) SaveCurrent(ctx context.Context, principal identity.Principal, request SaveCurrentRequest) (Capability, error) {
	if !validCurrentRequest(principal, request) {
		return Capability{}, ErrForbidden
	}
	compiled, err := compileCurrent(request)
	if err != nil {
		return Capability{}, err
	}
	value, err := r.currentTarget(ctx, principal, request)
	if err != nil {
		return Capability{}, err
	}
	version := preferredCurrentVersion(value, compiled.SHA256, request.PreferredVersion)
	unchanged, err := currentReplay(value, request, version)
	if err != nil {
		return Capability{}, err
	}
	if unchanged {
		return value, nil
	}
	blob, err := r.blobs.Put(ctx, bytes.NewReader(compiled.Archive), MaxBundleBytes)
	if err != nil {
		return Capability{}, err
	}
	previousDraft, previousTag := draftRevision(value.Draft), value.TagRevision
	value.Scope, value.WorkspaceID = request.Scope, request.WorkspaceID
	value.Deleted = false
	value.DisplayName, value.Owner, value.SourceRevision = request.DisplayName, request.Owner, request.Revision
	internal := isEmployeeInternalRequest(value, request)
	manifest := currentManifest(request, version, internal)
	if _, found := releaseByVersion(value.Releases, version); !found {
		digest := sha256.Sum256([]byte(manifest.Raw))
		value.Releases = append([]Release{{Version: version, SHA256: blob.SHA256, Manifest: manifest, ManifestSHA: hex.EncodeToString(digest[:]), Size: blob.Size, PublishedAt: r.now().UTC()}}, value.Releases...)
	}
	value.Draft = nil
	value.Tags = savedCurrentTags(value.Tags, value.Releases, version, compiled.Metadata.Description, internal, request.MarkPublished)
	value.TagRevision++
	r.recordUpdate(&value, principal)
	if err := r.metadata.Store(ctx, value, ExpectedRevisions{Draft: &previousDraft, Tag: &previousTag}); err != nil {
		return r.confirmCurrentCommit(ctx, value, err)
	}
	return value, nil
}

// confirmCurrentCommit 只恢复已精确持久化的本次写入，防止丢回执被误判为 CAS 拒绝。
func (r *Registry) confirmCurrentCommit(ctx context.Context, intended Capability, writeErr error) (Capability, error) {
	stored, err := r.metadata.Load(ctx, intended.ID)
	if err != nil || stored.SourceRevision != intended.SourceRevision || stored.Deleted != intended.Deleted {
		return Capability{}, writeErr
	}
	expected, err := json.Marshal(currentCommitSnapshot(intended))
	if err != nil {
		return Capability{}, writeErr
	}
	actual, err := json.Marshal(currentCommitSnapshot(stored))
	if err != nil || !bytes.Equal(actual, expected) {
		return Capability{}, writeErr
	}
	return stored, nil
}

// currentCommitSnapshot 归一数据库的微秒时间精度与 Release 查询顺序，其余持久化字段必须一致。
func currentCommitSnapshot(value Capability) Capability {
	value = cloneCapability(&value)
	value.CreatedAt = value.CreatedAt.UTC().Truncate(time.Microsecond)
	value.UpdatedAt = value.UpdatedAt.UTC().Truncate(time.Microsecond)
	for index := range value.Releases {
		release := &value.Releases[index]
		release.PublishedAt = release.PublishedAt.UTC().Truncate(time.Microsecond)
		release.DeprecatedAt = currentCommitTime(release.DeprecatedAt)
		release.YankedAt = currentCommitTime(release.YankedAt)
	}
	sort.Slice(value.Releases, func(i, j int) bool { return value.Releases[i].Version < value.Releases[j].Version })
	return value
}

func currentCommitTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	normalized := value.UTC().Truncate(time.Microsecond)
	return &normalized
}

func (r *Registry) currentTarget(ctx context.Context, principal identity.Principal, request SaveCurrentRequest) (Capability, error) {
	value, err := r.metadata.Load(ctx, request.CapabilityID)
	if errors.Is(err, ErrNotFound) {
		createdAt := request.CreatedAt
		if createdAt.IsZero() {
			createdAt = r.now().UTC()
		}
		return Capability{ID: request.CapabilityID, Scope: request.Scope, WorkspaceID: request.WorkspaceID, OwnerUserID: request.OwnerUserID, CreatedAt: createdAt, Kind: KindSkill, Name: request.Name, Releases: []Release{}, Tags: map[string]string{}}, nil
	}
	if err != nil {
		return Capability{}, err
	}
	if value.Kind != KindSkill || value.Name != request.Name || value.WorkspaceID != "" && value.WorkspaceID != request.WorkspaceID || !canEdit(principal, value) {
		return Capability{}, ErrForbidden
	}
	return value, nil
}

func isEmployeeInternalRequest(value Capability, request SaveCurrentRequest) bool {
	if IsEmployeeInternalSkill(value) || manifestOriginInternalPattern.MatchString(request.SourceManifest) {
		return true
	}
	for _, file := range request.Files {
		if strings.EqualFold(strings.TrimSpace(file.Path), "manifest.yaml") && manifestOriginInternalPattern.Match(file.Content) {
			return true
		}
	}
	return false
}

func currentManifest(request SaveCurrentRequest, version string, internal bool) Manifest {
	raw := fmt.Sprintf("apiVersion: fusion.io/v1alpha1\nkind: Skill\nmetadata:\n  name: %s\n  owner: %q\n  version: %s\n", request.Name, request.Owner, version)
	if internal && !manifestOriginInternalPattern.MatchString(request.SourceManifest) {
		raw += "  origin: employee_internal\n"
	}
	raw += request.SourceManifest
	return Manifest{APIVersion: "fusion.io/v1alpha1", Kind: KindSkill, Name: request.Name, Owner: strings.TrimSpace(request.Owner), Version: version, Raw: raw}
}

func (r *Registry) managedSkill(ctx context.Context, scope Scope, workspaceID, name string, includeDeleted ...bool) (Capability, error) {
	if workspaceID == "" {
		workspaceID = "__public__"
	}
	values, err := r.metadata.ListVisible(ctx, workspaceID, KindSkill)
	if err != nil {
		return Capability{}, err
	}
	var deleted *Capability
	for _, value := range values {
		if !activeCapabilityIdentity(value) || !matchesManagedSkill(value, scope, workspaceID, name) {
			continue
		}
		if value.Deleted {
			copy := value
			deleted = &copy
			continue
		}
		return value, nil
	}
	if len(includeDeleted) > 0 && includeDeleted[0] && deleted != nil {
		return *deleted, nil
	}
	return Capability{}, ErrNotFound
}

func validCurrentRequest(principal identity.Principal, request SaveCurrentRequest) bool {
	return ValidCapabilityID(request.CapabilityID) && request.Revision > 0 && (request.Scope == ScopePublic || request.Scope == ScopeWorkspace) && request.WorkspaceID != "" && principal.CanWriteWorkspace(request.WorkspaceID)
}

func compileCurrent(request SaveCurrentRequest) (skillbundle.Result, error) {
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		return skillbundle.Result{}, err
	}
	compiled, err := compiler.Compile(request.Files)
	if err != nil || compiled.Metadata.Name != request.Name {
		return skillbundle.Result{}, ErrInvalid
	}
	return compiled, nil
}

func currentReplay(value Capability, request SaveCurrentRequest, version string) (bool, error) {
	if request.Revision < value.SourceRevision {
		return false, ErrRevisionConflict
	}
	if request.Revision != value.SourceRevision {
		return false, nil
	}
	if request.MarkPublished && value.Tags["published"] != version {
		return false, nil
	}
	if effectiveSavedVersion(value) != version || value.Scope != request.Scope || value.DisplayName != request.DisplayName {
		return false, ErrRevisionConflict
	}
	return true, nil
}

func matchesManagedSkill(value Capability, scope Scope, workspaceID, name string) bool {
	return value.Name == name && value.Scope == scope && (scope == ScopePublic || value.WorkspaceID == workspaceID)
}

func effectiveSavedVersion(value Capability) string {
	if preview := strings.TrimSpace(value.Tags["preview"]); preview != "" {
		return preview
	}
	return strings.TrimSpace(value.Tags["latest"])
}

func isSavedSnapshotVersion(version string) bool {
	return strings.HasPrefix(strings.TrimSpace(version), "0.0.0-saved.")
}

func latestFormalReleaseVersion(releases []Release) string {
	for _, candidate := range sortedNewest(releases) {
		if candidate.YankedAt == nil && !isSavedSnapshotVersion(candidate.Version) {
			return candidate.Version
		}
	}
	return ""
}

func preferredCurrentVersion(value Capability, digest, preferred string) string {
	version := SavedSnapshotVersion(digest)
	preferred = strings.TrimSpace(preferred)
	if preferred == "" || !validVersion(preferred) {
		return version
	}
	if existing, found := releaseByVersion(value.Releases, preferred); !found || (existing.YankedAt == nil && existing.SHA256 == digest) {
		return preferred
	}
	return version
}

func savedCurrentTags(existing map[string]string, releases []Release, version, description string, internal, markPublished bool) map[string]string {
	tags := make(map[string]string, len(existing)+5)
	for k, v := range existing {
		if k != "latest" && k != "preview" && k != "description" {
			tags[k] = v
		}
	}
	applySavedVersionTags(tags, releases, version, markPublished)
	if internal {
		tags["origin"] = "employee_internal"
	}
	if desc := strings.TrimSpace(description); desc != "" {
		tags["description"] = desc
	}
	return tags
}

func applySavedVersionTags(tags map[string]string, releases []Release, version string, markPublished bool) {
	if markPublished {
		tags["published"] = version
		tags["latest"] = version
		return
	}
	if isSavedSnapshotVersion(version) && tags["published"] != "" {
		if formal := latestFormalReleaseVersion(releases); formal != "" {
			tags["latest"] = formal
			tags["preview"] = version
			return
		}
	}
	tags["latest"] = version
}
