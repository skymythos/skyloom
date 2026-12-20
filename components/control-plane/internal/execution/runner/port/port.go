package runnerport

import "context"

// Client is the Control Plane port for one task-scoped Runner. The interface
// stays small by expressing all mutations through one command sum type and all
// transport streaming through ordinary Go channels/readers.
type Client interface {
	Health(context.Context) error
	StartExecution(context.Context, StartExecutionRequest) (StartExecutionResult, error)
	GetExecution(context.Context, ExecutionScope) (Execution, error)
	WatchExecution(context.Context, WatchExecutionRequest) (Subscription, error)
	ApplyCommand(context.Context, ApplyCommandRequest) (Execution, error)
	ReadEventContent(context.Context, ReadEventContentRequest) (EventContentChunk, error)
	ListStageFiles(context.Context, ListStageFilesRequest) (StageFileList, error)
	ReadStageFile(context.Context, ReadStageFileRequest) (StageFileChunk, error)
	ReadTaskDiff(context.Context, ReadTaskDiffRequest) (TaskDiffChunk, error)
	PublishMergeRequest(context.Context, PublishMergeRequestRequest) (MergeRequest, error)
	ExportRuntime(context.Context, ExportRuntimeRequest) (ExportedRuntime, error)
	ImportRuntime(context.Context, ImportRuntimeRequest) (RuntimeArchiveManifest, error)
	VerifyRuntimeRestore(context.Context, VerifyRuntimeRestoreRequest) (Execution, error)
	Close() error
}

// CommandResultReader 用原始命令身份只读核对源端结果。与 Client 分离使旧
// Runner 保持兼容；不支持此能力时不可把 ApplyCommand 当查询使用。
type CommandResultReader interface {
	GetCommandResult(context.Context, ApplyCommandRequest) (CommandResult, error)
}
