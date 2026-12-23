package workspacesync_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/transcriptstore"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

func TestWorkspaceSyncAndPVCMigrationRealS3E2E(t *testing.T) {
	endpoint := strings.TrimSpace(os.Getenv("FUSION_TEST_S3_ENDPOINT"))
	if endpoint == "" {
		t.Skip("set FUSION_TEST_S3_ENDPOINT to run real S3 workspacesync E2E")
	}
	bucket := envOrFallback("FUSION_TEST_S3_BUCKET", "fusion-e2e-workspaces")
	blobs, err := transcriptstore.NewS3BlobSink(transcriptstore.S3Config{
		Endpoint:        endpoint,
		Bucket:          bucket,
		Region:          envOrFallback("FUSION_TEST_S3_REGION", "us-east-1"),
		AccessKeyID:     envOrFallback("FUSION_TEST_S3_ACCESS_KEY", "test"),
		SecretAccessKey: envOrFallback("FUSION_TEST_S3_SECRET_KEY", "test"),
		UsePathStyle:    true,
	})
	if err != nil {
		t.Fatalf("NewS3BlobSink: %v", err)
	}

	engine := workspacesync.NewSyncEngine(blobs)
	scope := workspacesync.TenantScope{
		OrgID:       "org-s3-e2e",
		WorkspaceID: "ws-s3-e2e",
		UserID:      "u-" + time.Now().UTC().Format("150405"),
	}

	testRealS3IncrementalSyncAndTamperCheck(t, engine, blobs, scope)
	testRealS3PVCMigrationAndSleepLifecycle(t, engine, scope)
}

func testRealS3IncrementalSyncAndTamperCheck(
	t *testing.T,
	engine *workspacesync.SyncEngine,
	blobs transcriptstore.BlobSink,
	scope workspacesync.TenantScope,
) {
	t.Helper()
	files := []workspacesync.LocalFile{
		{Layer: workspacesync.LayerRepositories, RelPath: "app/main.go", Content: []byte("package main\nfunc main(){}\n")},
		{Layer: workspacesync.LayerInputs, RelPath: "spec.txt", Content: []byte("requirements-v1")},
		{Layer: workspacesync.LayerRepositories, RelPath: ".ssh/id_ed25519", Content: []byte("MUST-NEVER-UPLOAD")},
	}
	res1, err := engine.SyncIncremental(t.Context(), scope, 1, 1, nil, files)
	if err != nil || res1.UploadedFiles != 2 || res1.ExcludedFiles != 1 {
		t.Fatalf("SyncIncremental #1 = (%+v, %v)", res1, err)
	}

	// Unchanged files skipped on second sync; stale incarnation fenced out.
	res2, err := engine.SyncIncremental(t.Context(), scope, 1, 1, &res1.Manifest, files[:2])
	if err != nil || res2.UploadedFiles != 0 || res2.SkippedFiles != 2 {
		t.Fatalf("SyncIncremental #2 = (%+v, %v)", res2, err)
	}
	if _, err := engine.SyncIncremental(t.Context(), scope, 2, 1, &res2.Manifest, files[:2]); !errors.Is(err, workspacesync.ErrStaleIncarnation) {
		t.Fatalf("stale incarnation want ErrStaleIncarnation, got %v", err)
	}

	// Verify real S3 object readback & tamper detection.
	entry := res1.Manifest.Files[0]
	raw, err := engine.HydrateFile(t.Context(), entry)
	if err != nil || len(raw) == 0 {
		t.Fatalf("HydrateFile real S3 = (%d, %v)", len(raw), err)
	}
	if err := blobs.PutSegment(t.Context(), entry.ObjectKey, []byte("corrupted-by-mitm")); err != nil {
		t.Fatalf("tamper PutSegment: %v", err)
	}
	if _, err := engine.HydrateFile(t.Context(), entry); !errors.Is(err, workspacesync.ErrDigestMismatch) {
		t.Fatalf("tampered S3 object must fail with ErrDigestMismatch, got %v", err)
	}
}

func testRealS3PVCMigrationAndSleepLifecycle(t *testing.T, engine *workspacesync.SyncEngine, scope workspacesync.TenantScope) {
	t.Helper()
	pvcDir := t.TempDir()
	mustWriteFile(t, filepath.Join(pvcDir, "repositories", "demo", "go.mod"), []byte("module demo\n"))
	mustWriteFile(t, filepath.Join(pvcDir, "inputs", "data.csv"), bytes.Repeat([]byte("a,b\n"), 256))
	mustWriteFile(t, filepath.Join(pvcDir, "artifacts", "report.md"), []byte("# report"))
	mustWriteFile(t, filepath.Join(pvcDir, ".fusion", "skybot-subscriptions", "agy.json"), []byte(`{"secret":"no"}`))
	if err := os.Symlink("/etc/hosts", filepath.Join(pvcDir, "repositories", "escape-link")); err != nil {
		t.Fatalf("Symlink: %v", err)
	}

	report, err := engine.MigrateDirectoryToS3(t.Context(), scope, pvcDir, 2)
	if err != nil || report.UploadedFiles != 3 || report.VerifiedFiles != 3 || report.ExcludedFiles != 1 || report.SkippedLinks != 1 {
		t.Fatalf("MigrateDirectoryToS3 real S3 = (%+v, %v)", report, err)
	}

	// Verify tiered sleep keeps EnvironmentGeneration invariant while bumping SandboxIncarnation on wake.
	now := time.Now().UTC()
	state := workspacesync.WorkspaceRuntimeState{
		EnvironmentGeneration: 7,
		SandboxIncarnation:    2,
		SandboxID:             "sb-old-2",
		Phase:                 workspacesync.PhaseRunning,
		RunningImageDigest:    "sha256:aaa",
		VolumeMode:            workspacesync.VolumeModeNVMeS3,
		LastCheckpointID:      report.CheckpointID,
		LastActivityAt:        now.Add(-25 * time.Hour),
	}
	policy := workspacesync.SleepPolicy{ClusterSupportsPause: true}
	decision := workspacesync.EvaluateSleep(state, "sha256:bbb", now, policy)
	if decision != workspacesync.ActionDestroyForImageUpgrade {
		t.Fatalf("EvaluateSleep image upgrade = %s, want destroy_image_upgrade", decision)
	}
	destroyed := workspacesync.ApplySleepTransition(state, decision, report.CheckpointID)
	if destroyed.Phase != workspacesync.PhaseDestroyed || destroyed.SandboxID != "" {
		t.Fatalf("ApplySleepTransition = %+v", destroyed)
	}
	woken := workspacesync.WakeWithFreshSandbox(destroyed, "sb-fresh-3", "sha256:bbb", now.Add(time.Minute))
	if woken.EnvironmentGeneration != 7 || woken.SandboxIncarnation != 3 || woken.Phase != workspacesync.PhaseRunning || woken.SandboxID != "sb-fresh-3" {
		t.Fatalf("WakeWithFreshSandbox = %+v", woken)
	}
}

func mustWriteFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
}

func envOrFallback(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
