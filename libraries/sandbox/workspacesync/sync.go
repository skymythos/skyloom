package workspacesync

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safeio"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

// FileEntry 记录单个工作区文件在某次检查点中的分层位置、对象键与内容摘要。
type FileEntry struct {
	Layer     Layer  `json:"layer"`
	RelPath   string `json:"relPath"`
	ObjectKey string `json:"objectKey"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"sizeBytes"`
}

// CheckpointManifest 描述一次增量同步生成的不可变检查点清单。
type CheckpointManifest struct {
	ParentID           string       `json:"parentId,omitempty"`
	CheckpointID       string       `json:"checkpointId"`
	SandboxIncarnation uint64       `json:"sandboxIncarnation"`
	CreatedAt          time.Time    `json:"createdAt"`
	Files              []FileEntry  `json:"files"`
	GitRevision        string       `json:"gitRevision,omitempty"`
	DeletedPaths       []string     `json:"deletedPaths,omitempty"`
	Scope              *TenantScope `json:"scope,omitempty"`
}

// LocalFile 表示待增量同步的本地 NVMe 文件快照。
type LocalFile struct {
	Layer   Layer
	RelPath string
	Content []byte
}

// SyncResult 返回增量同步上传与跳过统计以及新检查点清单。
type SyncResult struct {
	Manifest      CheckpointManifest
	UploadedFiles int
	SkippedFiles  int
	ExcludedFiles int
}

// HydrationPlan 将冷唤醒所需文件切分为 1–2 秒立即回水的源码/活跃文件与后台按需懒拉大文件。
type HydrationPlan struct {
	Immediate []FileEntry
	Lazy      []FileEntry
}

// SyncEngine 负责本地 NVMe 与 5 层隔离 S3 之间的 SHA-256 增量同步、检查点裁剪及分层回水。
type SyncEngine struct {
	immutable bool
	blobs     transcriptstore.BlobSink
	now       func() time.Time
}

// NewSyncEngine 使用指定对象存储后端构造增量同步引擎。
func NewSyncEngine(blobs transcriptstore.BlobSink) *SyncEngine {
	if blobs == nil {
		blobs = transcriptstore.NewMemoryBlobSink()
	}
	return &SyncEngine{blobs: blobs, now: time.Now}
}

// SyncIncremental 校验沙箱化身围栏后，仅上传 SHA-256 发生变化且非敏感凭据的文件并写入新检查点清单。
func (e *SyncEngine) SyncIncremental(
	ctx context.Context,
	scope TenantScope,
	activeIncarnation, writerIncarnation uint64,
	prev *CheckpointManifest,
	files []LocalFile,
) (SyncResult, error) {
	return e.syncIncremental(ctx, scope, activeIncarnation, writerIncarnation, prev, files, CheckpointManifest{})
}

func (e *SyncEngine) syncIncremental(
	ctx context.Context,
	scope TenantScope,
	activeIncarnation, writerIncarnation uint64,
	prev *CheckpointManifest,
	files []LocalFile,
	manifest CheckpointManifest,
) (SyncResult, error) {
	if err := scope.Validate(); err != nil {
		return SyncResult{}, err
	}
	if writerIncarnation == 0 || writerIncarnation < activeIncarnation {
		return SyncResult{}, fmt.Errorf("%w: writer=%d active=%d", ErrStaleIncarnation, writerIncarnation, activeIncarnation)
	}
	prevIndex := indexManifestFiles(prev)
	entries, uploaded, skipped, excluded, err := e.uploadChangedFiles(ctx, scope, prevIndex, files)
	if err != nil {
		return SyncResult{}, err
	}
	manifest.CreatedAt = e.now().UTC()
	manifest.CheckpointID = e.checkpointID(manifest.GitRevision, writerIncarnation, manifest.CreatedAt)
	manifest.SandboxIncarnation = writerIncarnation
	manifest.Files = entries
	if e.immutable && prev != nil {
		manifest.ParentID = prev.CheckpointID
	}
	if err := e.writeCheckpointManifest(ctx, scope, manifest); err != nil {
		return SyncResult{}, err
	}
	return SyncResult{
		Manifest:      manifest,
		UploadedFiles: uploaded,
		SkippedFiles:  skipped,
		ExcludedFiles: excluded,
	}, nil
}

func (e *SyncEngine) checkpointID(revision string, incarnation uint64, now time.Time) string {
	switch {
	case revision != "":
		return "cp-v3-" + rand.Text()
	case e.immutable:
		return "cp-v2-" + rand.Text()
	default:
		return fmt.Sprintf("cp-%d-%d", incarnation, now.UnixNano())
	}
}

func (e *SyncEngine) uploadChangedFiles(
	ctx context.Context,
	scope TenantScope,
	prevIndex map[string]FileEntry,
	files []LocalFile,
) (entries []FileEntry, uploaded, skipped, excluded int, err error) {
	pending := make([]fileUpload, 0, len(files))
	for _, f := range files {
		if IsExcludedWorkspacePath(f.RelPath) {
			excluded++
			continue
		}
		entry, keyErr := e.workspaceFileEntry(scope, f)
		if keyErr != nil {
			return nil, 0, 0, 0, keyErr
		}
		old, ok := prevIndex[entry.ObjectKey]
		pending = append(pending, fileUpload{entry: entry, content: f.Content, reuse: ok && old == entry})
	}
	if err := e.storeFiles(ctx, pending); err != nil {
		return nil, 0, 0, 0, err
	}
	entries = make([]FileEntry, len(pending))
	for i, upload := range pending {
		entries[i] = upload.entry
		if upload.reuse {
			skipped++
		} else {
			uploaded++
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ObjectKey < entries[j].ObjectKey })
	return entries, uploaded, skipped, excluded, nil
}

func (e *SyncEngine) writeCheckpointManifest(ctx context.Context, scope TenantScope, m CheckpointManifest) error {
	if e.immutable {
		if err := validateSnapshotFiles(scope, m); err != nil {
			return err
		}
	}
	key, err := scope.ObjectKey(LayerCheckpoints, m.CheckpointID+".json")
	if err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return e.blobs.PutSegment(ctx, key, raw)
}

// ErrObjectRead 标记对象存储访问或传输失败。对象缺失、超限和内容校验失败单独处理。
var ErrObjectRead = errors.New("workspacesync: object read failed")

func (e *SyncEngine) readObject(ctx context.Context, key string, limit int64) ([]byte, error) {
	rc, err := e.blobs.GetSegment(ctx, key)
	if err != nil {
		if errors.Is(err, transcriptstore.ErrObjectNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", ErrObjectRead, err)
	}
	defer func() { _ = rc.Close() }()
	raw, err := safeio.ReadAllLimit(rc, limit)
	if err != nil && !errors.Is(err, safeio.ErrLimitExceeded) {
		return nil, fmt.Errorf("%w: %w", ErrObjectRead, err)
	}
	return raw, err
}

// HydrateFile 从隔离 S3 读取指定文件并强制核验 SHA-256 摘要，防止内容篡改或损坏。
func (e *SyncEngine) HydrateFile(ctx context.Context, entry FileEntry) ([]byte, error) {
	maxBytes := entry.SizeBytes
	if maxBytes <= 0 {
		maxBytes = 256 << 20
	}
	raw, err := e.readObject(ctx, entry.ObjectKey, maxBytes)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	actual := hex.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(strings.ToLower(entry.SHA256)), []byte(actual)) != 1 {
		return nil, fmt.Errorf("%w: %s", ErrDigestMismatch, entry.RelPath)
	}
	return raw, nil
}

// BuildHydrationPlan 将冷唤醒文件分为立即回水（repositories/ 与本轮显式引用文件）和按需懒拉（inputs/、artifacts/ 及大文件）。
func BuildHydrationPlan(m CheckpointManifest, activeReferencedPaths []string, lazyThresholdBytes int64) HydrationPlan {
	if lazyThresholdBytes <= 0 {
		lazyThresholdBytes = DefaultLazyHydrateThresholdBytes
	}
	activeSet := make(map[string]bool, len(activeReferencedPaths))
	for _, p := range activeReferencedPaths {
		if clean, err := CleanRelativePath(p); err == nil {
			activeSet[clean] = true
		}
	}
	var plan HydrationPlan
	for _, entry := range m.Files {
		if shouldHydrateImmediately(entry, activeSet, lazyThresholdBytes) {
			plan.Immediate = append(plan.Immediate, entry)
			continue
		}
		plan.Lazy = append(plan.Lazy, entry)
	}
	return plan
}

func shouldHydrateImmediately(entry FileEntry, activeSet map[string]bool, lazyThreshold int64) bool {
	if activeSet[entry.RelPath] {
		return true
	}
	if entry.Layer == LayerRepositories && entry.SizeBytes <= lazyThreshold {
		return true
	}
	return false
}

// PruneCheckpoints 按“保留最近 maxCount 个且不超过 retentionDays 天”的策略裁剪历史可回滚检查点。
func PruneCheckpoints(history []CheckpointManifest, now time.Time, retentionDays, maxCount int) (keep, drop []CheckpointManifest) {
	if retentionDays <= 0 {
		retentionDays = DefaultCheckpointRetentionDays
	}
	if maxCount <= 0 {
		maxCount = DefaultMaxRetainedCheckpoints
	}
	sorted := append([]CheckpointManifest(nil), history...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].CreatedAt.After(sorted[j].CreatedAt) })
	cutoff := now.UTC().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	for _, item := range sorted {
		if len(keep) < maxCount && !item.CreatedAt.Before(cutoff) {
			keep = append(keep, item)
			continue
		}
		drop = append(drop, item)
	}
	return keep, drop
}

func indexManifestFiles(prev *CheckpointManifest) map[string]FileEntry {
	if prev == nil {
		return nil
	}
	idx := make(map[string]FileEntry, len(prev.Files))
	for _, f := range prev.Files {
		idx[f.ObjectKey] = f
	}
	return idx
}
