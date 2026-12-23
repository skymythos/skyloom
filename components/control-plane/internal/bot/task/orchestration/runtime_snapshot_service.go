package remotetask

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
)

const runtimeArchiveFilename = "runtime.tar"

// ServiceRuntimeSnapshotCoordinator bridges provider-neutral Runner archive
// streams to the content-addressed runtime snapshot service. Only one explicit
// logical archive is captured; arbitrary Sandbox paths are never traversed.
type ServiceRuntimeSnapshotCoordinator struct {
	service  *runtimesnapshot.Service
	tempRoot string
}

func NewServiceRuntimeSnapshotCoordinator(service *runtimesnapshot.Service, tempRoot string) (*ServiceRuntimeSnapshotCoordinator, error) {
	if service == nil || tempRoot == "" || !filepath.IsAbs(tempRoot) {
		return nil, errors.New("runtime snapshot service and absolute temporary root are required")
	}
	if err := os.MkdirAll(tempRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create runtime snapshot temporary root: %w", err)
	}
	return &ServiceRuntimeSnapshotCoordinator{service: service, tempRoot: tempRoot}, nil
}

func (coordinator *ServiceRuntimeSnapshotCoordinator) Capture(ctx context.Context, request CaptureRuntimeRequest) (runtimesnapshot.SnapshotRecord, error) {
	if request.Runner == nil {
		return runtimesnapshot.SnapshotRecord{}, ErrRestoreUnavailable
	}
	exported, err := request.Runner.ExportRuntime(ctx, runnerport.ExportRuntimeRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: request.WorkspaceID, TaskID: request.TaskID}, SnapshotID: request.SnapshotID})
	if err != nil {
		return runtimesnapshot.SnapshotRecord{}, mapRunnerPortError(err)
	}
	manifest, body := runtimeManifest(exported.Manifest), exported.Body
	if body == nil {
		return runtimesnapshot.SnapshotRecord{}, ErrRuntimeArchiveInvalid
	}
	defer body.Close()
	if manifest.TaskID != request.TaskID || manifest.WorkspaceID != request.WorkspaceID || manifest.RuntimeGeneration != request.RuntimeGeneration || manifest.ExecutionGeneration != request.ExecutionGeneration {
		return runtimesnapshot.SnapshotRecord{}, errors.New("Runner runtime archive identity or generation mismatch")
	}
	directory, err := os.MkdirTemp(coordinator.tempRoot, "capture-")
	if err != nil {
		return runtimesnapshot.SnapshotRecord{}, err
	}
	defer os.RemoveAll(directory)
	archivePath := filepath.Join(directory, runtimeArchiveFilename)
	archive, err := os.OpenFile(archivePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return runtimesnapshot.SnapshotRecord{}, err
	}
	_, copyErr := io.Copy(archive, body)
	closeErr := archive.Close()
	if copyErr != nil || closeErr != nil {
		return runtimesnapshot.SnapshotRecord{}, errors.Join(copyErr, closeErr)
	}
	// 对话是独立产物；导出失败只发布失败标记，不能阻断原有恢复包。
	archivePathName := conversationArchiveFilename
	if err := writeConversationArchive(directory, manifest); err != nil {
		archivePathName = conversationArchiveFailureFilename
		if writeErr := os.WriteFile(filepath.Join(directory, archivePathName), []byte(`{"status":"failed"}`), 0o600); writeErr != nil {
			return runtimesnapshot.SnapshotRecord{}, writeErr
		}
	}
	return coordinator.service.Capture(ctx, runtimesnapshot.CaptureRequest{
		SnapshotID: request.SnapshotID, TaskID: request.TaskID,
		RuntimeGeneration: request.RuntimeGeneration, ExecutionGeneration: request.ExecutionGeneration,
		RootDir: directory, Paths: []string{runtimeArchiveFilename, archivePathName}, CreatedAt: manifest.CreatedAt,
	})
}

func (coordinator *ServiceRuntimeSnapshotCoordinator) VerifyReady(ctx context.Context, snapshotID string) (runtimesnapshot.SnapshotRecord, error) {
	return coordinator.service.VerifyReady(ctx, snapshotID)
}

func (coordinator *ServiceRuntimeSnapshotCoordinator) ListReady(ctx context.Context, _ string, taskID string) ([]runtimesnapshot.SnapshotRecord, error) {
	return coordinator.service.ListReady(ctx, taskID)
}

func (coordinator *ServiceRuntimeSnapshotCoordinator) Restore(ctx context.Context, request RestoreRuntimeMaterialRequest) error {
	if request.Runner == nil {
		return ErrRestoreUnavailable
	}
	directory, err := os.MkdirTemp(coordinator.tempRoot, "restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	manifest, err := coordinator.service.Restore(ctx, request.SnapshotID, directory)
	if err != nil {
		return err
	}
	if manifest.TaskID != request.TaskID || manifest.RuntimeGeneration != request.Snapshot.Manifest.RuntimeGeneration || manifest.ExecutionGeneration != request.Snapshot.Manifest.ExecutionGeneration {
		return errors.New("restored object manifest identity or generation mismatch")
	}
	archive, err := os.Open(filepath.Join(directory, runtimeArchiveFilename))
	if err != nil {
		return err
	}
	defer archive.Close()
	source := RuntimeArchiveManifest{Version: 1, TaskID: request.TaskID, WorkspaceID: request.WorkspaceID, RuntimeGeneration: manifest.RuntimeGeneration, ExecutionGeneration: manifest.ExecutionGeneration, CreatedAt: manifest.CreatedAt}
	importedPort, err := request.Runner.ImportRuntime(ctx, runnerport.ImportRuntimeRequest{SnapshotID: request.SnapshotID, SourceManifest: portManifest(source), TargetRuntimeGeneration: uint64(request.RuntimeGeneration), Body: archive})
	if err != nil {
		return mapRunnerPortError(err)
	}
	imported := runtimeManifest(importedPort)
	if imported.TaskID != source.TaskID || imported.WorkspaceID != source.WorkspaceID || imported.RuntimeGeneration != source.RuntimeGeneration || imported.ExecutionGeneration != source.ExecutionGeneration || !imported.CreatedAt.Equal(source.CreatedAt) {
		return errors.New("Runner imported runtime archive identity mismatch")
	}
	return nil
}
