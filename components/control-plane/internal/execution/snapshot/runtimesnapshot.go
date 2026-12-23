// Package runtimesnapshot captures and restores the explicitly whitelisted,
// durable portion of an Agent Runtime. It intentionally has no Sandbox or OSS
// dependency; production adapters can satisfy BlobStore and Catalog.
package runtimesnapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const ManifestVersion = 1

var (
	ErrNotFound = errors.New("runtime snapshot record not found")
	ErrInvalid  = errors.New("invalid runtime snapshot")
)

type SnapshotStatus string

const (
	SnapshotPending     SnapshotStatus = "pending"
	SnapshotUploading   SnapshotStatus = "uploading"
	SnapshotReady       SnapshotStatus = "ready"
	SnapshotFailed      SnapshotStatus = "failed"
	SnapshotSoftDeleted SnapshotStatus = "soft_deleted"
)

type Limits struct {
	MaxFiles      int
	MaxFileBytes  int64
	MaxTotalBytes int64
}

func (limits Limits) normalized() Limits {
	if limits.MaxFiles <= 0 {
		limits.MaxFiles = 1_000
	}
	if limits.MaxFileBytes <= 0 {
		limits.MaxFileBytes = 64 << 20
	}
	if limits.MaxTotalBytes <= 0 {
		limits.MaxTotalBytes = 1 << 30
	}
	return limits
}

type Manifest struct {
	Version             int             `json:"version"`
	TaskID              string          `json:"taskId"`
	RuntimeGeneration   int             `json:"runtimeGeneration"`
	ExecutionGeneration int             `json:"executionGeneration"`
	CreatedAt           time.Time       `json:"createdAt"`
	Entries             []ManifestEntry `json:"entries"`
}

type ManifestEntry struct {
	Path   string      `json:"path"`
	SHA256 string      `json:"sha256"`
	Size   int64       `json:"size"`
	Mode   fs.FileMode `json:"mode"`
}

type SnapshotRecord struct {
	ID             string         `json:"id"`
	Manifest       Manifest       `json:"manifest"`
	ManifestSHA256 string         `json:"manifestSha256,omitempty"`
	Status         SnapshotStatus `json:"status"`
	Failure        string         `json:"failure,omitempty"`
	CreatedAt      time.Time      `json:"createdAt"`
	UpdatedAt      time.Time      `json:"updatedAt"`
}

func (record SnapshotRecord) Clone() SnapshotRecord {
	record.Manifest.Entries = append([]ManifestEntry(nil), record.Manifest.Entries...)
	return record
}

type CaptureRequest struct {
	SnapshotID          string
	TaskID              string
	RuntimeGeneration   int
	ExecutionGeneration int
	RootDir             string
	// Paths are files relative to RootDir. Capture deliberately does not walk
	// a directory implicitly: callers own the restore whitelist.
	Paths     []string
	CreatedAt time.Time
}

type BlobStore interface {
	Put(context.Context, string, []byte) error
	Get(context.Context, string) ([]byte, error)
	Exists(context.Context, string) (bool, error)
	Delete(context.Context, string) error
}

type Catalog interface {
	Put(context.Context, SnapshotRecord) error
	Get(context.Context, string) (SnapshotRecord, bool, error)
	List(context.Context, string) ([]SnapshotRecord, error)
	SoftDelete(context.Context, string) error
}

type Service struct {
	blobs   BlobStore
	catalog Catalog
	limits  Limits
	now     func() time.Time
}

func NewService(blobs BlobStore, catalog Catalog, limits Limits) *Service {
	return &Service{blobs: blobs, catalog: catalog, limits: limits.normalized(), now: time.Now}
}

func (service *Service) Capture(ctx context.Context, request CaptureRequest) (record SnapshotRecord, err error) {
	if service.blobs == nil || service.catalog == nil {
		return record, fmt.Errorf("%w: blob store and catalog are required", ErrInvalid)
	}
	manifest, files, err := collect(request, service.limits)
	if err != nil {
		return record, err
	}
	createdAt := request.CreatedAt
	if createdAt.IsZero() {
		createdAt = service.now().UTC()
	}
	manifest.CreatedAt = createdAt
	record = SnapshotRecord{ID: request.SnapshotID, Manifest: manifest, Status: SnapshotPending, CreatedAt: createdAt, UpdatedAt: createdAt}
	if err := service.catalog.Put(ctx, record); err != nil {
		return record, fmt.Errorf("record pending snapshot: %w", err)
	}
	setFailed := func(cause error) (SnapshotRecord, error) {
		record.Status = SnapshotFailed
		record.Failure = cause.Error()
		record.UpdatedAt = service.now().UTC()
		if catalogErr := service.catalog.Put(ctx, record); catalogErr != nil {
			return record, errors.Join(cause, fmt.Errorf("record failed snapshot: %w", catalogErr))
		}
		return record, cause
	}
	record.Status = SnapshotUploading
	record.UpdatedAt = service.now().UTC()
	if err := service.catalog.Put(ctx, record); err != nil {
		return setFailed(fmt.Errorf("record uploading snapshot: %w", err))
	}
	for _, file := range files {
		if err := service.putAndVerify(ctx, file.entry.SHA256, file.content); err != nil {
			return setFailed(fmt.Errorf("capture %s: %w", file.entry.Path, err))
		}
	}
	manifestBytes, err := marshalManifest(manifest)
	if err != nil {
		return setFailed(err)
	}
	record.ManifestSHA256 = SHA256(manifestBytes)
	if err := service.putAndVerify(ctx, record.ManifestSHA256, manifestBytes); err != nil {
		return setFailed(fmt.Errorf("capture manifest: %w", err))
	}
	record.Status = SnapshotReady
	record.Failure = ""
	record.UpdatedAt = service.now().UTC()
	if err := service.catalog.Put(ctx, record); err != nil {
		return setFailed(fmt.Errorf("record ready snapshot: %w", err))
	}
	return record.Clone(), nil
}

// VerifyReady verifies the catalog state, manifest blob, and every declared
// content blob before a caller destroys the live Runtime.
func (service *Service) VerifyReady(ctx context.Context, snapshotID string) (SnapshotRecord, error) {
	if service.blobs == nil || service.catalog == nil {
		return SnapshotRecord{}, fmt.Errorf("%w: blob store and catalog are required", ErrInvalid)
	}
	record, found, err := service.catalog.Get(ctx, snapshotID)
	if err != nil {
		return SnapshotRecord{}, fmt.Errorf("get snapshot record: %w", err)
	}
	if !found {
		return SnapshotRecord{}, ErrNotFound
	}
	if record.Status != SnapshotReady {
		return record, fmt.Errorf("%w: snapshot %q is %s", ErrInvalid, snapshotID, record.Status)
	}
	if err := verifyManifest(record.Manifest); err != nil {
		return record, err
	}
	manifestBytes, err := service.readVerified(ctx, record.ManifestSHA256)
	if err != nil {
		return record, fmt.Errorf("verify manifest blob: %w", err)
	}
	var storedManifest Manifest
	if err := json.Unmarshal(manifestBytes, &storedManifest); err != nil || !manifestsEqual(storedManifest, record.Manifest) {
		if err != nil {
			return record, fmt.Errorf("decode manifest blob: %w", err)
		}
		return record, fmt.Errorf("%w: manifest blob differs from catalog", ErrInvalid)
	}
	for _, entry := range record.Manifest.Entries {
		if _, err := service.readVerified(ctx, entry.SHA256); err != nil {
			return record, fmt.Errorf("verify %s: %w", entry.Path, err)
		}
	}
	return record.Clone(), nil
}

func (service *Service) Restore(ctx context.Context, snapshotID, destinationRoot string) (Manifest, error) {
	record, err := service.VerifyReady(ctx, snapshotID)
	if err != nil {
		return Manifest{}, err
	}
	if strings.TrimSpace(destinationRoot) == "" {
		return Manifest{}, fmt.Errorf("%w: restore destination is required", ErrInvalid)
	}
	if err := ensureEmptyDestination(destinationRoot); err != nil {
		return Manifest{}, err
	}
	for _, entry := range record.Manifest.Entries {
		relative, err := cleanRelativePath(entry.Path)
		if err != nil {
			return Manifest{}, err
		}
		content, err := service.readVerified(ctx, entry.SHA256)
		if err != nil {
			return Manifest{}, fmt.Errorf("restore %s: %w", entry.Path, err)
		}
		if int64(len(content)) != entry.Size {
			return Manifest{}, fmt.Errorf("%w: restore %s size differs", ErrInvalid, entry.Path)
		}
		path := filepath.Join(destinationRoot, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return Manifest{}, fmt.Errorf("create restore directory: %w", err)
		}
		if err := os.WriteFile(path, content, entry.Mode.Perm()); err != nil {
			return Manifest{}, fmt.Errorf("write restored %s: %w", entry.Path, err)
		}
		if err := os.Chmod(path, entry.Mode.Perm()); err != nil {
			return Manifest{}, fmt.Errorf("set restored %s mode: %w", entry.Path, err)
		}
	}
	return record.Manifest, nil
}

// ListReady returns the newest first Ready snapshots for one task. Every
// returned record is fully verified, so callers never offer an incomplete or
// corrupt restore point to users.
func (service *Service) ListReady(ctx context.Context, taskID string) ([]SnapshotRecord, error) {
	if service.catalog == nil || strings.TrimSpace(taskID) == "" {
		return nil, fmt.Errorf("%w: catalog and task ID are required", ErrInvalid)
	}
	records, err := service.catalog.List(ctx, taskID)
	if err != nil {
		return nil, err
	}
	ready := make([]SnapshotRecord, 0, len(records))
	for _, record := range records {
		if record.Status != SnapshotReady || record.Manifest.TaskID != taskID {
			continue
		}
		verified, verifyErr := service.VerifyReady(ctx, record.ID)
		if verifyErr != nil {
			return nil, fmt.Errorf("verify listed snapshot %q: %w", record.ID, verifyErr)
		}
		ready = append(ready, verified)
	}
	return ready, nil
}

func (service *Service) putAndVerify(ctx context.Context, digest string, content []byte) error {
	if SHA256(content) != digest {
		return fmt.Errorf("%w: input digest does not match content", ErrInvalid)
	}
	if err := service.blobs.Put(ctx, digest, content); err != nil {
		return err
	}
	_, err := service.readVerified(ctx, digest)
	return err
}

func (service *Service) readVerified(ctx context.Context, digest string) ([]byte, error) {
	if !validDigest(digest) {
		return nil, fmt.Errorf("%w: invalid sha256", ErrInvalid)
	}
	exists, err := service.blobs.Exists(ctx, digest)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	content, err := service.blobs.Get(ctx, digest)
	if err != nil {
		return nil, err
	}
	if SHA256(content) != digest {
		return nil, fmt.Errorf("%w: blob sha256 does not match requested digest", ErrInvalid)
	}
	return content, nil
}

type collectedFile struct {
	entry   ManifestEntry
	content []byte
}

func collect(request CaptureRequest, limits Limits) (Manifest, []collectedFile, error) {
	if strings.TrimSpace(request.SnapshotID) == "" || strings.TrimSpace(request.TaskID) == "" || request.RuntimeGeneration < 1 || request.ExecutionGeneration < 1 || strings.TrimSpace(request.RootDir) == "" {
		return Manifest{}, nil, fmt.Errorf("%w: snapshot ID, task ID, positive generations, and root directory are required", ErrInvalid)
	}
	if len(request.Paths) == 0 || len(request.Paths) > limits.MaxFiles {
		return Manifest{}, nil, fmt.Errorf("%w: whitelist must contain 1 to %d files", ErrInvalid, limits.MaxFiles)
	}
	root, err := filepath.Abs(request.RootDir)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("resolve snapshot root: %w", err)
	}
	files := make([]collectedFile, 0, len(request.Paths))
	seen := make(map[string]struct{}, len(request.Paths))
	var total int64
	for _, requested := range request.Paths {
		relative, err := cleanRelativePath(requested)
		if err != nil {
			return Manifest{}, nil, err
		}
		if _, exists := seen[relative]; exists {
			return Manifest{}, nil, fmt.Errorf("%w: duplicate whitelist path %q", ErrInvalid, relative)
		}
		seen[relative] = struct{}{}
		path := filepath.Join(root, filepath.FromSlash(relative))
		if err := rejectSymlinkComponents(root, relative); err != nil {
			return Manifest{}, nil, err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("inspect %s: %w", relative, err)
		}
		if !info.Mode().IsRegular() {
			return Manifest{}, nil, fmt.Errorf("%w: %s is not a regular file", ErrInvalid, relative)
		}
		if info.Size() > limits.MaxFileBytes {
			return Manifest{}, nil, fmt.Errorf("%w: %s exceeds max file size", ErrInvalid, relative)
		}
		total += info.Size()
		if total > limits.MaxTotalBytes {
			return Manifest{}, nil, fmt.Errorf("%w: snapshot exceeds max total size", ErrInvalid)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("read %s: %w", relative, err)
		}
		if int64(len(content)) != info.Size() {
			return Manifest{}, nil, fmt.Errorf("%w: %s changed while capturing", ErrInvalid, relative)
		}
		files = append(files, collectedFile{entry: ManifestEntry{Path: relative, SHA256: SHA256(content), Size: int64(len(content)), Mode: info.Mode().Perm()}, content: content})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].entry.Path < files[j].entry.Path })
	entries := make([]ManifestEntry, len(files))
	for index := range files {
		entries[index] = files[index].entry
	}
	return Manifest{Version: ManifestVersion, TaskID: request.TaskID, RuntimeGeneration: request.RuntimeGeneration, ExecutionGeneration: request.ExecutionGeneration, Entries: entries}, files, nil
}

func rejectSymlinkComponents(root, relative string) error {
	current := root
	parts := strings.Split(filepath.FromSlash(relative), string(filepath.Separator))
	for index, part := range parts {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return fmt.Errorf("inspect %s: %w", relative, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s traverses a symlink", ErrInvalid, relative)
		}
		if index < len(parts)-1 && !info.IsDir() {
			return fmt.Errorf("%w: %s has a non-directory parent", ErrInvalid, relative)
		}
	}
	return nil
}

func verifyManifest(manifest Manifest) error {
	if manifest.Version != ManifestVersion || strings.TrimSpace(manifest.TaskID) == "" || manifest.RuntimeGeneration < 1 || manifest.ExecutionGeneration < 1 || manifest.CreatedAt.IsZero() {
		return fmt.Errorf("%w: invalid manifest header", ErrInvalid)
	}
	if len(manifest.Entries) == 0 {
		return fmt.Errorf("%w: manifest has no entries", ErrInvalid)
	}
	last := ""
	for _, entry := range manifest.Entries {
		path, err := cleanRelativePath(entry.Path)
		if err != nil || path != entry.Path || entry.Size < 0 || entry.Mode&^fs.FileMode(0o777) != 0 || !validDigest(entry.SHA256) || entry.Path <= last {
			return fmt.Errorf("%w: invalid manifest entry %q", ErrInvalid, entry.Path)
		}
		last = entry.Path
	}
	return nil
}

func marshalManifest(manifest Manifest) ([]byte, error) {
	if err := verifyManifest(manifest); err != nil {
		return nil, err
	}
	return json.Marshal(manifest)
}

func manifestsEqual(left, right Manifest) bool {
	if left.Version != right.Version || left.TaskID != right.TaskID || left.RuntimeGeneration != right.RuntimeGeneration || left.ExecutionGeneration != right.ExecutionGeneration || !left.CreatedAt.Equal(right.CreatedAt) || len(left.Entries) != len(right.Entries) {
		return false
	}
	for index := range left.Entries {
		if left.Entries[index] != right.Entries[index] {
			return false
		}
	}
	return true
}

func cleanRelativePath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" || strings.Contains(path, "\\") || filepath.IsAbs(path) {
		return "", fmt.Errorf("%w: path must be a relative slash-separated file path", ErrInvalid)
	}
	cleaned := filepath.ToSlash(filepath.Clean(path))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", fmt.Errorf("%w: path traversal", ErrInvalid)
	}
	return cleaned, nil
}

func ensureEmptyDestination(destination string) error {
	info, err := os.Stat(destination)
	if errors.Is(err, os.ErrNotExist) {
		return os.MkdirAll(destination, 0o755)
	}
	if err != nil {
		return fmt.Errorf("inspect restore destination: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: restore destination is not a directory", ErrInvalid)
	}
	entries, err := os.ReadDir(destination)
	if err != nil {
		return fmt.Errorf("read restore destination: %w", err)
	}
	if len(entries) != 0 {
		return fmt.Errorf("%w: restore destination must be empty", ErrInvalid)
	}
	return nil
}

func SHA256(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

var (
	ValidDigest         = validDigest
	SortSnapshotRecords = sortSnapshotRecords
)

type FilesystemStore struct {
	root string
	mu   sync.Mutex
}

func NewFilesystemStore(root string) (*FilesystemStore, error) {
	if strings.TrimSpace(root) == "" {
		return nil, fmt.Errorf("%w: blob root is required", ErrInvalid)
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve blob root: %w", err)
	}
	if err := os.MkdirAll(absolute, 0o700); err != nil {
		return nil, fmt.Errorf("create blob root: %w", err)
	}
	return &FilesystemStore{root: absolute}, nil
}

func (store *FilesystemStore) Put(ctx context.Context, digest string, content []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validDigest(digest) || SHA256(content) != digest {
		return fmt.Errorf("%w: blob digest does not match content", ErrInvalid)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	path := store.path(digest)
	if existing, err := os.ReadFile(path); err == nil {
		if SHA256(existing) != digest || string(existing) != string(content) {
			return fmt.Errorf("%w: existing blob differs", ErrInvalid)
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read existing blob: %w", err)
	}
	temporary, err := os.CreateTemp(store.root, ".blob-*")
	if err != nil {
		return fmt.Errorf("create blob temp file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err == nil {
		_, err = temporary.Write(content)
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return fmt.Errorf("write blob temp file: %w", err)
	}
	stored, err := os.ReadFile(temporaryPath)
	if err != nil || SHA256(stored) != digest {
		if err != nil {
			return fmt.Errorf("verify blob temp file: %w", err)
		}
		return fmt.Errorf("%w: blob temp file digest mismatch", ErrInvalid)
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("commit blob: %w", err)
	}
	return nil
}

func (store *FilesystemStore) Get(ctx context.Context, digest string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !validDigest(digest) {
		return nil, fmt.Errorf("%w: invalid sha256", ErrInvalid)
	}
	content, err := os.ReadFile(store.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if SHA256(content) != digest {
		return nil, fmt.Errorf("%w: stored blob digest mismatch", ErrInvalid)
	}
	return content, nil
}

func (store *FilesystemStore) Exists(ctx context.Context, digest string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !validDigest(digest) {
		return false, fmt.Errorf("%w: invalid sha256", ErrInvalid)
	}
	info, err := os.Stat(store.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return info.Mode().IsRegular(), nil
}

func (store *FilesystemStore) Delete(ctx context.Context, digest string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !validDigest(digest) {
		return fmt.Errorf("%w: invalid sha256", ErrInvalid)
	}
	err := os.Remove(store.path(digest))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (store *FilesystemStore) path(digest string) string { return filepath.Join(store.root, digest) }

func sortSnapshotRecords(records []SnapshotRecord) {
	sort.Slice(records, func(left, right int) bool {
		if records[left].CreatedAt.Equal(records[right].CreatedAt) {
			return records[left].ID < records[right].ID
		}
		return records[left].CreatedAt.After(records[right].CreatedAt)
	})
}
