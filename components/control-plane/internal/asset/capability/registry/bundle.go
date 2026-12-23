package capabilityregistry

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"context"

	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	skillbundle "github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
)

// ReleaseBundleRequest identifies one immutable Skill release as seen from a
// Workspace. CapabilityID is intentionally the registry identity rather than
// a name: the response must never drift to a newer release or a similarly
// named private Skill.
type ReleaseBundleRequest struct {
	WorkspaceID  string `json:"workspaceId"`
	CapabilityID string `json:"capabilityId"`
	Version      string `json:"version"`
}

// ReleaseBundleFile is a safe representation of a Bundle member. Text files
// use Content. Binary files and directories expose metadata only: the Console
// file browser intentionally does not support binary content.
type ReleaseBundleFile struct {
	Path    string `json:"path"`
	Kind    string `json:"kind"`
	Size    int64  `json:"size"`
	Mode    uint32 `json:"mode"`
	Text    bool   `json:"text"`
	Content string `json:"content,omitempty"`
}

// ReleaseBundleSummary is derived by the shared Skill Bundle Compiler after
// the immutable blob is opened. It is deliberately independent of mutable
// Draft state.
type ReleaseBundleSummary struct {
	EntryCount int                  `json:"entryCount"`
	FileCount  int                  `json:"fileCount"`
	TotalBytes int64                `json:"totalBytes"`
	SHA256     string               `json:"sha256"`
	Metadata   skillbundle.Metadata `json:"metadata"`
}

// ReleaseBundle contains the immutable release metadata and its parsed file
// tree. It is only returned for a release visible in the requested Workspace.
type ReleaseBundle struct {
	CapabilityID string               `json:"capabilityId"`
	Scope        Scope                `json:"scope"`
	WorkspaceID  string               `json:"workspaceId,omitempty"`
	Name         string               `json:"name"`
	DisplayName  string               `json:"displayName"`
	Release      Release              `json:"release"`
	Summary      ReleaseBundleSummary `json:"summary"`
	Files        []ReleaseBundleFile  `json:"files"`
}

// InstallableSkillBundle is the complete, compiler-verified source tree for
// one immutable published Skill release. Unlike ReleaseBundle it is a runtime
// value: binary content and executable modes are retained for a Sandbox
// materializer and must never be projected through the Console file browser.
type InstallableSkillBundle struct {
	Name   string             `json:"name"`
	SHA256 string             `json:"sha256"`
	Files  []skillbundle.File `json:"-"`
}

func (r *Registry) GetManaged(ctx context.Context, principal identity.Principal, scope Scope, workspaceID string, kind Kind, name string) (Capability, error) {
	if err := validateIdentity(scope, workspaceID, kind, name); err != nil {
		return Capability{}, err
	}
	capability, err := r.loadManagedCandidate(ctx, scope, workspaceID, kind, name)
	if err != nil {
		return Capability{}, err
	}
	if !canEdit(principal, capability) {
		return Capability{}, ErrForbidden
	}
	return capability, nil
}

func (r *Registry) loadManagedCandidate(ctx context.Context, scope Scope, workspaceID string, kind Kind, name string) (Capability, error) {
	capability, err := r.loadInitialManagedCandidate(ctx, scope, workspaceID, kind, name)
	if err != nil || !capability.Deleted || kind != KindSkill {
		return capability, err
	}
	active, loadErr := r.managedSkill(ctx, scope, workspaceID, name)
	if loadErr == nil {
		return active, nil
	}
	if errors.Is(loadErr, ErrNotFound) {
		return capability, nil
	}
	return Capability{}, loadErr
}

func (r *Registry) loadInitialManagedCandidate(ctx context.Context, scope Scope, workspaceID string, kind Kind, name string) (Capability, error) {
	capability, err := r.metadata.Load(ctx, capabilityKey(scope, workspaceID, kind, name))
	if err == nil && (!activeCapabilityIdentity(capability) || capability.Scope != scope) {
		err = ErrNotFound
	}
	if errors.Is(err, ErrNotFound) && kind == KindSkill && (workspaceID != "" || scope == ScopePublic) {
		return r.managedSkill(ctx, scope, workspaceID, name, true)
	}
	return capability, err
}

// GetReleaseBundle opens one already-published Skill bundle and reparses its
// file tree through the same compiler used at publication and Sandbox
// materialization. The release digest authenticates the original immutable ZIP
// bytes; compiling the tree is an independent structural and safety check.
// It never reads a Draft and always addresses the exact requested version.
func (r *Registry) GetReleaseBundle(ctx context.Context, principal identity.Principal, request ReleaseBundleRequest) (ReleaseBundle, error) {
	capability, release, compiled, err := r.openImmutableSkillBundle(ctx, principal, request, false)
	if err != nil {
		return ReleaseBundle{}, err
	}
	result := ReleaseBundle{
		CapabilityID: capability.ID,
		Scope:        capability.Scope,
		WorkspaceID:  capability.WorkspaceID,
		Name:         capability.Name,
		DisplayName:  capability.DisplayName,
		Release:      release,
		Summary: ReleaseBundleSummary{
			EntryCount: compiled.Report.EntryCount,
			FileCount:  compiled.Report.FileCount,
			TotalBytes: compiled.Report.TotalBytes,
			SHA256:     release.SHA256,
			Metadata:   compiled.Metadata,
		},
		Files: make([]ReleaseBundleFile, 0, len(compiled.Files)),
	}
	for _, file := range compiled.Files {
		item := ReleaseBundleFile{Path: file.Path, Kind: "file", Size: int64(len(file.Content)), Mode: uint32(file.Mode.Perm())}
		if file.Mode.IsDir() {
			item.Kind = "directory"
			result.Files = append(result.Files, item)
			continue
		}
		item.Text = utf8.Valid(file.Content)
		if item.Text {
			item.Content = string(file.Content)
		}
		result.Files = append(result.Files, item)
	}
	return result, nil
}

// GetInstallableSkillBundle returns exactly the published, non-yanked release
// requested by ID and version. It reparses the immutable ZIP through the same
// compiler used when publishing, so callers can materialize the resulting
// files without accepting arbitrary runtime JSON as executable source.
func (r *Registry) GetInstallableSkillBundle(ctx context.Context, principal identity.Principal, request ReleaseBundleRequest) (InstallableSkillBundle, error) {
	capability, release, compiled, err := r.openImmutableSkillBundle(ctx, principal, request, true)
	if err != nil {
		return InstallableSkillBundle{}, err
	}
	return InstallableSkillBundle{Name: capability.Name, SHA256: release.SHA256, Files: cloneSkillBundleFiles(compiled.Files)}, nil
}

func (r *Registry) openImmutableSkillBundle(ctx context.Context, principal identity.Principal, request ReleaseBundleRequest, rejectYanked bool) (Capability, Release, skillbundle.Result, error) {
	capability, release, err := r.loadImmutableRelease(ctx, principal, request, rejectYanked)
	if err != nil {
		return Capability{}, Release{}, skillbundle.Result{}, err
	}
	archive, err := r.readVerifiedArchive(ctx, release)
	if err != nil {
		return Capability{}, Release{}, skillbundle.Result{}, err
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		return Capability{}, Release{}, skillbundle.Result{}, err
	}
	files, err := compiler.FilesFromZIP(archive)
	if err != nil {
		return Capability{}, Release{}, skillbundle.Result{}, fmt.Errorf("%w: parse immutable Skill bundle: %w", ErrCorruptedBundle, err)
	}
	compiled, err := compiler.Compile(files)
	if err != nil {
		return Capability{}, Release{}, skillbundle.Result{}, fmt.Errorf("%w: verify immutable Skill bundle: %w", ErrCorruptedBundle, err)
	}
	return capability, release, compiled, nil
}

func (r *Registry) loadImmutableRelease(ctx context.Context, principal identity.Principal, request ReleaseBundleRequest, rejectYanked bool) (Capability, Release, error) {
	if !validReleaseBundleRequest(r, request) {
		return Capability{}, Release{}, ErrInvalid
	}
	if !principal.IsPlatformAdmin() && !principal.CanAccessWorkspace(request.WorkspaceID) {
		return Capability{}, Release{}, ErrForbidden
	}
	capability, err := r.metadata.Load(ctx, request.CapabilityID)
	if err != nil {
		return Capability{}, Release{}, err
	}
	if !isVisibleSkill(capability, request.WorkspaceID) {
		// A private capability from another Workspace is intentionally
		// indistinguishable from a missing release at this read boundary.
		return Capability{}, Release{}, ErrNotFound
	}
	return selectImmutableRelease(capability, request.Version, rejectYanked)
}

func validReleaseBundleRequest(r *Registry, request ReleaseBundleRequest) bool {
	return r != nil && request.WorkspaceID != "" && request.CapabilityID != "" && validVersion(request.Version)
}

func selectImmutableRelease(capability Capability, version string, rejectYanked bool) (Capability, Release, error) {
	release, found := releaseByVersion(capability.Releases, version)
	if !found || release.SHA256 == "" || release.Size < 0 {
		return Capability{}, Release{}, ErrNotFound
	}
	if rejectYanked && release.YankedAt != nil {
		return Capability{}, Release{}, ErrYanked
	}
	return capability, release, nil
}

func isVisibleSkill(capability Capability, workspaceID string) bool {
	return activeCapabilityIdentity(capability) && capability.Kind == KindSkill &&
		(capability.Scope != ScopeWorkspace || capability.WorkspaceID == workspaceID)
}

func (r *Registry) readVerifiedArchive(ctx context.Context, release Release) ([]byte, error) {
	opened, blob, err := r.blobs.Open(ctx, release.SHA256)
	if err != nil {
		return nil, err
	}
	archive, readErr := io.ReadAll(io.LimitReader(opened, MaxBundleBytes+1))
	closeErr := opened.Close()
	if readErr != nil || closeErr != nil {
		return nil, fmt.Errorf("read immutable Skill bundle: %w", errors.Join(readErr, closeErr))
	}
	archiveSum := sha256.Sum256(archive)
	archiveSHA256 := hex.EncodeToString(archiveSum[:])
	if int64(len(archive)) > MaxBundleBytes || int64(len(archive)) != release.Size || archiveSHA256 != release.SHA256 || blob.SHA256 != release.SHA256 || blob.Size != release.Size {
		return nil, fmt.Errorf("%w: immutable Skill bundle metadata does not match release", ErrCorruptedBundle)
	}
	return archive, nil
}

func cloneSkillBundleFiles(files []skillbundle.File) []skillbundle.File {
	cloned := make([]skillbundle.File, len(files))
	for index, file := range files {
		cloned[index] = skillbundle.File{Path: file.Path, Mode: file.Mode, Content: append([]byte(nil), file.Content...)}
	}
	return cloned
}
