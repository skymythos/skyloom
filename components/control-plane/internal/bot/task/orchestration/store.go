package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"time"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	sandboxcatalog "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/catalog"
	sandboxmodel "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/sandbox/control/model"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

type persistedCreationRuntime struct {
	Sandbox           sandbox.Handle      `json:"sandbox"`
	Lifecycle         sandbox.SandboxSpec `json:"lifecycle"`
	RuntimeGeneration int                 `json:"runtimeGeneration"`
	Retired           bool                `json:"retired"`
	Reason            string              `json:"reason"`
	ReplacedAt        time.Time           `json:"replacedAt"`
}

type persistedRecord struct {
	PersonalDeadline             time.Time                  `json:"personalDeadline,omitzero"`
	ListSnapshot                 *TaskSnapshot              `json:"listSnapshot,omitempty"`
	LocalFrozen                  bool                       `json:"localFrozen,omitempty"`
	CreationStartRejected        bool                       `json:"creationStartRejected,omitempty"`
	CreationRuntimeHistory       []persistedCreationRuntime `json:"creationRuntimeHistory,omitempty"`
	CreationBootstrapExpiresAt   time.Time                  `json:"creationBootstrapExpiresAt,omitempty"`
	Revision                     uint64                     `json:"-"`
	TaskID                       string                     `json:"taskId"`
	WorkspaceID                  string                     `json:"workspaceId"`
	SandboxID                    string                     `json:"sandboxId"`
	Request                      CreateRequest              `json:"request"`
	Model                        ModelSelection             `json:"model"`
	ModelBaseURL                 string                     `json:"modelBaseUrl,omitempty"`
	GatewayAuthority             string                     `json:"gatewayAuthority"`
	CapabilityLock               sandbox.CapabilityLock     `json:"capabilityLock,omitempty"`
	NativeToolchain              json.RawMessage            `json:"nativeToolchain,omitempty"`
	ToolchainLock                toolchain.Lock             `json:"toolchainLock,omitempty"`
	Sandbox                      sandbox.Handle             `json:"sandbox"`
	SandboxSelection             *sandboxcatalog.Selection  `json:"sandboxSelection,omitempty"`
	FrozenSandboxSpec            *sandboxmodel.Spec         `json:"sandboxSpec,omitempty"`
	FrozenLifecycleSpec          *sandbox.SandboxSpec       `json:"lifecycleSpec,omitempty"`
	Creation                     CreationState              `json:"creation"`
	Lost                         bool                       `json:"lost"`
	RuntimeGeneration            int                        `json:"runtimeGeneration"`
	ActiveExecutionGeneration    int                        `json:"activeExecutionGeneration"`
	RetentionExecutionGeneration int                        `json:"retentionExecutionGeneration,omitempty"`
	TerminalAt                   *time.Time                 `json:"terminalAt,omitempty"`
	RetainUntil                  *time.Time                 `json:"retainUntil,omitempty"`
	SnapshotID                   string                     `json:"snapshotId,omitempty"`
	SnapshotStatus               string                     `json:"snapshotStatus,omitempty"`
	SnapshotManifestSHA256       string                     `json:"snapshotManifestSha256,omitempty"`
	SnapshotRetryCount           int                        `json:"snapshotRetryCount,omitempty"`
	SnapshotRetryAt              *time.Time                 `json:"snapshotRetryAt,omitempty"`
	SnapshotFailure              string                     `json:"snapshotFailure,omitempty"`
	FinalSnapshot                *TaskSnapshot              `json:"finalSnapshot,omitempty"`
	DeletionPending              bool                       `json:"deletionPending,omitempty"`
	SandboxDeleted               bool                       `json:"sandboxDeleted,omitempty"`
	Restore                      *persistedRestore          `json:"restore,omitempty"`
}

type CreationStatus = taskcontract.CreationStatus

const (
	CreationQueued    = taskcontract.CreationQueued
	CreationRunning   = taskcontract.CreationRunning
	CreationRetrying  = taskcontract.CreationRetrying
	CreationSucceeded = taskcontract.CreationSucceeded
	CreationFailed    = taskcontract.CreationFailed
)

type CreationStep string

const (
	CreationAccepted          CreationStep = "accepted"
	CreationFreezing          CreationStep = "freezing"
	CreationProvisioning      CreationStep = "provisioning"
	CreationWaitingRunner     CreationStep = "waiting_runner"
	CreationStartingExecution CreationStep = "starting_execution"
	CreationDone              CreationStep = "done"
)

type persistedCreationFailure struct {
	Code      string       `json:"code"`
	Step      CreationStep `json:"step"`
	Message   string       `json:"message"`
	Retryable bool         `json:"retryable"`
}

type CreationState struct {
	RunID          string                    `json:"runId"`
	IdempotencyKey string                    `json:"idempotencyKey"`
	RequestSHA256  string                    `json:"requestSha256"`
	Status         CreationStatus            `json:"status"`
	Step           CreationStep              `json:"step"`
	Attempts       int                       `json:"attempts"`
	Failure        *persistedCreationFailure `json:"failure,omitempty"`
	AcceptedAt     time.Time                 `json:"acceptedAt"`
	UpdatedAt      time.Time                 `json:"updatedAt"`
	RetryAt        *time.Time                `json:"retryAt,omitempty"`
	CompletedAt    *time.Time                `json:"completedAt,omitempty"`
}

type RestoreState string

const (
	RestorePreparing RestoreState = "preparing"
	RestoreReady     RestoreState = "ready"
	RestoreFailed    RestoreState = "failed"
)

type persistedRestore struct {
	IdempotencyKey          string         `json:"idempotencyKey"`
	SnapshotID              string         `json:"snapshotId"`
	TargetRuntimeGeneration int            `json:"targetRuntimeGeneration"`
	State                   RestoreState   `json:"state"`
	NewSandbox              sandbox.Handle `json:"newSandbox,omitempty"`
	Failure                 string         `json:"failure,omitempty"`
	TerminalAt              *time.Time     `json:"terminalAt,omitempty"`
	RetainUntil             *time.Time     `json:"retainUntil,omitempty"`
	SandboxDeleted          bool           `json:"sandboxDeleted,omitempty"`
}

func (m *Manager) load() error {
	records, err := m.repository.List(m.ctx)
	if err != nil {
		return err
	}
	for _, record := range records {
		if record.TaskID == "" || record.WorkspaceID == "" || record.SandboxID == "" {
			return errors.New("invalid remote task state record")
		}
		m.records[record.TaskID] = normalizePersistedRecord(record)
		m.taskOrder = append(m.taskOrder, record.TaskID)
	}
	return nil
}

func normalizePersistedRecord(record persistedRecord) persistedRecord {
	// Rows created before the durable creation pipeline are already execution
	// ready. Treat them as a synthetic completed creation run so upgrades never
	// replay their external side effects.
	if record.Creation.Status == "" {
		record.Creation.Status = CreationSucceeded
		record.Creation.Step = CreationDone
	}
	if record.RuntimeGeneration < 1 {
		record.RuntimeGeneration = 1
	}
	if record.ActiveExecutionGeneration < 1 {
		record.ActiveExecutionGeneration = 1
		if record.FinalSnapshot != nil && record.FinalSnapshot.ExecutionGeneration > 0 {
			record.ActiveExecutionGeneration = record.FinalSnapshot.ExecutionGeneration
		}
	}
	if record.RetentionExecutionGeneration < 1 && (record.TerminalAt != nil || record.RetainUntil != nil || record.FinalSnapshot != nil) {
		record.RetentionExecutionGeneration = record.ActiveExecutionGeneration
	}
	return record
}

func (m *Manager) addRecord(record *persistedRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, exists := m.records[record.TaskID]; exists {
		return errors.New("remote task record already exists")
	}
	saved, err := m.repository.Create(m.ctx, *record)
	if err != nil {
		return err
	}
	*record = saved
	m.records[record.TaskID] = saved
	return nil
}

func (m *Manager) updateRecord(record *persistedRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, exists := m.records[record.TaskID]
	if !exists || current.Revision != record.Revision {
		return errRecordConflict
	}
	saved, err := m.repository.Save(m.ctx, *record, record.Revision)
	if err != nil {
		return err
	}
	*record = saved
	m.records[record.TaskID] = saved
	return nil
}

func (m *Manager) removeRecord(ctx context.Context, record persistedRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if current, exists := m.records[record.TaskID]; exists && current.Revision != record.Revision {
		return errRecordConflict
	}
	if err := m.repository.Delete(ctx, record.TaskID, record.Revision); err != nil {
		return err
	}
	delete(m.records, record.TaskID)
	return nil
}

func (m *Manager) markRecordLost(taskID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, exists := m.records[taskID]
	if !exists || record.Lost {
		return
	}
	record.Lost = true
	saved, err := m.repository.Save(m.ctx, record, record.Revision)
	if err == nil {
		m.records[taskID] = saved
	}
}

func (m *Manager) recordsInOrder() []persistedRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	values := make([]persistedRecord, 0, len(m.records))
	for _, record := range m.records {
		values = append(values, record)
	}
	sort.Slice(values, func(i, j int) bool { return values[i].TaskID > values[j].TaskID })
	return values
}
