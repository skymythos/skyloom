package workspacesync_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestTenantIsolationIncrementalSyncAndHydrationPlan(t *testing.T) {
	t.Parallel()

	scopeA := workspacesync.TenantScope{OrgID: "org-1", WorkspaceID: "ws-1", UserID: "alice"}
	scopeB := workspacesync.TenantScope{OrgID: "org-1", WorkspaceID: "ws-1", UserID: "bob"}

	keyA, err := scopeA.ObjectKey(workspacesync.LayerRepositories, "app/main.go")
	if err != nil {
		t.Fatalf("scopeA.ObjectKey: %v", err)
	}
	keyB, err := scopeB.ObjectKey(workspacesync.LayerRepositories, "app/main.go")
	if err != nil {
		t.Fatalf("scopeB.ObjectKey: %v", err)
	}
	if keyA == keyB {
		t.Fatalf("cross-tenant keys must remain strictly disjoint: %q", keyA)
	}

	// Path traversal and sensitive personal credential paths must be rejected.
	if _, err := scopeA.ObjectKey(workspacesync.LayerRepositories, "../../etc/passwd"); !errors.Is(err, workspacesync.ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath on traversal, got %v", err)
	}
	if _, err := scopeA.ObjectKey(workspacesync.LayerMeta, ".ssh/id_ed25519"); !errors.Is(err, workspacesync.ErrExcludedCredentialPath) {
		t.Fatalf("expected ErrExcludedCredentialPath on .ssh, got %v", err)
	}

	engine := workspacesync.NewSyncEngine(transcriptstore.NewMemoryBlobSink())
	res1, err := engine.SyncIncremental(t.Context(), scopeA, 1, 1, nil, []workspacesync.LocalFile{
		{Layer: workspacesync.LayerRepositories, RelPath: "repo/main.go", Content: []byte("package main")},
		{Layer: workspacesync.LayerInputs, RelPath: "video.bin", Content: bytes.Repeat([]byte("v"), 64)},
		{Layer: workspacesync.LayerMeta, RelPath: ".fusion/skybot-subscriptions/agy.json", Content: []byte("secret-oauth")},
	})
	if err != nil || res1.UploadedFiles != 2 || res1.ExcludedFiles != 1 {
		t.Fatalf("SyncIncremental #1 = (%+v, %v)", res1, err)
	}

	// Unchanged files skipped on second incremental checkpoint; stale incarnation fenced!
	res2, err := engine.SyncIncremental(t.Context(), scopeA, 2, 2, &res1.Manifest, []workspacesync.LocalFile{
		{Layer: workspacesync.LayerRepositories, RelPath: "repo/main.go", Content: []byte("package main")},
		{Layer: workspacesync.LayerInputs, RelPath: "video.bin", Content: bytes.Repeat([]byte("z"), 64)},
	})
	if err != nil || res2.UploadedFiles != 1 || res2.SkippedFiles != 1 {
		t.Fatalf("SyncIncremental #2 = (%+v, %v)", res2, err)
	}
	if _, err := engine.SyncIncremental(t.Context(), scopeA, 2, 1, &res2.Manifest, nil); !errors.Is(err, workspacesync.ErrStaleIncarnation) {
		t.Fatalf("expected ErrStaleIncarnation for fenced writer, got %v", err)
	}

	// Hydration plan separates repositories (immediate) from inputs (lazy) unless referenced.
	plan := workspacesync.BuildHydrationPlan(res2.Manifest, nil, 1024)
	if len(plan.Immediate) != 1 || plan.Immediate[0].RelPath != "repo/main.go" || len(plan.Lazy) != 1 || plan.Lazy[0].RelPath != "video.bin" {
		t.Fatalf("unexpected HydrationPlan: %+v", plan)
	}
	// Active turn reference promotes lazy input to immediate hydration.
	planWithRef := workspacesync.BuildHydrationPlan(res2.Manifest, []string{"video.bin"}, 1024)
	if len(planWithRef.Immediate) != 2 || len(planWithRef.Lazy) != 0 {
		t.Fatalf("active ref should promote to immediate: %+v", planWithRef)
	}

	// HydrateFile verifies SHA-256 digest.
	got, err := engine.HydrateFile(t.Context(), plan.Immediate[0])
	if err != nil || string(got) != "package main" {
		t.Fatalf("HydrateFile = (%q, %v)", got, err)
	}
	tampered := plan.Immediate[0]
	tampered.SHA256 = strings.Repeat("0", 64)
	if _, err := engine.HydrateFile(t.Context(), tampered); !errors.Is(err, workspacesync.ErrDigestMismatch) {
		t.Fatalf("expected ErrDigestMismatch on tampered digest, got %v", err)
	}
}

func TestTieredSleepAndCheckpointPruningInvariants(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	state := workspacesync.WorkspaceRuntimeState{
		EnvironmentGeneration: 7,
		SandboxIncarnation:    1,
		SandboxID:             "sb-old",
		Phase:                 workspacesync.PhaseRunning,
		RunningImageDigest:    "sha256:aaa",
		VolumeMode:            workspacesync.VolumeModeNVMeS3,
		LastActivityAt:        now.Add(-45 * time.Minute),
	}

	// Short idle with Pause support -> ActionShortPause.
	policyPause := workspacesync.SleepPolicy{ClusterSupportsPause: true}
	if act := workspacesync.EvaluateSleep(state, "sha256:aaa", now, policyPause); act != workspacesync.ActionShortPause {
		t.Fatalf("expected ActionShortPause, got %s", act)
	}
	// Cluster without Pause auto-downgrades to destroy.
	if act := workspacesync.EvaluateSleep(state, "sha256:aaa", now, workspacesync.SleepPolicy{ClusterSupportsPause: false}); act != workspacesync.ActionDestroyForLongIdle {
		t.Fatalf("expected downgrade to destroy without pause, got %s", act)
	}
	// Image upgrade forces destroy even before idle threshold.
	if act := workspacesync.EvaluateSleep(state, "sha256:bbb", now, policyPause); act != workspacesync.ActionDestroyForImageUpgrade {
		t.Fatalf("expected ActionDestroyForImageUpgrade, got %s", act)
	}
	destroyed := workspacesync.ApplySleepTransition(state, workspacesync.ActionDestroyForImageUpgrade, "cp-final")
	if destroyed.Phase != workspacesync.PhaseDestroyed || destroyed.SandboxID != "" || destroyed.EnvironmentGeneration != 7 {
		t.Fatalf("unexpected destroyed state: %+v", destroyed)
	}
	// Wake from warm pool preserves EnvironmentGeneration=7, increments SandboxIncarnation=2, switches to new digest!
	woken := workspacesync.WakeWithFreshSandbox(destroyed, "sb-fresh", "sha256:bbb", now)
	if woken.EnvironmentGeneration != 7 || woken.SandboxIncarnation != 2 || woken.SandboxID != "sb-fresh" || woken.RunningImageDigest != "sha256:bbb" {
		t.Fatalf("unexpected woken state: %+v", woken)
	}

	// Checkpoint pruning enforces both 7-day age and max-20 count.
	history := make([]workspacesync.CheckpointManifest, 0, 25)
	for i := range 25 {
		history = append(history, workspacesync.CheckpointManifest{
			CheckpointID: "cp", CreatedAt: now.Add(-time.Duration(i) * 12 * time.Hour),
		})
	}
	keep, drop := workspacesync.PruneCheckpoints(history, now, 7, 20)
	if len(keep) != 15 || len(drop) != 10 {
		t.Fatalf("expected 15 within 7 days kept and 10 dropped, got keep=%d drop=%d", len(keep), len(drop))
	}
}
