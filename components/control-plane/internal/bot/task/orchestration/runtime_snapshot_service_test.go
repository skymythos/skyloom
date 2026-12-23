package remotetask

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"testing"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	runtimesnapshottest "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/testsupport/runtimesnapshottest"
)

func TestServiceRuntimeSnapshotCoordinatorRoundTrip(t *testing.T) {
	t.Parallel()
	createdAt := time.Date(2026, time.August, 12, 18, 0, 0, 0, time.UTC)
	manifest := runnerport.RuntimeArchiveManifest{Version: 1, TaskID: "task-1", WorkspaceID: "workspace-1", RuntimeGeneration: 2, ExecutionGeneration: 4, CreatedAt: createdAt}
	runner := &archiveRunner{fakeRunner: &fakeRunner{}, manifest: manifest, archive: validTestArchive(t, manifest)}
	service := runtimesnapshot.NewService(runtimesnapshottest.NewMemoryStore(), runtimesnapshottest.NewMemoryCatalog(), runtimesnapshot.Limits{MaxFiles: 2, MaxFileBytes: 1 << 20, MaxTotalBytes: 1 << 20})
	coordinator, err := NewServiceRuntimeSnapshotCoordinator(service, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	record, err := coordinator.Capture(t.Context(), CaptureRuntimeRequest{SnapshotID: "snapshot-1", TaskID: "task-1", WorkspaceID: "workspace-1", Runner: runner, RuntimeGeneration: 2, ExecutionGeneration: 4})
	if err != nil {
		t.Fatal(err)
	}
	listed, err := coordinator.ListReady(t.Context(), "workspace-1", "task-1")
	if err != nil || len(listed) != 1 || listed[0].ID != record.ID {
		t.Fatalf("ListReady() = %#v, %v", listed, err)
	}
	if err := coordinator.Restore(t.Context(), RestoreRuntimeMaterialRequest{WorkspaceID: "workspace-1", TaskID: "task-1", SnapshotID: record.ID, RuntimeGeneration: 3, Runner: runner, Snapshot: record}); err != nil {
		t.Fatal(err)
	}
	if runner.importRequest.SnapshotID != record.ID || runner.importRequest.SourceManifest.RuntimeGeneration != 2 || runner.importRequest.TargetRuntimeGeneration != 3 || !bytes.Equal(runner.imported, runner.archive) {
		t.Fatalf("import request = %#v archive match=%t", runner.importRequest, bytes.Equal(runner.imported, runner.archive))
	}
}

func TestServiceRuntimeSnapshotCoordinatorS3Integration(t *testing.T) {
	endpoint := os.Getenv("FUSION_S3_TEST_ENDPOINT")
	bucket := os.Getenv("FUSION_S3_TEST_BUCKET")
	if endpoint == "" || bucket == "" {
		t.Skip("set FUSION_S3_TEST_ENDPOINT and FUSION_S3_TEST_BUCKET for the S3-compatible integration test")
	}
	createdAt := time.Now().UTC().Truncate(time.Millisecond)
	manifest := runnerport.RuntimeArchiveManifest{Version: 1, TaskID: "task-coordinator-ministack", WorkspaceID: "workspace-ministack", RuntimeGeneration: 1, ExecutionGeneration: 2, CreatedAt: createdAt}
	source := &archiveRunner{fakeRunner: &fakeRunner{}, manifest: manifest, archive: validTestArchive(t, manifest)}
	store, err := runtimesnapshot.NewS3Store(t.Context(), runtimesnapshot.S3Config{Endpoint: endpoint, Bucket: bucket, Prefix: "coordinator-integration", Region: "us-east-1", AccessKeyID: "test", SecretAccessKey: "test", UsePathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	service := runtimesnapshot.NewService(store, store.Catalog(), runtimesnapshot.Limits{MaxFiles: 2, MaxFileBytes: 1 << 20, MaxTotalBytes: 1 << 20})
	coordinator, err := NewServiceRuntimeSnapshotCoordinator(service, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	snapshotID := "snapshot-coordinator-" + createdAt.Format("20060102150405.000000000")
	record, err := coordinator.Capture(t.Context(), CaptureRuntimeRequest{SnapshotID: snapshotID, TaskID: manifest.TaskID, WorkspaceID: manifest.WorkspaceID, Runner: source, RuntimeGeneration: 1, ExecutionGeneration: 2})
	if err != nil {
		t.Fatal(err)
	}
	target := &archiveRunner{fakeRunner: &fakeRunner{}}
	if err := coordinator.Restore(t.Context(), RestoreRuntimeMaterialRequest{WorkspaceID: manifest.WorkspaceID, TaskID: manifest.TaskID, SnapshotID: snapshotID, RuntimeGeneration: 2, Runner: target, Snapshot: record}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(target.imported, source.archive) || target.importRequest.SourceManifest.RuntimeGeneration != 1 || target.importRequest.TargetRuntimeGeneration != 2 {
		t.Fatalf("S3 coordinator restore did not preserve source archive and generation fence")
	}
}

type archiveRunner struct {
	*fakeRunner
	manifest      runnerport.RuntimeArchiveManifest
	archive       []byte
	imported      []byte
	importRequest runnerport.ImportRuntimeRequest
}

func (runner *archiveRunner) ExportRuntime(_ context.Context, request runnerport.ExportRuntimeRequest) (runnerport.ExportedRuntime, error) {
	return runnerport.ExportedRuntime{SnapshotID: request.SnapshotID, Manifest: runner.manifest, Body: io.NopCloser(bytes.NewReader(runner.archive))}, nil
}

func (runner *archiveRunner) ImportRuntime(_ context.Context, request runnerport.ImportRuntimeRequest) (runnerport.RuntimeArchiveManifest, error) {
	runner.imported, _ = io.ReadAll(request.Body)
	runner.importRequest = request
	return request.SourceManifest, nil
}

func validTestArchive(t *testing.T, manifest runnerport.RuntimeArchiveManifest) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	content, err := json.Marshal(map[string]any{"manifest": manifest, "events": []any{}, "sequence": 0})
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteHeader(&tar.Header{Name: "metadata.json", Mode: 0o600, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(content); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}
