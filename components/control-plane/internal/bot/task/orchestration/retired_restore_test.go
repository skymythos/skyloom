package remotetask

import (
	"errors"
	"testing"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
)

func TestRetiredHistoricalRecordsRejectRestoreAndResume(t *testing.T) {
	for name, record := range retiredJSONRecords(t) {
		t.Run(name, func(t *testing.T) {
			manager, _, _ := retiredRecordManager(t, record)
			manager.runtimeSnapshots = &fakeRuntimeSnapshotCoordinator{}
			input := RestoreTaskRequest{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, SnapshotID: "snapshot", RequestedByUserID: "owner", IdempotencyKey: "restore"}
			if _, err := manager.RestoreRuntime(t.Context(), input); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("restore err=%v", err)
			}
			if _, _, _, err := manager.prepareRestoredRuntime(t.Context(), record, runtimesnapshot.SnapshotRecord{}, 2); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("restore credentials err=%v", err)
			}
			if _, err := manager.ListRuntimeSnapshots(t.Context(), record.WorkspaceID, record.TaskID); !errors.Is(err, ErrRestoreUnavailable) {
				t.Fatalf("snapshot list err=%v", err)
			}
			if err := manager.ResumeStage(t.Context(), ResumeStageInput{WorkspaceID: record.WorkspaceID, TaskID: record.TaskID, WorkNodeID: "work", CreatedByUserID: "owner"}); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("resume err=%v", err)
			}
			if view, err := manager.GetConversationArchive(t.Context(), record.WorkspaceID, record.TaskID); err != nil || view.Status != "unavailable" {
				t.Fatalf("conversation archive=%+v err=%v", view, err)
			}
		})
	}
}

func TestRetiredHistoricalRecordsNeverExpireRetainedCloudHandle(t *testing.T) {
	for name, record := range retiredJSONRecords(t) {
		t.Run(name, func(t *testing.T) {
			past := time.Now().Add(-time.Hour)
			record.RetainUntil = &past
			record.ActiveExecutionGeneration, record.RetentionExecutionGeneration = 1, 1
			record.Request.Runtime.MaxRetentionSeconds = 60
			manager, provider, repository := retiredRecordManager(t, record)
			original, err := repository.Get(t.Context(), record.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			manager.archiveExpired(record.TaskID, manager.routes[record.TaskID], record)
			manager.observeTerminal(t.Context(), record.TaskID, record.Sandbox, nil, TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted})
			manager.sweepRetention()
			saved, err := repository.Get(t.Context(), record.TaskID)
			if err != nil || saved.Revision != original.Revision || saved.FinalSnapshot != nil || saved.DeletionPending || provider.deleteCount != 0 {
				t.Fatalf("err=%v cloud deletes=%d", err, provider.deleteCount)
			}
		})
	}
}

func TestRetiredCreateRequestEvidenceRejectsBeforePrerequisites(t *testing.T) {
	records := retiredJSONRecords(t)
	for _, name := range []string{"target kind only", "machine id only", "request source", "request selection", "capability target", "capability source", "planned target", "planned source"} {
		record := records[name]
		t.Run(name, func(t *testing.T) {
			manager := &Manager{}
			if _, err := manager.checkCreationPrerequisites(t.Context(), record.Request); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("credential preflight err=%v", err)
			}
			if _, err := manager.resolveRepositoryEnvironment(t.Context(), record.Request, RuntimeSelection{}); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("Git preflight err=%v", err)
			}
		})
	}
	request := taskcontract.CreateRequest{LocalCLI: &executionmanifest.LocalCLISelection{}}
	if _, err := (&Manager{}).Create(t.Context(), request); !errors.Is(err, executioncore.ErrTargetUnavailable) {
		t.Fatalf("raw create err=%v", err)
	}
}
