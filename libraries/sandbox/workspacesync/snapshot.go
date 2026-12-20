package workspacesync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

func NewSnapshotEngine(blobs transcriptstore.BlobSink) *SyncEngine {
	e := NewSyncEngine(blobs)
	e.immutable = true
	return e
}

func (e *SyncEngine) SyncGitSnapshot(
	ctx context.Context,
	scope TenantScope,
	activeIncarnation, writerIncarnation uint64,
	prev *CheckpointManifest,
	files []LocalFile,
	revision string,
	deletedPaths []string,
) (SyncResult, error) {
	if !e.immutable || !ValidGitObjectID(revision) {
		return SyncResult{}, ErrInvalidPath
	}
	if err := validateGitSnapshotInput(files, deletedPaths); err != nil {
		return SyncResult{}, err
	}
	normalized := normalizeSnapshotScope(scope)
	manifest := CheckpointManifest{Scope: &normalized, GitRevision: revision, DeletedPaths: slices.Clone(deletedPaths)}
	slices.Sort(manifest.DeletedPaths)
	return e.syncIncremental(ctx, scope, activeIncarnation, writerIncarnation, prev, files, manifest)
}

func validateGitSnapshotInput(files []LocalFile, deletedPaths []string) error {
	seen := make(map[string]bool, len(files)+len(deletedPaths))
	for _, file := range files {
		if IsExcludedWorkspacePath(file.RelPath) {
			continue
		}
		if seen[file.RelPath] || !validGitSnapshotPath(file.RelPath) {
			return ErrInvalidPath
		}
		seen[file.RelPath] = true
	}
	for _, deleted := range deletedPaths {
		if seen[deleted] || !validGitSnapshotPath(deleted) {
			return ErrInvalidPath
		}
		seen[deleted] = true
	}
	return nil
}

func fileKey(scope TenantScope, layer Layer, rel, digest string, immutable bool) (string, error) {
	legacy, err := scope.ObjectKey(layer, rel)
	if err != nil || !immutable {
		return legacy, err
	}
	clean, err := CleanRelativePath(rel)
	if err != nil {
		return "", err
	}
	if len(digest) != sha256.Size*2 {
		return "", ErrDigestMismatch
	}
	if _, err = hex.DecodeString(digest); err != nil {
		return "", ErrDigestMismatch
	}
	return scope.ObjectKey(LayerCheckpoints, "objects/"+digest+"/"+string(layer)+"/"+clean)
}

func (e *SyncEngine) LoadSnapshot(ctx context.Context, scope TenantScope, id, digest string) (*CheckpointManifest, error) {
	if !validSnapshotReference(id, digest) {
		return nil, ErrDigestMismatch
	}
	key, err := scope.ObjectKey(LayerCheckpoints, id+".json")
	if err != nil {
		return nil, err
	}
	raw, err := e.readObject(ctx, key, 4<<20)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != digest {
		return nil, ErrDigestMismatch
	}
	var m CheckpointManifest
	if err = json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	if m.CheckpointID != id {
		return nil, ErrDigestMismatch
	}
	if err = validateSnapshotFiles(scope, m); err != nil {
		return nil, err
	}
	return &m, nil
}

func validateSnapshotFiles(scope TenantScope, m CheckpointManifest) error {
	v3 := strings.HasPrefix(m.CheckpointID, "cp-v3-")
	if !snapshotScopeMatches(scope, m, v3) {
		return ErrInvalidPath
	}
	immutable := v3 || strings.HasPrefix(m.CheckpointID, "cp-v2-")
	seen := make(map[string]bool, len(m.Files)+len(m.DeletedPaths))
	for _, f := range m.Files {
		if seen[f.RelPath] || (v3 && !validGitSnapshotPath(f.RelPath)) {
			return ErrInvalidPath
		}
		if err := validateSnapshotFile(scope, f, immutable); err != nil {
			return err
		}
		seen[f.RelPath] = true
	}
	return validateSnapshotDeletions(m.DeletedPaths, seen)
}

func validateSnapshotDeletions(paths []string, seen map[string]bool) error {
	for _, deleted := range paths {
		if !validGitSnapshotPath(deleted) || seen[deleted] {
			return ErrInvalidPath
		}
		seen[deleted] = true
	}
	return nil
}

func snapshotScopeMatches(scope TenantScope, m CheckpointManifest, v3 bool) bool {
	if v3 {
		return ValidGitObjectID(m.GitRevision) && m.Scope != nil && *m.Scope == normalizeSnapshotScope(scope)
	}
	return m.GitRevision == "" && len(m.DeletedPaths) == 0 && m.Scope == nil
}

func validGitSnapshotPath(rel string) bool {
	clean, err := CleanRelativePath(rel)
	return err == nil && clean == rel && utf8.ValidString(clean) && !IsWorkspaceArchiveExcluded(clean)
}

func validateSnapshotFile(scope TenantScope, f FileEntry, immutable bool) error {
	clean, err := CleanRelativePath(f.RelPath)
	if err != nil || clean != f.RelPath || f.SizeBytes < 0 {
		return ErrInvalidPath
	}
	key, err := fileKey(scope, f.Layer, f.RelPath, f.SHA256, immutable)
	if err != nil {
		return err
	}
	if f.ObjectKey != key {
		return ErrInvalidPath
	}
	return nil
}

func validSnapshotReference(id, digest string) bool {
	legacyNumber := len(id) > 3 && id[3] >= '0' && id[3] <= '9' && strings.HasPrefix(id, "cp-")
	knownVersion := legacyNumber || strings.HasPrefix(id, "cp-v2-") || strings.HasPrefix(id, "cp-v3-")
	return knownVersion && !strings.ContainsAny(id, "/\\") && len(digest) == sha256.Size*2
}

func normalizeSnapshotScope(scope TenantScope) TenantScope {
	return TenantScope{
		OrgID:       strings.TrimSpace(scope.OrgID),
		WorkspaceID: strings.TrimSpace(scope.WorkspaceID),
		UserID:      strings.TrimSpace(scope.UserID),
	}
}

func ValidGitObjectID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func IsWorkspaceArchiveExcluded(rel string) bool {
	if IsExcludedWorkspacePath(rel) {
		return true
	}
	for part := range strings.SplitSeq(rel, "/") {
		if part == ".git" || part == "node_modules" || strings.HasSuffix(part, ".sqlite") ||
			strings.HasSuffix(part, ".sqlite-wal") || strings.HasSuffix(part, ".sqlite-shm") {
			return true
		}
	}
	return false
}
