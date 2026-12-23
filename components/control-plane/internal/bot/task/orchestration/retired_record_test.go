package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

// 每份历史 JSON 仅保留一份来源证据，包括 executionTarget 全部丢失的场景。
func retiredJSONRecords(t *testing.T) map[string]persistedRecord {
	t.Helper()
	fixtures := map[string]string{
		"frozen only":       `{"localFrozen":true}`,
		"target kind only":  `{"request":{"executionTarget":{"kind":"local_machine"}}}`,
		"machine id only":   `{"request":{"executionTarget":{"machineId":"old-machine"}}}`,
		"request source":    `{"request":{"modelSource":"local_cli"}}`,
		"request selection": `{"request":{"localCli":{}}}`,
		"model source":      `{"model":{"source":"local_cli"}}`,
		"model selection":   `{"model":{"localCli":{}}}`,
		"native toolchain":  `{"nativeToolchain":{"runtimeId":"codex"}}`,
		"capability target": `{"request":{"executionCapabilities":{"targetKind":"machine"}}}`,
		"capability source": `{"request":{"executionCapabilities":{"profile":{"modelSource":"local_cli"}}}}`,
		"planned target":    `{"request":{"frozenFlow":{"executionCapabilities":{"targetKind":"machine"}}}}`,
		"planned source":    `{"request":{"frozenFlow":{"executionCapabilities":{"profile":{"modelSource":"local_cli"}}}}}`,
	}
	records := map[string]persistedRecord{}
	for name, body := range fixtures {
		var record persistedRecord
		if err := json.Unmarshal([]byte(body), &record); err != nil {
			t.Fatal(err)
		}
		record.TaskID, record.WorkspaceID, record.SandboxID, record.Revision = "old-task", "workspace", "old-runtime", 1
		record.Request.CreatedByUserID = "owner"
		record.Sandbox = sandbox.Handle{ID: "cloud-lookalike", TaskID: record.SandboxID, PublicTaskID: record.TaskID, WorkspaceID: record.WorkspaceID}
		record.Creation.Status = CreationSucceeded
		records[name] = record
	}
	return records
}

func retiredRecordManager(t *testing.T, record persistedRecord) (*Manager, *fakeProvider, *memoryRecordRepository) {
	t.Helper()
	provider := &fakeProvider{listed: []sandbox.Handle{record.Sandbox}}
	repository := newMemoryRecordRepository(record)
	value := &route{workspaceID: record.WorkspaceID, sandbox: record.Sandbox, runner: &fakeRunner{}, last: TaskSnapshot{TaskID: record.TaskID, WorkspaceID: record.WorkspaceID, Status: TaskCompleted}}
	return &Manager{ctx: t.Context(), now: time.Now, repository: repository, provider: provider,
		records: map[string]persistedRecord{record.TaskID: record}, routes: map[string]*route{record.TaskID: value}, taskOrder: []string{record.TaskID}}, provider, repository
}

// 本机缺损记录即使具有云端形状的 handle，也不能解析模型或删除 Provider/持久记录。
func TestRetiredHistoricalRecordsRejectCreationAndDeletion(t *testing.T) {
	for name, record := range retiredJSONRecords(t) {
		t.Run(name, func(t *testing.T) {
			manager, provider, repository := retiredRecordManager(t, record)
			original, readErr := repository.Get(t.Context(), record.TaskID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			manager.resolveModel = func(context.Context, string, llmgateway.ModelRef) (llmgateway.ResolvedModel, error) {
				t.Error("retired record reached cloud credentials")
				return llmgateway.ResolvedModel{}, errors.New("unexpected model access")
			}
			record.FrozenLifecycleSpec = &sandbox.SandboxSpec{}
			if _, err := manager.createTaskPipeline(t.Context(), nil, record); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("creation err=%v", err)
			}
			if err := manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("delete err=%v", err)
			}
			saved, err := repository.Get(t.Context(), record.TaskID)
			record.FrozenLifecycleSpec = nil
			if err != nil || !reflect.DeepEqual(saved, original) || provider.deleteCount != 0 {
				t.Fatalf("record changed=%v err=%v deletes=%d", !reflect.DeepEqual(saved, original), err, provider.deleteCount)
			}
		})
	}
}

func TestRetiredHistoricalRecordsRejectCachedRunnerAndRecovery(t *testing.T) {
	for name, record := range retiredJSONRecords(t) {
		t.Run(name, func(t *testing.T) {
			manager, _, _ := retiredRecordManager(t, record)
			if _, err := manager.Snapshot(t.Context(), record.WorkspaceID, record.TaskID); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("cached route err=%v", err)
			}
			if _, err := manager.snapshot(t.Context(), manager.routes[record.TaskID], record.WorkspaceID, record.TaskID); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("direct snapshot err=%v", err)
			}
			manager.routes = map[string]*route{}
			manager.dialRunnerAccess = func(sandbox.RunnerAccess, string) (runnerport.Client, error) {
				t.Error("retired record dialed cloud Runner")
				return nil, errors.New("unexpected dial")
			}
			if err := manager.recover(t.Context()); err != nil {
				t.Fatal(err)
			}
			if len(manager.routes) != 0 {
				t.Fatal("retired record published a cloud route")
			}
			if got := taskAllocations(record); len(got) != 0 {
				t.Fatalf("cloud allocations=%+v", got)
			}
			instances, err := manager.ListRuntimeInstances(t.Context(), record.WorkspaceID)
			if err != nil || len(instances) != 1 || instances[0].State != "unavailable" || instances[0].Ready {
				t.Fatalf("instances=%+v err=%v", instances, err)
			}
		})
	}
}

func TestRetiredHistoricalRecordsRejectPrivateCloudEntryPoints(t *testing.T) {
	for name, record := range retiredJSONRecords(t) {
		t.Run(name, func(t *testing.T) {
			manager := &Manager{}
			if _, err := manager.resumeFrozenCreation(t.Context(), nil, record); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("frozen creation err=%v", err)
			}
			if _, err := manager.recoverCreationRuntime(t.Context(), nil, record); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("replacement recovery err=%v", err)
			}
			if _, _, err := manager.prepareCreationReplacement(t.Context(), record, RuntimeSelection{}); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("replacement credentials err=%v", err)
			}
			if _, _, err := manager.startRunner(t.Context(), nil, record, PublishConfig{}, ""); !errors.Is(err, executioncore.ErrTargetUnavailable) {
				t.Fatalf("runner start err=%v", err)
			}
		})
	}
}

func TestRetiredHistoricalRecordsNeverExpireCloudRestoreHandle(t *testing.T) {
	for name, record := range retiredJSONRecords(t) {
		t.Run(name, func(t *testing.T) {
			past := time.Now().Add(-time.Hour)
			record.Restore = &persistedRestore{State: RestoreFailed, RetainUntil: &past, NewSandbox: record.Sandbox}
			manager, provider, repository := retiredRecordManager(t, record)
			original, readErr := repository.Get(t.Context(), record.TaskID)
			if readErr != nil {
				t.Fatal(readErr)
			}
			manager.expireFailedRestore(record)
			manager.sweepRetention()
			saved, err := repository.Get(t.Context(), record.TaskID)
			if err != nil || !reflect.DeepEqual(saved, original) || provider.deleteCount != 0 {
				t.Fatalf("err=%v cloud deletes=%d", err, provider.deleteCount)
			}
		})
	}
}

// 无本机证据的旧云记录省略默认目标仍可路由和删除；null 工具链、同名 Provider 不算本机。
func TestLegacyCloudRecordsRetainDefaultRouting(t *testing.T) {
	for _, body := range []string{`{}`, `{"nativeToolchain":null}`, `{"model":{"source":"platform","profile":"local-cli","providerId":"local-cli"}}`, `{"request":{"executionCapabilities":{"targetKind":"sandbox","profile":{"modelSource":"platform"}}}}`} {
		t.Run(body, func(t *testing.T) {
			var record persistedRecord
			if err := json.Unmarshal([]byte(body), &record); err != nil {
				t.Fatal(err)
			}
			record.TaskID, record.WorkspaceID, record.SandboxID, record.Revision = "cloud-task", "workspace", "cloud-runtime", 1
			record.Sandbox, record.Creation.Status = sandbox.Handle{ID: "cloud-runtime", TaskID: "cloud-runtime"}, CreationSucceeded
			manager, provider, _ := retiredRecordManager(t, record)
			if _, err := manager.route(record.WorkspaceID, record.TaskID); err != nil {
				t.Fatalf("legacy cloud route err=%v", err)
			}
			if err := manager.Delete(t.Context(), record.WorkspaceID, record.TaskID); err != nil {
				t.Fatalf("legacy cloud delete err=%v", err)
			}
			if provider.deleteCount != 1 {
				t.Fatalf("cloud deletes=%d", provider.deleteCount)
			}
		})
	}
}
