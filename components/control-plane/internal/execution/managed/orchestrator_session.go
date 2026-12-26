package managed

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"path"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/dagengine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

const (
	warmSnapshotRetryDelay = time.Minute
	warmSnapshotTimeout    = 30 * time.Second
	warmSweepTimeout       = 45 * time.Second
)

type warmSnapshotRetryStore interface {
	deferWarmSnapshotRetry(context.Context, RunRecord, time.Time) (bool, error)
}

// SubmitSession submits a multi-turn DomainSession managed execution request.
func (o *Orchestrator) SubmitSession(ctx context.Context, spec RunSpec) (RunRecord, error) {
	if spec.Domain != DomainSession {
		return RunRecord{}, fmt.Errorf("%w: SubmitSession requires DomainSession", ErrInvalidSpec)
	}
	return o.SubmitRun(ctx, spec)
}

// AppendSessionTurn delivers new user turn input to an idle_warm or idle_cold session and wakes workers.
func (o *Orchestrator) AppendSessionTurn(ctx context.Context, workspaceID, runID, input string) (RunRecord, error) {
	rec, err := o.cfg.Store.AppendSessionTurn(ctx, workspaceID, runID, input)
	if err != nil {
		return RunRecord{}, err
	}
	o.notifyWorker()
	return rec, nil
}

// ResolveToolApproval settles a pending tool approval request under wait_revision CAS and wakes workers if won.
func (o *Orchestrator) ResolveToolApproval(
	ctx context.Context,
	workspaceID, runID, approvalID string,
	expectedWaitRev uint64,
	decision ToolApprovalDecision,
) (RunRecord, bool, error) {
	rec, won, err := o.cfg.Store.ResolveToolApproval(ctx, workspaceID, runID, approvalID, expectedWaitRev, decision)
	if err != nil {
		return rec, false, err
	}
	if won {
		o.notifyWorker()
	}
	return rec, won, nil
}

// DemoteExpiredIdleWarm flushes expired warm sessions to S3, releases their sandboxes, and marks them idle_cold.
func (o *Orchestrator) DemoteExpiredIdleWarm(ctx context.Context, now time.Time) (int, error) {
	return o.demoteExpiredIdleWarm(ctx, now, warmSweepTimeout, warmSnapshotTimeout)
}

func (o *Orchestrator) demoteExpiredIdleWarm(ctx context.Context, now time.Time, sweepTimeout, snapshotTimeout time.Duration) (int, error) {
	deadline := time.Now().Add(sweepTimeout)
	sweep, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	due, err := o.cfg.Store.DemoteExpiredIdleWarm(sweep, now, 50)
	if err != nil {
		return 0, err
	}
	demoted := 0
	for _, rec := range due {
		snapshotBudget := time.Until(deadline) - tempCleanupTimeout
		if sweep.Err() != nil || snapshotBudget <= 0 {
			break
		}
		if o.demoteWarmSessionWithTimeout(sweep, rec, now, min(snapshotTimeout, snapshotBudget)) {
			demoted++
		}
	}
	return demoted, nil
}

func (o *Orchestrator) demoteSingleWarmSession(ctx context.Context, rec RunRecord, now time.Time) bool {
	return o.demoteWarmSessionWithTimeout(ctx, rec, now, warmSnapshotTimeout)
}

func (o *Orchestrator) demoteWarmSessionWithTimeout(ctx context.Context, rec RunRecord, now time.Time, snapshotTimeout time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if o.cfg.Blobs == nil && !hasManagedSessionWorkspace(rec, rec.Spec) &&
		(rec.Spec.WorkspaceScope != nil || hasWorkspaceGit(rec.Spec)) {
		return false
	}
	if err := o.captureWarmWorkspace(ctx, &rec, snapshotTimeout); err != nil {
		o.handleWarmSnapshotFailure(ctx, rec, now, err)
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	_, ok, err := o.cfg.Store.MarkSessionIdleCold(ctx, rec)
	if err != nil || !ok {
		return false
	}
	o.deleteSandboxBestEffort(ctx, rec.ClusterID, rec.SandboxID)
	return true
}

func (o *Orchestrator) captureWarmWorkspace(ctx context.Context, rec *RunRecord, timeout time.Duration) error {
	if hasManagedSessionWorkspace(*rec, rec.Spec) {
		if o.cfg.Blobs == nil || rec.SandboxID == "" {
			return fmt.Errorf("%w: warm workspace snapshot requires blob storage and a bound sandbox", ErrInvalidSpec)
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	if err := o.uploadWarmBundleForDemote(ctx, rec); err != nil {
		return err
	}
	if rec.Spec.WorkspaceScope == nil || rec.SandboxID == "" {
		return nil
	}
	if err := o.snapshotWarmSandboxToS3(ctx, rec); err != nil {
		return err
	}
	return ctx.Err()
}

func (o *Orchestrator) snapshotWarmSandboxToS3(ctx context.Context, rec *RunRecord) error {
	client, _, err := o.cfg.Pool.Client(rec.ClusterID)
	if err != nil {
		return err
	}
	target := o.cfg.Pool.ResolveEnvdTarget(ctx, rec.ClusterID, rec.SandboxID)
	return o.flushWorkspaceToS3Err(ctx, client, target, rec, rec.Spec)
}

func (o *Orchestrator) uploadWarmBundleForDemote(ctx context.Context, rec *RunRecord) error {
	if rec.SandboxID == "" || rec.Spec.Git == nil || rec.Spec.Git.RepositoryURL == "" || o.cfg.Blobs == nil {
		return nil
	}
	client, _, err := o.cfg.Pool.Client(rec.ClusterID)
	if err != nil {
		return err
	}
	if client == nil {
		return fmt.Errorf("%w: warm workspace bundle requires a sandbox client", ErrInvalidSpec)
	}
	target := o.cfg.Pool.ResolveEnvdTarget(ctx, rec.ClusterID, rec.SandboxID)
	bundleKey, err := o.uploadWorkspaceGitBundle(ctx, client, target, *rec)
	if err != nil {
		return err
	}
	rec.Result.BundleObjectKey = bundleKey
	return nil
}

func (o *Orchestrator) uploadWorkspaceGitBundle(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, rec RunRecord) (string, error) {
	if o.cfg.Blobs == nil {
		return "", ErrInvalidSpec
	}
	key := fmt.Sprintf("runs/%s/%s/checkpoints/%d/%s/bundle.git", rec.WorkspaceID, rec.RunID, rec.WriterEpoch, rand.Text())
	if _, err := NewGitGovernor(client, target, o.cfg.Blobs).UploadBundle(ctx, rec.Spec.Git.WorkspacePath, "HEAD", key); err != nil {
		return "", fmt.Errorf("upload workspace Git bundle: %w", err)
	}
	return key, nil
}

func (o *Orchestrator) handleWarmSnapshotFailure(ctx context.Context, rec RunRecord, now time.Time, err error) {
	if !hasManagedSessionWorkspace(rec, rec.Spec) {
		o.failDemoteOnSnapshotError(ctx, rec)
		return
	}
	if ctx.Err() != nil {
		return
	}
	slog.Warn("cannot verify managed workspace snapshot", "run_id", rec.RunID, "error", err)
	store, ok := o.cfg.Store.(warmSnapshotRetryStore)
	if !ok {
		slog.Warn("managed store cannot delay workspace snapshot retry", "run_id", rec.RunID)
		return
	}
	request, cancel := context.WithTimeout(ctx, tempCleanupTimeout)
	defer cancel()
	if current := time.Now(); now.Before(current) {
		now = current
	}
	won, err := store.deferWarmSnapshotRetry(request, rec, now.Add(warmSnapshotRetryDelay))
	if err != nil {
		slog.Warn("cannot delay workspace snapshot retry", "run_id", rec.RunID, "error", err)
	}
	if err != nil || !won {
		return
	}
	o.extendWarmSnapshotSandbox(request, rec)
}

func (o *Orchestrator) extendWarmSnapshotSandbox(ctx context.Context, rec RunRecord) {
	if ctx.Err() != nil || rec.SandboxID == "" {
		return
	}
	client, _, err := o.cfg.Pool.Client(rec.ClusterID)
	if err != nil || client == nil {
		return
	}
	timeout := max(rec.Spec.Session.WarmIdleTTL(), warmSnapshotRetryDelay) + time.Minute
	if err := client.SetTimeout(ctx, rec.SandboxID, timeout); err != nil {
		slog.Warn("cannot extend uncheckpointed managed workspace", "run_id", rec.RunID, "error", err)
	}
}

func (o *Orchestrator) failDemoteOnSnapshotError(ctx context.Context, rec RunRecord) {
	if ctx.Err() != nil {
		return
	}
	noCancel, cancel := context.WithTimeout(context.WithoutCancel(ctx), tempCleanupTimeout)
	defer cancel()
	if won, err := o.cfg.Store.FailWarmSession(noCancel, rec); err != nil || !won {
		return
	}
	o.deleteSandboxBestEffort(noCancel, rec.ClusterID, rec.SandboxID)
	o.purgeRunSecrets(noCancel, rec.WorkspaceID, rec.RunID)
	o.publishTerminal(rec.WorkspaceID, rec.RunID)
}

func (o *Orchestrator) parkSessionWarmAfterTurn(
	ctx context.Context,
	rec RunRecord,
	spec RunSpec,
	client *e2bclient.Client,
	sandboxID string,
	res RunResult,
) (RunResult, RunState, error) {
	noCancel := context.WithoutCancel(ctx)
	ttl := spec.Session.WarmIdleTTL()
	if client != nil && sandboxID != "" {
		_ = client.SetTimeout(noCancel, sandboxID, ttl+time.Minute)
	}
	now := time.Now().UTC()
	params := SuspendParams{
		SandboxID:      sandboxID,
		DAGState:       map[string]dagengine.State{},
		Result:         res,
		ElapsedDeltaMs: segmentElapsedMs(ctx),
		SuspendedAt:    now,
		WaitExpiresAt:  now.Add(ttl),
		WaitKind:       WaitKindIdleWarm,
	}
	if err := o.cfg.Store.ParkSessionIdleWarm(noCancel, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, params); err != nil {
		return res, StateFailed, err
	}
	return res, StateWaiting, nil
}

func (o *Orchestrator) suspendForApprovalAndReleaseSandbox(
	ctx context.Context,
	rec RunRecord,
	spec RunSpec,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	parkedStates map[string]dagengine.State,
	res RunResult,
	pending *ToolApprovalRequest,
) (RunResult, RunState, error) {
	res, err := o.checkpointWaitingWorkspace(ctx, client, target, rec, spec, res)
	if err != nil {
		return res, StateFailed, err
	}
	reqCopy := cloneToolApprovalRequest(pending)
	reqCopy.WaitRevision = rec.WaitRevision + 1
	now := time.Now().UTC()
	ttl := approvalTimeoutForSpec(spec)
	nextRes := res
	nextRes.NodeSessions = nil
	params := SuspendParams{
		SandboxID:       "",
		DAGState:        maps.Clone(parkedStates),
		Result:          nextRes,
		ElapsedDeltaMs:  segmentElapsedMs(ctx),
		SuspendedAt:     now,
		WaitExpiresAt:   now.Add(ttl),
		WaitKind:        WaitKindApproval,
		PendingApproval: reqCopy,
	}
	if err := o.cfg.Store.SuspendWaitingRun(ctx, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, params); err != nil {
		return res, StateFailed, err
	}
	o.releaseWaitingSandbox(ctx, rec.ClusterID, rec.SandboxID)
	return nextRes, StateWaiting, nil
}

func (o *Orchestrator) uploadWaitingBundle(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, rec RunRecord, spec RunSpec) (string, error) {
	if hasManagedGitWorkspace(rec, spec) {
		return o.uploadWorkspaceGitBundle(ctx, client, target, rec)
	}
	return uploadResumeBundleIfNeeded(ctx, o, client, target, rec)
}

func (o *Orchestrator) checkpointWaitingWorkspace(
	ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget,
	rec RunRecord, spec RunSpec, result RunResult,
) (RunResult, error) {
	if hasManagedSessionWorkspace(rec, spec) && (client == nil || o.cfg.Blobs == nil || rec.SandboxID == "") {
		err := fmt.Errorf("%w: waiting workspace snapshot requires blob storage and a bound sandbox client", ErrInvalidSpec)
		return result, waitingWorkspaceSnapshotError(rec, spec, err)
	}
	key, err := o.uploadWaitingBundle(ctx, client, target, rec, spec)
	if err != nil {
		return result, waitingWorkspaceSnapshotError(rec, spec, err)
	}
	rec.Result = result
	if key != "" {
		rec.Result.BundleObjectKey = key
	}
	if err := o.flushWorkspaceToS3Err(ctx, client, target, &rec, spec); err != nil {
		if hasManagedSessionWorkspace(rec, spec) {
			return result, waitingWorkspaceSnapshotError(rec, spec, err)
		}
		return rec.Result, err
	}
	return rec.Result, nil
}

func hasManagedSessionWorkspace(rec RunRecord, spec RunSpec) bool {
	return rec.Domain == DomainSession && spec.WorkspaceScope != nil
}

func hasManagedGitWorkspace(rec RunRecord, spec RunSpec) bool {
	return hasManagedSessionWorkspace(rec, spec) && hasWorkspaceGit(spec)
}

func waitingWorkspaceSnapshotError(rec RunRecord, spec RunSpec, err error) error {
	if hasManagedSessionWorkspace(rec, spec) {
		return errors.Join(errDAGOutcomeUnknown, err)
	}
	return err
}

func approvalTimeoutForSpec(spec RunSpec) time.Duration {
	if spec.WaitTimeoutSeconds > 0 {
		return time.Duration(spec.WaitTimeoutSeconds) * time.Second
	}
	if spec.Domain == DomainSession || spec.Session != nil {
		return spec.Session.ApprovalTimeout()
	}
	return 7 * 24 * time.Hour
}

type sessionTurnFilesStore interface {
	AppendSessionTurnWithFiles(context.Context, string, string, string, []WorkspaceInputFileRef) (RunRecord, error)
}

func (o *Orchestrator) StageWorkspaceInputFiles(ctx context.Context, scope workspacesync.TenantScope, files []WorkspaceInputFile) ([]WorkspaceInputFileRef, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	refs := make([]WorkspaceInputFileRef, 0, len(files))
	for _, f := range files {
		clean, err := workspacesync.CleanRelativePath(f.RelPath)
		if err != nil {
			return nil, err
		}
		if o.cfg.Blobs != nil {
			key, keyErr := scope.ObjectKey(LayerForWorkspaceRelPath(clean), clean)
			if keyErr != nil {
				return nil, keyErr
			}
			if putErr := o.cfg.Blobs.PutSegment(ctx, key, f.Data); putErr != nil {
				return nil, putErr
			}
		}
		sum := sha256.Sum256(f.Data)
		refs = append(refs, WorkspaceInputFileRef{
			RelPath:   clean,
			SizeBytes: int64(len(f.Data)),
			SHA256:    hex.EncodeToString(sum[:]),
		})
	}
	return refs, nil
}

func (o *Orchestrator) AppendSessionTurnWithFiles(ctx context.Context, workspaceID, runID, input string, files []WorkspaceInputFileRef) (RunRecord, error) {
	if storeWithFiles, ok := o.cfg.Store.(sessionTurnFilesStore); ok {
		rec, err := storeWithFiles.AppendSessionTurnWithFiles(ctx, workspaceID, runID, input, files)
		if err != nil {
			return RunRecord{}, err
		}
		o.notifyWorker()
		return rec, nil
	}
	return o.AppendSessionTurn(ctx, workspaceID, runID, input)
}

func (o *Orchestrator) prepareDefaultNodeTurn(ctx context.Context, rec RunRecord, client *e2bclient.Client, target e2bclient.EnvdTarget, node *NodeSpec) error {
	if err := validateTaskRequirement(*node); err != nil {
		return err
	}
	if err := o.materializeSessionTurnFiles(ctx, rec, client, target); err != nil {
		return err
	}
	injectCompletedChildInvocations(ctx, o.cfg.Store, rec, node)
	return nil
}

func (o *Orchestrator) materializeSessionTurnFiles(ctx context.Context, rec RunRecord, client *e2bclient.Client, target e2bclient.EnvdTarget) error {
	refs := collectTurnInputFileRefs(rec)
	if len(refs) == 0 || client == nil || o.cfg.Blobs == nil || rec.Spec.WorkspaceScope == nil {
		return nil
	}
	tarBytes, err := o.buildInputFilesTar(ctx, *rec.Spec.WorkspaceScope, refs)
	if err != nil {
		return err
	}
	return unpackWorkspaceTarInSandbox(ctx, client, target, WorkspaceRootForSpec(rec.Spec), tarBytes)
}

func collectTurnInputFileRefs(rec RunRecord) []WorkspaceInputFileRef {
	var refs []WorkspaceInputFileRef
	if rec.Result.TurnCount == 0 && len(rec.Spec.InitialInputFiles) > 0 {
		refs = append(refs, rec.Spec.InitialInputFiles...)
	}
	if len(rec.Result.PendingInputFiles) > 0 {
		refs = append(refs, rec.Result.PendingInputFiles...)
	}
	return refs
}

func (o *Orchestrator) buildInputFilesTar(ctx context.Context, scope workspacesync.TenantScope, refs []WorkspaceInputFileRef) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, ref := range refs {
		err := o.writeOneInputTarEntry(ctx, scope, tw, ref)
		if err == nil {
			continue
		}
		_ = tw.Close()
		_ = gz.Close()
		return nil, err
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (o *Orchestrator) writeOneInputTarEntry(ctx context.Context, scope workspacesync.TenantScope, tw *tar.Writer, ref WorkspaceInputFileRef) error {
	clean, err := workspacesync.CleanRelativePath(ref.RelPath)
	if err != nil {
		return err
	}
	data, err := o.ReadWorkspaceFileFromS3(ctx, scope, LayerForWorkspaceRelPath(clean), clean)
	if err != nil {
		return err
	}
	if ref.SizeBytes > 0 && int64(len(data)) != ref.SizeBytes {
		return fmt.Errorf("%w: input file %s size mismatch", ErrInvalidSpec, clean)
	}
	if ref.SHA256 != "" {
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != ref.SHA256 {
			return fmt.Errorf("%w: input file %s digest mismatch", ErrInvalidSpec, clean)
		}
	}
	hdr := &tar.Header{Name: path.Clean(clean), Mode: 0o644, Size: int64(len(data))}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = tw.Write(data)
	return err
}

func firstPendingApproval(results map[string]NodeResult) *ToolApprovalRequest {
	for _, nr := range results {
		if nr.State == string(StateWaiting) && nr.PendingApproval != nil {
			return nr.PendingApproval
		}
	}
	return nil
}
