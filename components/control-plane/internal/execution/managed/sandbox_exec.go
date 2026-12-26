package managed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/gitproxy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/e2bpool"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/e2bclient"
)

const tempCleanupTimeout = 5 * time.Second

// RunSandboxCommand runs one command inside a sandbox via envd and collects its bounded output streams.
func RunSandboxCommand(
	ctx context.Context,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	cwd string,
	envs map[string]string,
	cmd string,
	args ...string,
) (string, string, int, error) {
	effectiveCwd := firstNonEmpty(cwd, "/workspace/repo")
	stdout, stderr, code, err := runSandboxCommandOnce(ctx, client, target, effectiveCwd, envs, cmd, args...)
	if isMissingWorkDirErr(err) && effectiveCwd != "/tmp" && effectiveCwd != "/" {
		if _, _, mkCode, mkErr := runSandboxCommandOnce(ctx, client, target, "/tmp", nil, "mkdir", "-p", effectiveCwd); mkErr == nil && mkCode == 0 {
			return runSandboxCommandOnce(ctx, client, target, effectiveCwd, envs, cmd, args...)
		}
	}
	return stdout, stderr, code, err
}

func isMissingWorkDirErr(err error) bool {
	return errors.Is(err, e2bclient.ErrInvalidArgument) && strings.Contains(strings.ToLower(err.Error()), "does not exist")
}

func runSandboxCommandOnce(
	ctx context.Context,
	client *e2bclient.Client,
	target e2bclient.EnvdTarget,
	cwd string,
	envs map[string]string,
	cmd string,
	args ...string,
) (string, string, int, error) {
	stream, err := client.StartProcess(ctx, target, e2bclient.StartProcessRequest{
		Process: e2bclient.ProcessConfig{
			Cmd:  cmd,
			Args: args,
			Cwd:  cwd,
			Envs: envs,
		},
	})
	if err != nil {
		return "", "", -1, err
	}
	defer stream.Close()

	var stdout, stderr bytes.Buffer
	exitCode := 0
	for evt := range stream.Events() {
		if len(evt.Stdout) > 0 {
			stdout.Write(evt.Stdout)
		}
		if len(evt.Stderr) > 0 {
			stderr.Write(evt.Stderr)
		}
		if evt.End != nil {
			exitCode = int(evt.End.ExitCode)
		}
	}
	if err := stream.Wait(); err != nil {
		return stdout.String(), stderr.String(), exitCode, err
	}
	return stdout.String(), stderr.String(), exitCode, nil
}

// RemoveSandboxTempFile removes a temporary file inside the sandbox on a bounded non-canceled context.
func RemoveSandboxTempFile(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, remotePath string) {
	if client == nil || strings.TrimSpace(remotePath) == "" {
		return
	}
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tempCleanupTimeout)
	defer cancel()
	_, _, _, _ = RunSandboxCommand(cleanCtx, client, target, "/tmp", nil, "rm", "-f", remotePath)
}

func (o *Orchestrator) checkoutInitialRepo(ctx context.Context, client *e2bclient.Client, target e2bclient.EnvdTarget, gitSpec *GitSpec, bundleKey string, newCreated bool) error {
	if !newCreated {
		return nil
	}
	gov := NewGitGovernor(client, target, o.cfg.Blobs)
	if o.cfg.GitProxy != nil {
		gov.SetGitProxy(func(repoURL, authHeader string, allowPush bool) (string, string, error) {
			return o.cfg.GitProxy.MintLease(gitproxy.LeaseSpec{UpstreamRepoURL: repoURL, AuthHeader: authHeader, AllowPush: allowPush})
		}, o.cfg.GitProxy.Revoke)
	}
	workDir := ""
	if gitSpec != nil && strings.TrimSpace(gitSpec.RepositoryURL) != "" {
		workDir = gitSpec.WorkspacePath
		if err := gov.CloneAndCheckout(ctx, *gitSpec); err != nil {
			return err
		}
	}
	if strings.TrimSpace(bundleKey) != "" {
		return gov.RestoreBundle(ctx, workDir, bundleKey)
	}
	return nil
}

type sandboxProvision uint8

const (
	sandboxBound sandboxProvision = iota
	sandboxReused
	sandboxCreated
)

func requiresBoundSessionSandbox(rec RunRecord, spec RunSpec) bool {
	return hasManagedSessionWorkspace(rec, spec) && rec.SandboxID != "" && rec.Result.TurnCount > 0
}

func reconnectRunSandbox(ctx context.Context, client *e2bclient.Client, id string, requireBound bool) (e2bclient.Sandbox, error) {
	sb, connectErr := client.Connect(ctx, id, e2bclient.DefaultSandboxTimeout)
	if connectErr == nil && (!requireBound || sb.SandboxID == id) {
		return sb, nil
	}
	info, getErr := client.Get(ctx, id)
	if getErr == nil && info.State == e2bclient.StateRunning && (!requireBound || info.SandboxID == id) {
		_ = client.SetTimeout(ctx, id, e2bclient.DefaultSandboxTimeout)
		return e2bclient.Sandbox{SandboxID: info.SandboxID, TemplateID: info.TemplateID, Metadata: info.Metadata}, nil
	}
	if connectErr == nil {
		connectErr = fmt.Errorf("connect returned sandbox %q", sb.SandboxID)
	}
	if getErr == nil {
		getErr = fmt.Errorf("get returned sandbox %q in state %q", info.SandboxID, info.State)
	}
	return e2bclient.Sandbox{}, errors.Join(connectErr, getErr)
}

func (o *Orchestrator) provisionOrConnectSandbox(ctx context.Context, client *e2bclient.Client, cfg e2bpool.ClusterConfig, rec RunRecord, spec RunSpec) (e2bclient.Sandbox, int, sandboxProvision, error) {
	if rec.SandboxID != "" {
		requireBound := requiresBoundSessionSandbox(rec, spec)
		sb, err := reconnectRunSandbox(ctx, client, rec.SandboxID, requireBound)
		if err == nil {
			return sb, max(rec.SandboxIncarnation, 1), sandboxBound, nil
		}
		if requireBound {
			return e2bclient.Sandbox{}, rec.SandboxIncarnation, sandboxBound,
				fmt.Errorf("%w: cannot confirm bound session sandbox %q: %w", errDAGOutcomeUnknown, rec.SandboxID, err)
		}
	}
	templateID, err := o.resolveRunTemplateID(ctx, cfg, spec)
	if err != nil {
		return e2bclient.Sandbox{}, 0, sandboxBound, err
	}
	incarnation := rec.SandboxIncarnation + 1
	secure := true
	sb, reused, err := client.EnsureSandbox(ctx, e2bclient.IdempotencyKey{
		WorkspaceID: rec.WorkspaceID, WriterEpoch: rec.WriterEpoch,
		InstallationID:     o.cfg.InstallationID,
		RunID:              rec.RunID,
		SandboxIncarnation: incarnation,
	}, e2bclient.CreateRequest{
		TemplateID: templateID,
		Secure:     &secure,
		Metadata: map[string]string{
			"fusion.workspace_id":        rec.WorkspaceID,
			"fusion.domain":              string(rec.Domain),
			"fusion.sandbox_incarnation": strconv.Itoa(incarnation),
		},
	})
	if err != nil {
		return e2bclient.Sandbox{}, 0, sandboxBound, err
	}
	if reused {
		return sb, incarnation, sandboxReused, nil
	}
	return sb, incarnation, sandboxCreated, nil
}

func (o *Orchestrator) resolveRunTemplateID(ctx context.Context, cfg e2bpool.ClusterConfig, spec RunSpec) (string, error) {
	key := strings.TrimSpace(spec.TemplateKey)
	digest := strings.TrimSpace(spec.ImageDigest)
	if key != "" && (digest != "" || key != strings.TrimSpace(cfg.DefaultTemplate)) {
		return o.resolveExplicitRunTemplate(ctx, cfg, key, digest)
	}
	templateID := cfg.DefaultTemplate
	if o.cfg.Templates != nil {
		if resolved, err := o.cfg.Templates.ResolveReadyTemplate(ctx, cfg.ClusterID, key, digest); err == nil && resolved != "" {
			templateID = resolved
		}
	}
	if templateID == "" {
		return "", fmt.Errorf("%w: no E2B template configured for cluster %s", ErrInvalidSpec, cfg.ClusterID)
	}
	return templateID, nil
}

func (o *Orchestrator) resolveExplicitRunTemplate(ctx context.Context, cfg e2bpool.ClusterConfig, key, digest string) (string, error) {
	if o.cfg.Templates == nil {
		return "", fmt.Errorf("%w: requested template %q is not ready on cluster %s", ErrInvalidSpec, key, cfg.ClusterID)
	}
	resolved, err := o.cfg.Templates.ResolveExplicitTemplate(ctx, cfg.ClusterID, key, digest)
	if err != nil {
		return "", fmt.Errorf("%w: requested template %q (digest %q) is not ready on cluster %s: %w", ErrInvalidSpec, key, digest, cfg.ClusterID, err)
	}
	if strings.TrimSpace(resolved) == "" {
		return "", fmt.Errorf("%w: requested template %q (digest %q) is not ready on cluster %s", ErrInvalidSpec, key, digest, cfg.ClusterID)
	}
	return resolved, nil
}

func (o *Orchestrator) parkSandboxAndPersist(ctx context.Context, clusterID, sandboxID string, persist func(sandboxRef string) error) error {
	if sandboxID == "" {
		return persist("")
	}
	if o.tryPauseSandbox(ctx, clusterID, sandboxID) {
		o.revokeSandboxVaultLeases(ctx, sandboxID)
		return persist(sandboxID)
	}
	if err := persist(""); err != nil {
		return err
	}
	o.releaseWaitingSandbox(ctx, clusterID, sandboxID)
	return nil
}

func (o *Orchestrator) releaseWaitingSandbox(ctx context.Context, clusterID, sandboxID string) {
	if db, ok := o.cfg.Store.(*PostgresStore); ok && !db.retiredSandboxDeletable(ctx, clusterID, sandboxID) {
		return
	}
	o.deleteSandboxBestEffort(ctx, clusterID, sandboxID)
}

func (o *Orchestrator) tryPauseSandbox(ctx context.Context, clusterID, sandboxID string) bool {
	client, _, err := o.cfg.Pool.Client(clusterID)
	if err != nil || !client.Capabilities().SupportsPauseResume {
		return false
	}
	return client.Pause(ctx, sandboxID) == nil
}

func (o *Orchestrator) deleteSandboxBestEffort(ctx context.Context, clusterID, sandboxID string) {
	if sandboxID == "" {
		return
	}
	o.revokeSandboxVaultLeases(ctx, sandboxID)
	client, _, err := o.cfg.Pool.Client(clusterID)
	if err != nil {
		return
	}
	if err := client.DeleteIgnoreNotFound(ctx, sandboxID); err != nil {
		return
	}
	if db, ok := o.cfg.Store.(*PostgresStore); ok {
		db.confirmSandboxDeletion(ctx, clusterID, sandboxID)
	}
	o.cfg.Pool.ForgetSandbox(ctx, clusterID, sandboxID)
}

func (o *Orchestrator) revokeSandboxVaultLeases(ctx context.Context, sandboxID string) {
	if o == nil || o.cfg.SecretVault == nil || strings.TrimSpace(sandboxID) == "" {
		return
	}
	o.cfg.SecretVault.RevokeSandboxLeasesCtx(ctx, sandboxID)
}

func (o *Orchestrator) cleanupTerminalSandbox(ctx context.Context, rec RunRecord) {
	if rec.SandboxID == "" {
		return
	}
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), tempCleanupTimeout)
	defer cancel()
	o.cleanupRunSandbox(bounded, rec.ClusterID, rec.SandboxID, rec.WorkspaceID, rec.RunID, rec.WriterEpoch, rec.Spec.RetainSandboxOnExit)
}

func (o *Orchestrator) maintenanceLoop(ctx context.Context) {
	ticker := time.NewTicker(max(o.cfg.PollInterval, time.Second))
	defer ticker.Stop()
	for {
		now := time.Now().UTC()
		_, _ = o.ExpireWaitingRuns(ctx, now)
		_, _ = o.DemoteExpiredIdleWarm(ctx, now)
		if db, ok := o.cfg.Store.(*PostgresStore); ok {
			o.retryRetiredSandboxes(ctx, db)
		}
		select {
		case <-ctx.Done():
			return
		case <-o.stopCh:
			return
		case <-ticker.C:
		}
	}
}

func (o *Orchestrator) retryRetiredSandboxes(ctx context.Context, db *PostgresStore) {
	due, err := db.claimRetiredSandboxes(ctx)
	if err != nil {
		return
	}
	for _, r := range due {
		attempt, cancel := context.WithTimeout(ctx, tempCleanupTimeout)
		o.deleteSandboxBestEffort(attempt, r.clusterID, r.sandboxID)
		cancel()
	}
}

func (o *Orchestrator) retireUnboundSandbox(ctx context.Context, rec RunRecord) error {
	db, ok := o.cfg.Store.(*PostgresStore)
	if !ok || rec.SandboxID == "" {
		return nil
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tempCleanupTimeout)
	defer cancel()
	return db.enqueueUnboundSandbox(saveCtx, rec)
}

func (o *Orchestrator) sandboxEnvdTarget(ctx context.Context, clusterID string, sb e2bclient.Sandbox) e2bclient.EnvdTarget {
	target := o.cfg.Pool.ResolveEnvdTarget(ctx, clusterID, sb.SandboxID)
	target.Domain = firstNonEmpty(sb.Domain, target.Domain)
	target.EnvdAccessToken = firstNonEmpty(sb.EnvdAccessToken, target.EnvdAccessToken)
	target.TrafficAccessToken = firstNonEmpty(sb.TrafficAccessToken, target.TrafficAccessToken)
	return target
}
