package managed

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/google/uuid"
)

const (
	defaultLargeArtifactBytes int64 = 16 * 1024 * 1024
	maxRestoreBundleBytes     int64 = 128 * 1024 * 1024
	defaultPresignPUTTTL            = 15 * time.Minute
)

// LargeArtifactThresholdBytes controls when artifact uploads switch to direct S3 presigned PUT.
// Exported for deterministic unit testing.
var LargeArtifactThresholdBytes = defaultLargeArtifactBytes

// WorkspaceFileEntry describes a file or directory inside a sandbox workspace.
type WorkspaceFileEntry struct {
	Path      string
	SizeBytes int64
	Directory bool
}

type presignPutSink interface {
	PresignArtifactPut(ctx context.Context, objectKey string, contentLength int64, ttl time.Duration) (string, error)
}

// NewLimitErrorReader wraps r and returns limitErr once more than limit bytes are read.
func NewLimitErrorReader(r io.Reader, limit int64, limitErr error) io.Reader {
	return &limitErrorReader{r: r, limit: limit, err: limitErr}
}

type limitErrorReader struct {
	r          io.Reader
	limit      int64
	read       int64
	err        error
	overflowed bool
}

func (l *limitErrorReader) Read(p []byte) (int, error) {
	if l.overflowed {
		return 0, l.err
	}
	if len(p) == 0 {
		return 0, nil
	}
	allow := l.limit - l.read + 1
	buf := p
	if int64(len(buf)) > allow {
		buf = buf[:allow]
	}
	n, err := l.r.Read(buf)
	l.read += int64(n)
	if l.read > l.limit {
		l.overflowed = true
		return 0, l.err
	}
	return n, err
}

// RestoreBundle downloads a Git bundle from BlobSink into the sandbox via streaming upload and restores HEAD.
func (g *GitGovernor) RestoreBundle(ctx context.Context, workDir, objectKey string) error {
	if g.blobs == nil || strings.TrimSpace(objectKey) == "" {
		return nil
	}
	rc, err := g.blobs.GetSegment(ctx, objectKey)
	if err != nil {
		return fmt.Errorf("download checkpoint bundle: %w", err)
	}
	defer func() { _ = rc.Close() }()

	const restorePath = "/tmp/fusion-restore.bundle"
	defer RemoveSandboxTempFile(ctx, g.client, g.target, restorePath)
	bounded := NewLimitErrorReader(rc, maxRestoreBundleBytes,
		fmt.Errorf("%w: checkpoint bundle exceeds max size (%d bytes)", ErrInvalidSpec, maxRestoreBundleBytes),
	)
	if err := g.client.WriteFile(ctx, g.target, restorePath, "", bounded); err != nil {
		return fmt.Errorf("stage checkpoint bundle: %w", err)
	}
	dir := firstNonEmpty(workDir, "/workspace/repo")
	if _, stderr, err := g.runGit(ctx, dir, nil, "fetch", restorePath, "HEAD"); err != nil {
		return fmt.Errorf("git fetch checkpoint bundle: %s: %w", strings.TrimSpace(stderr), err)
	}
	if _, stderr, err := g.runGit(ctx, dir, nil, "reset", "--hard", "FETCH_HEAD"); err != nil {
		return fmt.Errorf("git reset restored head: %s: %w", strings.TrimSpace(stderr), err)
	}
	return nil
}

// ListWorkspaceFiles lists regular files and directories inside workDir (excluding .git).
func (g *GitGovernor) ListWorkspaceFiles(ctx context.Context, workDir string) ([]WorkspaceFileEntry, error) {
	dir := firstNonEmpty(workDir, "/workspace/repo")
	stdout, stderr, code, err := g.runShell(ctx, dir, map[string]string{"FUSION_WORKDIR": dir},
		`find "$FUSION_WORKDIR" -mindepth 1 -maxdepth 4 -not -path '*/.git/*' -printf '%P\t%s\t%y\n'`,
	)
	if err != nil || code != 0 {
		return nil, fmt.Errorf("list workspace files: exit=%d %s: %w", code, strings.TrimSpace(stderr), err)
	}
	var out []WorkspaceFileEntry
	for line := range strings.SplitSeq(strings.TrimSpace(stdout), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			continue
		}
		sz, _ := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		out = append(out, WorkspaceFileEntry{
			Path:      strings.TrimSpace(parts[0]),
			SizeBytes: sz,
			Directory: strings.TrimSpace(parts[2]) == "d",
		})
	}
	return out, nil
}

// UploadLargeOutputsPresigned uploads declared node output files directly to S3 via PresignArtifactPut
// when size > LargeArtifactThresholdBytes, or via BlobSink.PutSegment for smaller artifacts.
func (g *GitGovernor) UploadLargeOutputsPresigned(
	ctx context.Context,
	workDir, workspaceID, runID, nodeID string,
	outputPaths []string,
) ([]ArtifactRef, error) {
	if g.blobs == nil || len(outputPaths) == 0 {
		return nil, nil
	}
	dir := firstNonEmpty(workDir, "/workspace/repo")
	var refs []ArtifactRef
	for _, rawPath := range outputPaths {
		cleaned, remotePath, ok := resolveSafeOutputPath(dir, rawPath)
		if !ok {
			continue
		}
		ref, found, err := g.probeAndUploadOutput(ctx, dir, remotePath, cleaned, workspaceID, runID, nodeID)
		if err != nil {
			return refs, err
		}
		if found {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func resolveSafeOutputPath(workDir, raw string) (string, string, bool) {
	cleaned, remotePath, err := ResolveContainedSandboxPath(workDir, raw)
	if err != nil {
		return "", "", false
	}
	return cleaned, remotePath, true
}

func (g *GitGovernor) probeAndUploadOutput(ctx context.Context, dir, remotePath, relPath, workspaceID, runID, nodeID string) (ArtifactRef, bool, error) {
	sizeBytes, exists, err := g.probeFileSize(ctx, dir, remotePath)
	if err != nil || !exists {
		return ArtifactRef{}, false, err
	}
	objectKey := fmt.Sprintf("runs/%s/%s/%s/artifacts/%s/%s", workspaceID, runID, nodeID, uuid.NewString(), relPath)
	ref, err := g.uploadOneOutput(ctx, dir, remotePath, relPath, objectKey, sizeBytes)
	if err != nil {
		return ArtifactRef{}, false, err
	}
	return ref, true, nil
}

func (g *GitGovernor) uploadOneOutput(ctx context.Context, workDir, remotePath, relPath, objectKey string, sizeBytes int64) (ArtifactRef, error) {
	if presigner, canPresign := g.blobs.(presignPutSink); sizeBytes > LargeArtifactThresholdBytes && canPresign {
		return g.uploadVerifiedOutput(ctx, presigner, workDir, remotePath, relPath, objectKey, sizeBytes)
	}
	raw, err := g.client.ReadFile(ctx, g.target, remotePath, "")
	if err != nil {
		return ArtifactRef{}, err
	}
	if err := g.blobs.PutSegment(ctx, objectKey, raw); err != nil {
		return ArtifactRef{}, err
	}
	return ArtifactRef{
		Path: relPath, ObjectKey: objectKey, SizeBytes: int64(len(raw)), SHA256: fmt.Sprintf("%x", sha256.Sum256(raw)),
	}, nil
}

func (g *GitGovernor) uploadVerifiedOutput(ctx context.Context, presigner presignPutSink, workDir, remotePath, relPath, objectKey string, sizeBytes int64) (ArtifactRef, error) {
	digest, err := g.sandboxFileSHA256(ctx, workDir, remotePath)
	if err != nil {
		return ArtifactRef{}, err
	}
	ref, err := g.uploadViaPresignedPut(ctx, presigner, workDir, remotePath, relPath, objectKey, sizeBytes)
	if err != nil {
		return ArtifactRef{}, err
	}
	if err := verifyObjectSHA256(ctx, g.blobs, ref, digest); err != nil {
		return ArtifactRef{}, err
	}
	ref.SHA256 = digest
	return ref, nil
}

func (g *GitGovernor) sandboxFileSHA256(ctx context.Context, workDir, remotePath string) (string, error) {
	stdout, stderr, code, err := g.runShell(ctx, workDir, map[string]string{"FUSION_ARTIFACT_PATH": remotePath}, `sha256sum < "$FUSION_ARTIFACT_PATH"`)
	if err != nil || code != 0 {
		return "", fmt.Errorf("hash artifact: exit=%d %s: %w", code, strings.TrimSpace(stderr), err)
	}
	digest, _, _ := strings.Cut(strings.TrimSpace(stdout), " ")
	raw, err := hex.DecodeString(digest)
	if err != nil || len(raw) != sha256.Size {
		return "", fmt.Errorf("invalid SHA-256 for artifact %q", remotePath)
	}
	return digest, nil
}

func verifyObjectSHA256(ctx context.Context, blobs transcriptstore.BlobSink, ref ArtifactRef, expected string) error {
	body, err := blobs.GetSegment(ctx, ref.ObjectKey)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	hash := sha256.New()
	size, err := io.Copy(hash, io.LimitReader(body, ref.SizeBytes+1))
	if err != nil {
		return err
	}
	if size != ref.SizeBytes || hex.EncodeToString(hash.Sum(nil)) != expected {
		return fmt.Errorf("%w: artifact SHA-256 verification failed for %q", errDAGOutcomeUnknown, ref.Path)
	}
	return nil
}

func (g *GitGovernor) uploadViaPresignedPut(
	ctx context.Context,
	presigner presignPutSink,
	workDir, remotePath, relPath, objectKey string,
	sizeBytes int64,
) (ArtifactRef, error) {
	putURL, err := presigner.PresignArtifactPut(ctx, objectKey, sizeBytes, defaultPresignPUTTTL)
	if err != nil {
		return ArtifactRef{}, err
	}
	_, stderr, code, err := g.runShell(ctx, workDir, map[string]string{
		"FUSION_ARTIFACT_PATH": remotePath,
		"FUSION_PRESIGNED_URL": putURL,
	}, `curl -fsSL -X PUT -T "$FUSION_ARTIFACT_PATH" "$FUSION_PRESIGNED_URL"`)
	if err != nil || code != 0 {
		return ArtifactRef{}, fmt.Errorf("presigned upload failed exit=%d %s: %w", code, strings.TrimSpace(stderr), err)
	}
	verifiedSize, exists, err := g.blobs.HeadObject(ctx, objectKey)
	if err != nil || !exists || verifiedSize != sizeBytes {
		return ArtifactRef{}, fmt.Errorf("artifact HeadObject verification failed exists=%v got=%d want=%d err=%w", exists, verifiedSize, sizeBytes, err)
	}
	return ArtifactRef{Path: relPath, ObjectKey: objectKey, SizeBytes: verifiedSize}, nil
}

func (g *GitGovernor) probeFileSize(ctx context.Context, cwd, remotePath string) (int64, bool, error) {
	stdout, _, code, err := g.runShell(ctx, cwd, map[string]string{"FUSION_ARTIFACT_PATH": remotePath},
		`test -f "$FUSION_ARTIFACT_PATH" && wc -c < "$FUSION_ARTIFACT_PATH"`,
	)
	if err != nil {
		return 0, false, err
	}
	if code != 0 {
		return 0, false, nil
	}
	sz, parseErr := strconv.ParseInt(strings.TrimSpace(stdout), 10, 64)
	if parseErr != nil {
		return 0, false, parseErr
	}
	return sz, true, nil
}

func (g *GitGovernor) runShell(ctx context.Context, cwd string, envs map[string]string, script string) (string, string, int, error) {
	return RunSandboxCommand(ctx, g.client, g.target, cwd, envs, "sh", "-c", script)
}

func (d *dagRunProgress) verifyOutputs(ctx context.Context, blobs transcriptstore.BlobSink) error {
	for id, nr := range d.results {
		if d.states[id] != dagengine.Succeeded {
			continue
		}
		for _, ref := range nr.Artifacts {
			if err := verifyArtifactReference(ctx, blobs, ref); err != nil {
				return fmt.Errorf("node %q: %w", id, err)
			}
		}
	}
	return nil
}

func verifyArtifactReference(ctx context.Context, blobs transcriptstore.BlobSink, ref ArtifactRef) error {
	if blobs == nil || ref.ObjectKey == "" {
		return fmt.Errorf("%w: missing stored artifact reference %q", errDAGOutcomeUnknown, ref.Path)
	}
	size, exists, err := blobs.HeadObject(ctx, ref.ObjectKey)
	if err != nil {
		return fmt.Errorf("%w: verify stored artifact %q: %w", errDAGDependencyUnavailable, ref.Path, err)
	}
	if !exists || size != ref.SizeBytes {
		return fmt.Errorf("%w: stored artifact %q is missing or has a different size", errDAGOutcomeUnknown, ref.Path)
	}
	if ref.SHA256 == "" {
		return nil
	}
	err = verifyObjectSHA256(ctx, blobs, ref, ref.SHA256)
	if err != nil && !errors.Is(err, errDAGOutcomeUnknown) {
		return fmt.Errorf("%w: read stored artifact %q: %w", errDAGDependencyUnavailable, ref.Path, err)
	}
	return err
}
