package managedrunner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	workspacecheckpoint "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/checkpoint/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
)

const (
	maxEventSegmentReadBytes int64 = 64 << 20
	maxRuntimeArchiveBytes   int64 = 128 << 20
)

// ReadEventContent reads transcript slices referenced by ContentRef from S3/BlobSink.
func (c *Client) ReadEventContent(ctx context.Context, req runnerport.ReadEventContentRequest) (runnerport.EventContentChunk, error) {
	ref := strings.TrimSpace(req.ContentRef)
	if ref == "" {
		return runnerport.EventContentChunk{}, runnerport.ErrInvalidEventContent
	}
	var raw []byte
	var err error
	if strings.HasPrefix(ref, "cas/") || strings.HasPrefix(ref, "{") {
		raw, err = transcriptstore.ReadCASOrSegment(ctx, c.cfg.Orchestrator.Blobs(), ref)
	} else {
		var rc io.ReadCloser
		rc, err = c.cfg.Orchestrator.Blobs().GetSegment(ctx, ref)
		if err == nil {
			defer func() { _ = rc.Close() }()
			raw, err = io.ReadAll(io.LimitReader(rc, maxEventSegmentReadBytes+1))
			if err == nil && int64(len(raw)) > maxEventSegmentReadBytes {
				return runnerport.EventContentChunk{}, runnerport.ErrInvalidEventContent
			}
		}
	}
	if err != nil {
		return runnerport.EventContentChunk{}, runnerport.ErrEventContentNotFound
	}
	slice, nextOffset, eof := sliceBytes(raw, req.Offset, req.Limit)
	return runnerport.EventContentChunk{
		ContentRef: req.ContentRef,
		Offset:     req.Offset,
		Content:    slice,
		NextOffset: nextOffset,
		Size:       int64(len(raw)),
		EOF:        eof,
	}, nil
}

// ListStageFiles returns sandbox stage files or workspace listing via Git/workspace inspection.
func (c *Client) ListStageFiles(ctx context.Context, req runnerport.ListStageFilesRequest) (runnerport.StageFileList, error) {
	client, _, err := c.cfg.Pool.Client(c.cfg.ClusterID)
	if err != nil {
		return runnerport.StageFileList{}, err
	}
	workDir := c.taskWorkDir(ctx, req.WorkspaceID, req.TaskID)
	gov := managed.NewGitGovernor(client, e2bTargetFor(ctx, c.cfg.Pool, c.cfg.ClusterID, c.cfg.SandboxID), c.cfg.Orchestrator.Blobs())
	entries, err := gov.ListWorkspaceFiles(ctx, workDir)
	if err != nil {
		return runnerport.StageFileList{}, err
	}
	files := make([]runnerport.StageFile, 0, len(entries))
	for _, entry := range entries {
		files = append(files, runnerport.StageFile{
			Path:      entry.Path,
			SizeBytes: entry.SizeBytes,
			Directory: entry.Directory,
		})
	}
	return runnerport.StageFileList{
		WorkNodeID: req.WorkNodeID,
		Scope:      req.Scope,
		Files:      files,
	}, nil
}

// ReadStageFile reads one workspace/artifact file directly via envd GET /files.
func (c *Client) ReadStageFile(ctx context.Context, req runnerport.ReadStageFileRequest) (runnerport.StageFileChunk, error) {
	if strings.TrimSpace(req.Path) == "" {
		return runnerport.StageFileChunk{}, runnerport.ErrInvalidStageFile
	}
	workDir := c.taskWorkDir(ctx, req.WorkspaceID, req.TaskID)
	_, remotePath, pathErr := managed.ResolveContainedSandboxPath(workDir, req.Path)
	if pathErr != nil {
		return runnerport.StageFileChunk{}, runnerport.ErrInvalidStageFile
	}
	client, _, err := c.cfg.Pool.Client(c.cfg.ClusterID)
	if err != nil {
		return runnerport.StageFileChunk{}, err
	}
	raw, err := client.ReadFile(ctx, e2bTargetFor(ctx, c.cfg.Pool, c.cfg.ClusterID, c.cfg.SandboxID), remotePath, "")
	if err != nil {
		return runnerport.StageFileChunk{}, runnerport.ErrStageFileNotFound
	}
	slice, nextOffset, eof := sliceBytes(raw, req.Offset, req.Limit)
	return runnerport.StageFileChunk{
		WorkNodeID: req.WorkNodeID,
		Scope:      req.Scope,
		Path:       req.Path,
		SizeBytes:  int64(len(raw)),
		Offset:     req.Offset,
		Content:    slice,
		NextOffset: nextOffset,
		EOF:        eof,
	}, nil
}

// ReadTaskDiff inspects the sandbox repository diff via GitGovernor.
func (c *Client) ReadTaskDiff(ctx context.Context, req runnerport.ReadTaskDiffRequest) (runnerport.TaskDiffChunk, error) {
	client, _, err := c.cfg.Pool.Client(c.cfg.ClusterID)
	if err != nil {
		return runnerport.TaskDiffChunk{}, err
	}
	gitSpec := c.resolveTaskGitSpec(ctx, req.WorkspaceID, req.TaskID)
	workDir := firstNonEmptyString(gitSpec.WorkspacePath, c.cfg.DefaultWorkDir, "/workspace/repo")
	gov := managed.NewGitGovernor(client, e2bTargetFor(ctx, c.cfg.Pool, c.cfg.ClusterID, c.cfg.SandboxID), c.cfg.Orchestrator.Blobs())
	diff, err := gov.ReadDiff(ctx, workDir, gitSpec.BaseRevision)
	if err != nil {
		return runnerport.TaskDiffChunk{}, err
	}
	slice, nextOffset, eof := sliceBytes(diff.Patch, req.Offset, req.Limit)
	return runnerport.TaskDiffChunk{
		WorkNodeID:   req.WorkNodeID,
		BaseRevision: gitSpec.BaseRevision,
		Revision:     diff.HeadSHA,
		Offset:       req.Offset,
		Content:      slice,
		NextOffset:   nextOffset,
		EOF:          eof,
	}, nil
}

// PublishMergeRequest performs controlled push to refs/heads/fusion/task-<taskID> and creates the PR/MR.
func (c *Client) PublishMergeRequest(ctx context.Context, req runnerport.PublishMergeRequestRequest) (runnerport.MergeRequest, error) {
	client, _, err := c.cfg.Pool.Client(c.cfg.ClusterID)
	if err != nil {
		return runnerport.MergeRequest{}, err
	}
	gitSpec := c.resolveTaskGitSpec(ctx, req.WorkspaceID, req.TaskID)
	if strings.TrimSpace(req.Publish.GitToken) != "" {
		gitSpec.AuthHeader = gitHTTPAuthorization(req.Publish.GitToken, req.Publish.Provider)
	}
	if gitSpec.WorkspacePath == "" {
		gitSpec.WorkspacePath = firstNonEmptyString(c.cfg.DefaultWorkDir, "/workspace/repo")
	}
	gov := managed.NewGitGovernor(client, e2bTargetFor(ctx, c.cfg.Pool, c.cfg.ClusterID, c.cfg.SandboxID), c.cfg.Orchestrator.Blobs())
	pushed, err := gov.ControlledPush(ctx, gitSpec, req.TaskID)
	if err != nil {
		return runnerport.MergeRequest{}, err
	}
	branch, headSHA, _ := strings.Cut(pushed, "@")
	if c.cfg.PublishMR != nil {
		return c.cfg.PublishMR(ctx, req.WorkspaceID, req.TaskID, branch, headSHA, req.Publish)
	}
	return runnerport.MergeRequest{
		Provider: req.Publish.Provider,
		Branch:   branch,
	}, nil
}

// ExportRuntime archives secret-free workspace state from the sandbox and streams it without buffering the full tarball in memory.
func (c *Client) ExportRuntime(ctx context.Context, req runnerport.ExportRuntimeRequest) (runnerport.ExportedRuntime, error) {
	client, _, err := c.cfg.Pool.Client(c.cfg.ClusterID)
	if err != nil {
		return runnerport.ExportedRuntime{}, err
	}
	workDir := c.taskWorkDir(ctx, req.WorkspaceID, req.TaskID)
	target := e2bTargetFor(ctx, c.cfg.Pool, c.cfg.ClusterID, c.cfg.SandboxID)
	const archivePath = "/tmp/fusion-runtime-export.tar.gz"
	cleanupNeeded := true
	defer func() {
		if cleanupNeeded {
			managed.RemoveSandboxTempFile(context.WithoutCancel(ctx), client, target, archivePath)
		}
	}()
	if err := runSandboxShell(ctx, client, target, workDir, map[string]string{
		"FUSION_WORKDIR":      workDir,
		"FUSION_ARCHIVE_PATH": archivePath,
	}, `tar -czf "$FUSION_ARCHIVE_PATH" --exclude='.git/config' -C "$FUSION_WORKDIR" .`); err != nil {
		return runnerport.ExportedRuntime{}, err
	}
	stream, err := client.ReadFileStream(ctx, target, archivePath, "")
	if err != nil {
		return runnerport.ExportedRuntime{}, err
	}
	cleanupNeeded = false
	body := &exportStreamCloser{
		rc: stream,
		cleanup: func() {
			cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			managed.RemoveSandboxTempFile(cleanCtx, client, target, archivePath)
		},
	}
	rtGen, execGen := uint64(1), uint64(1)
	if rec, getErr := c.cfg.Orchestrator.GetRun(ctx, req.WorkspaceID, req.TaskID); getErr == nil {
		rtGen = clampPositiveUint64(rec.EffectiveRuntimeGeneration())
		execGen = rec.EffectiveExecutionGeneration()
	}
	return runnerport.ExportedRuntime{
		SnapshotID: req.SnapshotID,
		Manifest: runnerport.RuntimeArchiveManifest{
			Version:             1,
			TaskID:              req.TaskID,
			WorkspaceID:         req.WorkspaceID,
			RuntimeGeneration:   rtGen,
			ExecutionGeneration: execGen,
			CreatedAt:           time.Now().UTC(),
		},
		Body: body,
	}, nil
}

type exportStreamCloser struct {
	rc        io.ReadCloser
	closeOnce sync.Once
	cleanup   func()
}

func (e *exportStreamCloser) Read(p []byte) (int, error) {
	return e.rc.Read(p)
}

func (e *exportStreamCloser) Close() error {
	err := e.rc.Close()
	e.closeOnce.Do(e.cleanup)
	return err
}

// ImportRuntime streams a runtime workspace archive onto an E2B sandbox bounded by maxRuntimeArchiveBytes.
func (c *Client) ImportRuntime(ctx context.Context, req runnerport.ImportRuntimeRequest) (runnerport.RuntimeArchiveManifest, error) {
	if err := ctx.Err(); err != nil {
		return runnerport.RuntimeArchiveManifest{}, err
	}
	if req.Body == nil {
		return req.SourceManifest, nil
	}
	client, _, err := c.cfg.Pool.Client(c.cfg.ClusterID)
	if err != nil {
		return runnerport.RuntimeArchiveManifest{}, err
	}
	var first [1]byte
	n, err := io.ReadAtLeast(req.Body, first[:], 1)
	if n == 0 && errors.Is(err, io.EOF) {
		return req.SourceManifest, nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return runnerport.RuntimeArchiveManifest{}, err
	}
	workDir := c.taskWorkDir(ctx, req.SourceManifest.WorkspaceID, req.SourceManifest.TaskID)
	target := e2bTargetFor(ctx, c.cfg.Pool, c.cfg.ClusterID, c.cfg.SandboxID)
	const archivePath = "/tmp/fusion-runtime-import.tar.gz"
	defer managed.RemoveSandboxTempFile(context.WithoutCancel(ctx), client, target, archivePath)
	stream := io.MultiReader(bytes.NewReader(first[:n]), req.Body)
	bounded := managed.NewLimitErrorReader(stream, maxRuntimeArchiveBytes,
		fmt.Errorf("%w: runtime archive exceeds max size", runnerport.ErrInvalidRequest),
	)
	if err := client.WriteFile(ctx, target, archivePath, "", bounded); err != nil {
		return runnerport.RuntimeArchiveManifest{}, err
	}
	if err := runSandboxShell(ctx, client, target, workDir, map[string]string{
		"FUSION_WORKDIR":      workDir,
		"FUSION_ARCHIVE_PATH": archivePath,
	}, `mkdir -p "$FUSION_WORKDIR" && tar -xzf "$FUSION_ARCHIVE_PATH" -C "$FUSION_WORKDIR"`); err != nil {
		return runnerport.RuntimeArchiveManifest{}, err
	}
	return req.SourceManifest, nil
}

func (c *Client) taskWorkDir(ctx context.Context, workspaceID, taskID string) string {
	gitSpec := c.resolveTaskGitSpec(ctx, workspaceID, taskID)
	return firstNonEmptyString(gitSpec.WorkspacePath, c.cfg.DefaultWorkDir, "/workspace/repo")
}

func (c *Client) resolveTaskGitSpec(ctx context.Context, workspaceID, taskID string) managed.GitSpec {
	c.mu.RLock()
	memGit := c.gitSpecs[taskID]
	scope := c.scopes[taskID]
	c.mu.RUnlock()

	wsID := firstNonEmptyString(workspaceID, scope.WorkspaceID)
	if c.cfg.Orchestrator == nil || strings.TrimSpace(taskID) == "" || wsID == "" {
		return memGit
	}
	rec, err := c.cfg.Orchestrator.GetRun(ctx, wsID, taskID)
	if err != nil || rec.Spec.Git == nil {
		return memGit
	}
	return mergeGitSpecs(*rec.Spec.Git, memGit)
}

func mergeGitSpecs(base, override managed.GitSpec) managed.GitSpec {
	base.RepositoryURL = firstNonEmptyString(override.RepositoryURL, base.RepositoryURL)
	base.BaseBranch = firstNonEmptyString(override.BaseBranch, base.BaseBranch)
	base.BaseRevision = firstNonEmptyString(override.BaseRevision, base.BaseRevision)
	base.TargetBranch = firstNonEmptyString(override.TargetBranch, base.TargetBranch)
	base.WorkspacePath = firstNonEmptyString(override.WorkspacePath, base.WorkspacePath)
	base.AuthHeader = firstNonEmptyString(override.AuthHeader, base.AuthHeader)
	return base
}

func runSandboxShell(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, cwd string, envs map[string]string, script string) error {
	_, stderr, exitCode, err := managed.RunSandboxCommand(ctx, client, target, cwd, envs, "sh", "-c", script)
	if err != nil {
		return err
	}
	if exitCode != 0 {
		msg := strings.TrimSpace(stderr)
		if msg != "" {
			return fmt.Errorf("sandbox shell command exited with code %d: %s", exitCode, msg)
		}
		return fmt.Errorf("sandbox shell command exited with code %d", exitCode)
	}
	return nil
}

// VerifyRuntimeRestore binds the restored E2B sandbox generation and reads durable state back.
func (c *Client) VerifyRuntimeRestore(ctx context.Context, req runnerport.VerifyRuntimeRestoreRequest) (runnerport.Execution, error) {
	if req.RuntimeGeneration > 0 {
		rec, err := c.cfg.Orchestrator.BindRestoredSandbox(
			ctx, req.WorkspaceID, req.TaskID, c.cfg.SandboxID,
			clampPositiveInt(req.RuntimeGeneration), req.ExecutionGeneration,
		)
		if err != nil {
			return runnerport.Execution{}, mapTaskError(err)
		}
		return projectExecution(rec), nil
	}
	return c.GetExecution(ctx, req.ExecutionScope)
}

func projectExecution(rec managed.RunRecord) runnerport.Execution {
	status := projectExecStatus(rec.State)
	hasProgress := len(rec.Result.Nodes) > 0 || len(rec.DAGCheckpoint) > 0
	rtGen := rec.EffectiveRuntimeGeneration()
	execGen := rec.EffectiveExecutionGeneration()
	workNodes := make([]runnerport.WorkNode, 0, len(rec.Spec.Nodes))
	for _, n := range rec.Spec.Nodes {
		nr := rec.Result.Nodes[n.ID]
		nodeState := managed.RunState(nr.State)
		if nodeState == "" {
			if st, ok := rec.DAGCheckpoint[n.ID]; ok {
				nodeState = managed.CheckpointNodeState(st)
			}
		}
		attempt := max(nr.Attempt, rec.Result.NodeAttempts[n.ID], 1)
		workNodes = append(workNodes, runnerport.WorkNode{
			Generation:     clampAttemptUint32(rtGen),
			ID:             n.ID,
			Status:         projectStageStatus(nodeState, rec.State, hasProgress),
			Attempt:        clampAttemptUint32(attempt),
			StartedAt:      nr.StartedAt,
			CompletedAt:    nr.FinishedAt,
			FailureMessage: nr.Error,
			Result:         nr.OutputText,
		})
	}
	var cpRef *workspacecheckpoint.Ref
	if rec.Result.CheckpointID != "" && len(rec.Result.CheckpointSHA256) == 64 {
		cpRef = &workspacecheckpoint.Ref{ID: rec.Result.CheckpointID, SHA256: rec.Result.CheckpointSHA256}
	}
	return runnerport.Execution{
		Checkpoint:          cpRef,
		TaskID:              rec.RunID,
		WorkspaceID:         rec.WorkspaceID,
		Status:              status,
		RuntimeGeneration:   clampPositiveUint64(rtGen),
		ExecutionGeneration: execGen,
		LastEventSequence:   rec.CursorSeq,
		WorkNodes:           workNodes,
		FailureMessage:      rec.ErrorMessage,
	}
}

func projectExecStatus(s managed.RunState) runnerport.ExecutionStatus {
	switch s {
	case managed.StateCompleted:
		return runnerport.ExecutionCompleted
	case managed.StateFailed:
		return runnerport.ExecutionFailed
	case managed.StateCanceled:
		return runnerport.ExecutionCanceled
	case managed.StateWaiting:
		return runnerport.ExecutionPaused
	case managed.StateQueued:
		return runnerport.ExecutionPending
	default:
		return runnerport.ExecutionRunning
	}
}

func projectStageStatus(nodeState, runState managed.RunState, hasProgress bool) runnerport.StageStatus {
	switch nodeState {
	case managed.StateCompleted:
		return runnerport.StageCompleted
	case managed.StateFailed, managed.StateCanceled:
		return runnerport.StageFailed
	case managed.StateRunning:
		if runState == managed.StateFailed || runState == managed.StateCanceled {
			return runnerport.StageFailed
		}
		return runnerport.StageRunning
	default:
		if runState == managed.StateCompleted {
			return runnerport.StageCompleted
		}
		if runState == managed.StateRunning && !hasProgress {
			return runnerport.StageRunning
		}
		return runnerport.StagePending
	}
}

func sliceBytes(data []byte, offset int64, limit int32) ([]byte, int64, bool) {
	if offset < 0 {
		offset = 0
	}
	n := int64(len(data))
	if offset >= n {
		return nil, n, true
	}
	end := n
	if limit > 0 && offset+int64(limit) < end {
		end = offset + int64(limit)
	}
	return data[offset:end], end, end >= n
}

func firstNonEmptyString(vals ...string) string {
	for _, v := range vals {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
