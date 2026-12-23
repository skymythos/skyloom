package taskcontract

import (
	"context"

	runtimesnapshot "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/snapshot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/observability/run"
	observability "github.com/SkyMythos-ai/fusion-harness/libraries/platform/telemetry"
)

// Application is the explicit composition root for the Task application.
// Optional product capabilities are represented by nil typed ports, never by
// runtime type assertions against TaskService.
type Application struct {
	PersonalTasks       PersonalTaskService
	Workspace           TaskWorkspaceService
	ConversationArchive ConversationArchiveService
	TaskLearningRetry   TaskLearningRetryService
	Tasks               TaskService
	SessionModels       SessionModelService
	Demo                DemoService
	Events              EventService
	Runtime             RuntimeService
	Observability       ObservabilityService
	ObservabilityRuns   ObservabilityRunService
	RuntimeRestore      RuntimeRestoreService
	StageRestart        StageRestartService
	StageResume         StageResumeService
	RecoveryCommands    TaskRecoveryService
	UserQuestions       TaskQuestionService
	CompletionApproval  CompletionApprovalService
	IDEIntent           IDEIntentService
	TaskControl         TaskControlService
	TaskPublish         TaskPublishService
}

type TaskLearningRetryService interface {
	RetryTaskLearning(context.Context, string, string, string, string) error
}

// PersonalTaskService is only exposed by the authenticated browser transport.
type PersonalTaskService interface {
	CreatePersonal(context.Context, CreateRequest) (string, error)
}

type TaskService interface {
	Create(context.Context, CreateRequest) (string, error)
	Rebuild(context.Context, string, string, string) (string, error)
	RetryCreation(context.Context, string, string) error
	Delete(context.Context, string, string) error
	List(context.Context, ListQuery) (ListPage, error)
	Snapshot(context.Context, string, string) (Snapshot, error)
	Intervene(context.Context, string, string, string, string) error
	QueueMessage(context.Context, string, string, string, string) error
	ReadEventContent(context.Context, string, string, string, int64, int) (EventContentChunk, error)
	ListStageFiles(context.Context, string, string, string, StageFileScope) (StageFileList, error)
	ReadStageFile(context.Context, string, string, string, StageFileScope, string, int64, int) (StageFileChunk, error)
	ReadTaskDiff(context.Context, string, string, string, int64, int) (TaskDiffChunk, error)
}
type DemoService interface {
	StartDemo(context.Context) (string, error)
}
type EventService interface {
	Subscribe(context.Context, string, string, uint64) (Subscription, error)
}
type RuntimeService interface {
	RuntimeSnapshot(context.Context, string, string) (FrozenRuntime, error)
	ListRuntimeInstances(context.Context, string) ([]RuntimeInstance, error)
	GetRuntimeInstance(context.Context, string, string) (RuntimeInstance, error)
}
type ObservabilityService interface {
	Observability(context.Context, string, string) (observability.Report, error)
}
type ObservabilityRunService interface {
	ListObservabilityRuns(context.Context, string) ([]observabilityrun.Run, error)
	ResolveObservabilityRunByTask(context.Context, string, string) (observabilityrun.Run, error)
	GetObservabilityRun(context.Context, string, string) (ObservabilityRunDetail, error)
	PurgeObservabilityRun(context.Context, string, string, string) error
}
type RuntimeRestoreService interface {
	ListRuntimeSnapshots(context.Context, string, string) ([]runtimesnapshot.SnapshotRecord, error)
	RestoreRuntime(context.Context, RestoreRequest) (Snapshot, error)
}
type StageRestartService interface {
	RestartStage(context.Context, ResumeStageInput) error
}
type StageResumeService interface {
	ResumeStage(context.Context, ResumeStageInput) error
}
type CompletionApprovalService interface {
	DecideCompletionApproval(context.Context, CompletionApprovalInput) error
}
type IDEIntentService interface {
	ApplyIDEIntent(context.Context, string, string, string, string, string, string) error
}
type TaskControlService interface {
	PauseTask(context.Context, string, string, string) error
	CancelTask(context.Context, string, string, string, string) error
}
type TaskPublishService interface {
	PublishMergeRequest(context.Context, string, string, string) (MergeRequestSnapshot, error)
}

// SessionModelService sends a follow-up with an explicitly authorized model.
type SessionModelService interface {
	SendSessionMessageWithModel(context.Context, string, string, string, string, string, string, ModelRef, bool) error
}

// TaskRecoveryService 只读持久恢复命令的处理结果。
type TaskRecoveryService interface {
	RecoveryStatus(context.Context, string, string, string) (RecoveryOperation, error)
}
