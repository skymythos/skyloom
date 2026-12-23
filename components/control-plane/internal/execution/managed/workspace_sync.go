package managed

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed/workspacegit"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

const (
	latestCheckpointFile = "latest.json"
	maxWorkspaceSyncTar  = 32 << 20
)

func (o *Orchestrator) flushWorkspaceToS3(
	ctx context.Context,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	rec *RunRecord,
	spec RunSpec,
) {
	if err := o.flushWorkspaceToS3Err(ctx, client, target, rec, spec); err != nil {
		slog.Warn("workspace sync to S3 failed", "run_id", rec.RunID, "error", err)
	}
}

func (o *Orchestrator) flushWorkspaceToS3Err(
	ctx context.Context,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	rec *RunRecord,
	spec RunSpec,
) error {
	if !o.workspaceSyncConfigured(spec, client) {
		if hasManagedSessionWorkspace(*rec, spec) {
			return fmt.Errorf("%w: persistent workspace requires blob storage and sandbox client", ErrInvalidSpec)
		}
		return nil
	}
	engine := workspacesync.NewSyncEngine(o.cfg.Blobs)
	prev, err := o.workspaceBaseline(ctx, *rec, spec)
	if err != nil {
		return err
	}
	if rec.Domain == DomainSession {
		engine = workspacesync.NewSnapshotEngine(o.cfg.Blobs)
	}
	res, err := o.captureWorkspaceSnapshot(ctx, client, target, *rec, spec, engine, prev)
	if err != nil {
		return err
	}
	rawManifest, err := json.Marshal(res.Manifest)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(rawManifest)
	id, digest := res.Manifest.CheckpointID, hex.EncodeToString(sum[:])
	if rec.Domain == DomainSession {
		if _, err = engine.LoadSnapshot(ctx, *spec.WorkspaceScope, id, digest); err != nil {
			return err
		}
	} else if err := o.updateLatestWorkspaceManifest(ctx, *spec.WorkspaceScope, rawManifest); err != nil {
		return err
	}
	rec.Result.CheckpointID, rec.Result.CheckpointSHA256 = id, digest
	return nil
}

func (o *Orchestrator) workspaceSyncConfigured(spec RunSpec, client *e2bclient.Client) bool {
	return o != nil && o.cfg.Blobs != nil && spec.WorkspaceScope != nil && client != nil
}

func (o *Orchestrator) captureWorkspaceSnapshot(
	ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, rec RunRecord,
	spec RunSpec, engine *workspacesync.SyncEngine, prev *workspacesync.CheckpointManifest,
) (workspacesync.SyncResult, error) {
	root := workspaceRootForSpec(spec)
	scope := *spec.WorkspaceScope
	inc := uint64(max(rec.SandboxIncarnation, 1))
	if hasManagedGitWorkspace(rec, spec) {
		root = firstNonEmpty(spec.Git.WorkspacePath, "/workspace/repo")
		expected, err := workspaceBundleRevision(ctx, o.cfg.Blobs, rec.Result.BundleObjectKey)
		if err != nil {
			return workspacesync.SyncResult{}, err
		}
		return captureGitWorkspace(ctx, client, target, engine, root, scope, inc, prev, expected)
	}
	files, err := collectSandboxWorkspaceFiles(ctx, client, target, root)
	if err != nil {
		return workspacesync.SyncResult{}, err
	}
	return engine.SyncIncremental(ctx, scope, inc, inc, prev, files)
}

func (o *Orchestrator) updateLatestWorkspaceManifest(ctx context.Context, scope workspacesync.TenantScope, raw []byte) error {
	key, err := scope.ObjectKey(workspacesync.LayerCheckpoints, latestCheckpointFile)
	if err != nil {
		return err
	}
	return o.cfg.Blobs.PutSegment(ctx, key, raw)
}

func (o *Orchestrator) restoreWorkspaceFromS3(
	ctx context.Context,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	rec RunRecord,
	spec RunSpec,
) error {
	manifest, err := o.workspaceBaseline(ctx, rec, spec)
	if err != nil || manifest == nil {
		return workspaceRestoreError(rec, spec, err)
	}
	engine := workspacesync.NewSyncEngine(o.cfg.Blobs)
	plan := workspacesync.BuildHydrationPlan(*manifest, nil, 0)
	ordered := append(plan.Immediate, plan.Lazy...)
	tarBytes, err := buildWorkspaceRestoreTar(ctx, engine, ordered)
	if err != nil {
		return workspaceRestoreError(rec, spec, err)
	}
	workDir := workspaceRootForSpec(spec)
	if manifest.GitRevision != "" {
		if !hasWorkspaceGit(spec) {
			return ErrInvalidSpec
		}
		workDir = firstNonEmpty(spec.Git.WorkspacePath, "/workspace/repo")
		if err := restoreGitWorkspaceDeletions(ctx, client, target, workDir, *manifest); err != nil {
			return err
		}
	}
	if len(ordered) != 0 {
		if err := unpackWorkspaceTarInSandbox(ctx, client, target, workDir, tarBytes); err != nil {
			return err
		}
	}
	slog.Info("restored sandbox workspace from S3 checkpoint", "run_id", rec.RunID, "checkpoint_id", manifest.CheckpointID, "files", len(ordered))
	return nil
}

// 只有读取已发布会话快照时的传输失败可以交给下一任写入者重试。
// 对象缺失、摘要不符或路径无效需要核对，不能改用空目录继续执行。
func workspaceRestoreError(rec RunRecord, spec RunSpec, err error) error {
	if err == nil || !hasManagedSessionWorkspace(rec, spec) {
		return err
	}
	if errors.Is(err, workspacesync.ErrObjectRead) {
		return errors.Join(errDAGDependencyUnavailable, err)
	}
	return errors.Join(errDAGOutcomeUnknown, err)
}

func (o *Orchestrator) workspaceBaseline(ctx context.Context, rec RunRecord, spec RunSpec) (*workspacesync.CheckpointManifest, error) {
	if rec.Domain == DomainSession {
		if rec.Result.CheckpointID == "" && rec.Result.CheckpointSHA256 == "" {
			return nil, nil
		}
		if o.cfg.Blobs == nil || spec.WorkspaceScope == nil {
			return nil, ErrInvalidSpec
		}
		return workspacesync.NewSnapshotEngine(o.cfg.Blobs).LoadSnapshot(ctx, *spec.WorkspaceScope, rec.Result.CheckpointID, rec.Result.CheckpointSHA256)
	}
	if o.cfg.Blobs == nil || spec.WorkspaceScope == nil {
		return nil, nil
	}
	return loadLatestWorkspaceManifest(ctx, o.cfg.Blobs, *spec.WorkspaceScope), nil
}

func unpackWorkspaceTarInSandbox(
	ctx context.Context,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	workDir string,
	tarBytes []byte,
) error {
	archive := "/tmp/fusion-workspace-restore-" + rand.Text() + ".tar.gz"
	defer RemoveSandboxTempFile(ctx, client, target, archive)
	if err := client.WriteFile(ctx, target, archive, "", bytes.NewReader(tarBytes)); err != nil {
		return fmt.Errorf("upload workspace restore archive: %w", err)
	}
	_, stderr, code, err := RunSandboxCommand(ctx, client, target, "/tmp", map[string]string{
		"FUSION_WS_DIR": workDir,
		"FUSION_WS_TAR": archive,
	}, "sh", "-c", `mkdir -p "$FUSION_WS_DIR" && tar -xzf "$FUSION_WS_TAR" -C "$FUSION_WS_DIR"`)
	if err != nil || code != 0 {
		return fmt.Errorf("extract workspace restore archive (code=%d): %s %w", code, strings.TrimSpace(stderr), err)
	}
	return nil
}

// ReadWorkspaceFileFromS3 免开机直接从 5 层隔离 S3 读取指定工作区的 inputs/ 或 artifacts/ 文件。
func (o *Orchestrator) ReadWorkspaceFileFromS3(
	ctx context.Context,
	scope workspacesync.TenantScope,
	layer workspacesync.Layer,
	relPath string,
) ([]byte, error) {
	if o == nil || o.cfg.Blobs == nil {
		return nil, ErrInvalidSpec
	}
	objKey, err := scope.ObjectKey(layer, relPath)
	if err != nil {
		return nil, err
	}
	rc, err := o.cfg.Blobs.GetSegment(ctx, objKey)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rc.Close() }()
	return io.ReadAll(io.LimitReader(rc, maxWorkspaceSyncTar))
}

func workspaceRootForSpec(spec RunSpec) string {
	if spec.Git != nil && strings.TrimSpace(spec.Git.WorkspacePath) != "" {
		return strings.TrimSpace(spec.Git.WorkspacePath)
	}
	if len(spec.Nodes) > 0 && strings.TrimSpace(spec.Nodes[0].WorkDir) != "" {
		return strings.TrimSpace(spec.Nodes[0].WorkDir)
	}
	return "/workspace"
}

func loadLatestWorkspaceManifest(ctx context.Context, blobs interface {
	GetSegment(context.Context, string) (io.ReadCloser, error)
}, scope workspacesync.TenantScope) *workspacesync.CheckpointManifest {
	latestKey, err := scope.ObjectKey(workspacesync.LayerCheckpoints, latestCheckpointFile)
	if err != nil {
		return nil
	}
	rc, err := blobs.GetSegment(ctx, latestKey)
	if err != nil {
		return nil
	}
	defer func() { _ = rc.Close() }()
	var manifest workspacesync.CheckpointManifest
	if err := json.NewDecoder(io.LimitReader(rc, 4<<20)).Decode(&manifest); err != nil {
		return nil
	}
	return &manifest
}

func collectSandboxWorkspaceFiles(
	ctx context.Context,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	workDir string,
) ([]workspacesync.LocalFile, error) {
	return collectWorkspaceArchive(ctx, client, target, workDir, nil)
}

func collectWorkspaceArchive(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, workDir string, baseline map[string]string) ([]workspacesync.LocalFile, error) {
	stdout, stderr, code, err := RunSandboxCommand(ctx, client, target, "/tmp", map[string]string{
		"FUSION_WS_DIR": workDir,
	}, "sh", "-c", `set -eu
test -d "$FUSION_WS_DIR"
archive=$(mktemp /tmp/fusion-snapshot.XXXXXXXX)
trap 'rm -f "$archive"' EXIT
tar -czf "$archive" --exclude='.git' --exclude='node_modules' --exclude='*.sqlite' --exclude='*.sqlite-wal' --exclude='*.sqlite-shm' -C "$FUSION_WS_DIR" .
base64 < "$archive"`)
	if err != nil {
		return nil, fmt.Errorf("archive sandbox workspace: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("archive sandbox workspace (code=%d): %s", code, strings.TrimSpace(stderr))
	}
	encoded := strings.TrimSpace(stdout)
	if encoded == "" {
		return nil, errors.New("missing sandbox workspace archive")
	}
	rawTarGz, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("decode sandbox workspace archive: %w", err)
	}
	return unpackWorkspaceArchive(rawTarGz, baseline)
}

func unpackWorkspaceTarToLocalFiles(rawTarGz []byte) ([]workspacesync.LocalFile, error) {
	return unpackWorkspaceArchive(rawTarGz, nil)
}

func unpackWorkspaceArchive(rawTarGz []byte, baseline map[string]string) ([]workspacesync.LocalFile, error) {
	gz, err := gzip.NewReader(bytes.NewReader(rawTarGz))
	if err != nil {
		return nil, err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	var files []workspacesync.LocalFile
	var totalBytes int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		file, err := readWorkspaceArchiveFile(tr, hdr, baseline, maxWorkspaceSyncTar-totalBytes)
		if err != nil {
			return nil, err
		}
		if file.RelPath == "" {
			continue
		}
		totalBytes += int64(len(file.Content))
		files = append(files, file)
	}
	if err := verifyWorkspaceTrailer(gz); err != nil {
		return nil, err
	}
	return files, nil
}

func readWorkspaceArchiveFile(tr *tar.Reader, hdr *tar.Header, baseline map[string]string, remaining int64) (workspacesync.LocalFile, error) {
	rel := strings.TrimPrefix(hdr.Name, "./")
	clean, _ := workspacesync.CleanRelativePath(rel)
	if baseline != nil {
		if err := workspacegit.ValidateArchiveEntry(hdr, rel, clean, baseline); err != nil {
			return workspacesync.LocalFile{}, err
		}
	}
	if hdr.Typeflag != tar.TypeReg || clean == "" {
		return workspacesync.LocalFile{}, nil
	}
	if hdr.Size > remaining {
		return workspacesync.LocalFile{}, errors.New("workspace sync archive exceeds size budget")
	}
	content, err := io.ReadAll(io.LimitReader(tr, remaining+1))
	return workspacesync.LocalFile{Layer: layerForWorkspaceRelPath(clean), RelPath: clean, Content: content}, err
}

func verifyWorkspaceTrailer(gz *gzip.Reader) error {
	padding, err := io.ReadAll(io.LimitReader(gz, (64<<10)+1))
	if err != nil {
		return fmt.Errorf("verify workspace archive: %w", err)
	}
	if len(padding) > 64<<10 || len(bytes.Trim(padding, "\x00")) != 0 {
		return errors.New("invalid trailing workspace archive data")
	}
	return nil
}

func layerForWorkspaceRelPath(rel string) workspacesync.Layer {
	switch {
	case strings.HasPrefix(rel, "inputs/"):
		return workspacesync.LayerInputs
	case strings.HasPrefix(rel, "outputs/") || strings.HasPrefix(rel, "artifacts/"):
		return workspacesync.LayerArtifacts
	default:
		return workspacesync.LayerRepositories
	}
}

func buildWorkspaceRestoreTar(
	ctx context.Context,
	engine *workspacesync.SyncEngine,
	entries []workspacesync.FileEntry,
) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	remaining := int64(maxWorkspaceSyncTar)
	for _, entry := range entries {
		if entry.SizeBytes < 0 || entry.SizeBytes > remaining {
			return nil, errors.New("workspace restore exceeds size budget")
		}
		remaining -= entry.SizeBytes
		err := writeHydratedTarEntry(ctx, engine, tw, entry)
		if err == nil {
			continue
		}
		_ = tw.Close()
		_ = gz.Close()
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeHydratedTarEntry(
	ctx context.Context,
	engine *workspacesync.SyncEngine,
	tw *tar.Writer,
	entry workspacesync.FileEntry,
) error {
	if workspacesync.IsExcludedWorkspacePath(entry.RelPath) {
		return nil
	}
	data, err := engine.HydrateFile(ctx, entry)
	if err != nil {
		return err
	}
	hdr := &tar.Header{
		Name: path.Clean(entry.RelPath),
		Mode: 0o644,
		Size: int64(len(data)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = tw.Write(data)
	return err
}

func hasWorkspaceGit(spec RunSpec) bool {
	return spec.Git != nil && strings.TrimSpace(spec.Git.RepositoryURL) != ""
}

func captureGitWorkspace(
	ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget,
	engine *workspacesync.SyncEngine, root string, scope workspacesync.TenantScope,
	inc uint64, prev *workspacesync.CheckpointManifest, expectedRevision string,
) (workspacesync.SyncResult, error) {
	git := NewGitGovernor(client, target, nil)
	revision, baseline, err := readWorkspaceGitBaseline(ctx, git, root)
	if err != nil {
		return workspacesync.SyncResult{}, err
	}
	if expectedRevision != "" && revision != expectedRevision {
		return workspacesync.SyncResult{}, errors.New("workspace Git HEAD differs from captured bundle")
	}
	files, err := collectWorkspaceArchive(ctx, client, target, root, baseline)
	if err != nil {
		return workspacesync.SyncResult{}, err
	}
	after, err := readWorkspaceGitRevision(ctx, git, root)
	if err != nil {
		return workspacesync.SyncResult{}, err
	}
	if after != revision {
		return workspacesync.SyncResult{}, errors.New("workspace Git HEAD changed during snapshot")
	}
	deleted, err := workspacegit.DeletedPaths(baseline, files)
	if err != nil {
		return workspacesync.SyncResult{}, err
	}
	if len(deleted) > 0 {
		if err := git.verifyWorkspaceDeletionSupport(ctx, root, revision, deleted); err != nil {
			return workspacesync.SyncResult{}, err
		}
	}
	return engine.SyncGitSnapshot(ctx, scope, inc, inc, prev, files, revision, deleted)
}

func restoreGitWorkspaceDeletions(
	ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget,
	root string, manifest workspacesync.CheckpointManifest,
) error {
	git := NewGitGovernor(client, target, nil)
	revision, baseline, err := readWorkspaceGitBaseline(ctx, git, root)
	if err != nil {
		return err
	}
	if revision != manifest.GitRevision {
		return errors.New("restored Git workspace HEAD differs from snapshot baseline")
	}
	if len(manifest.DeletedPaths) == 0 {
		return nil
	}
	deletions := make(map[string]string, len(manifest.DeletedPaths))
	for _, rel := range manifest.DeletedPaths {
		objectID := baseline[rel]
		if !workspacesync.ValidGitObjectID(objectID) {
			return errors.New("workspace deletion path is outside the verified Git baseline")
		}
		deletions[rel] = objectID
	}
	return applyWorkspaceDeletionPlan(ctx, client, target, root, deletions)
}
