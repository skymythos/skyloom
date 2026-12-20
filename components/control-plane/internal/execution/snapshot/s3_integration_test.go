package runtimesnapshot_test

import (
	"context"
	"fmt"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestS3StoreIntegration is opt-in so ordinary unit tests stay hermetic. It is
// used against Ministack/MinIO or a real S3-compatible endpoint and exercises
// the complete Capture -> Verify -> List -> Restore -> SoftDelete path.
func TestS3StoreIntegration(t *testing.T) {
	endpoint := os.Getenv("FUSION_S3_TEST_ENDPOINT")
	if endpoint == "" {
		t.Skip("FUSION_S3_TEST_ENDPOINT is not configured")
	}
	bucket := os.Getenv("FUSION_S3_TEST_BUCKET")
	if bucket == "" {
		bucket = "fusion-runtime-snapshots"
	}
	prefix := fmt.Sprintf("integration/%d", time.Now().UTC().UnixNano())
	store, err := runtimesnapshot.NewS3Store(context.Background(), runtimesnapshot.S3Config{
		Endpoint: endpoint, Bucket: bucket, Prefix: prefix, Region: "us-east-1",
		AccessKeyID: "test", SecretAccessKey: "test", UsePathStyle: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	service := runtimesnapshot.NewService(store, store.Catalog(), runtimesnapshot.Limits{MaxFiles: 4, MaxFileBytes: 4096, MaxTotalBytes: 8192})
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "runtime.tar"), []byte("ministack runtime snapshot"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshotID := fmt.Sprintf("snapshot-%d", time.Now().UTC().UnixNano())
	record, err := service.Capture(t.Context(), runtimesnapshot.CaptureRequest{SnapshotID: snapshotID, TaskID: "task-ministack", RuntimeGeneration: 1, ExecutionGeneration: 2, RootDir: source, Paths: []string{"runtime.tar"}})
	if err != nil {
		t.Fatal(err)
	}
	if record.Status != runtimesnapshot.SnapshotReady || record.ManifestSHA256 == "" {
		t.Fatalf("captured record = %#v", record)
	}
	if _, err := service.VerifyReady(t.Context(), snapshotID); err != nil {
		t.Fatal(err)
	}
	listed, err := store.Catalog().List(t.Context(), "task-ministack")
	if err != nil || len(listed) != 1 || listed[0].ID != snapshotID {
		t.Fatalf("listed = %#v, err = %v", listed, err)
	}
	destination := filepath.Join(t.TempDir(), "restored")
	if _, err := service.Restore(t.Context(), snapshotID, destination); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(destination, "runtime.tar"))
	if err != nil || string(content) != "ministack runtime snapshot" {
		t.Fatalf("restored content = %q, err = %v", content, err)
	}
	if err := store.Catalog().SoftDelete(t.Context(), snapshotID); err != nil {
		t.Fatal(err)
	}
	listed, err = store.Catalog().List(t.Context(), "task-ministack")
	if err != nil || len(listed) != 0 {
		t.Fatalf("listed after soft delete = %#v, err = %v", listed, err)
	}
}
