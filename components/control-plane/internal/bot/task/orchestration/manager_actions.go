package remotetask

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/recovery"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/mcp/mcpstdio"
	sandbox "github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
	"path/filepath"
	"strings"
	"time"
)

func liveRouteRunner(r *route) (runnerport.Client, error) {
	if r == nil {
		return nil, ErrSandboxRouteUnavailable
	}
	r.mu.RLock()
	runner, unavailable := r.runner, r.archived || r.lost || r.deleting
	r.mu.RUnlock()
	if unavailable || runner == nil {
		return nil, ErrSandboxRouteUnavailable
	}
	return runner, nil
}

func (m *Manager) Intervene(ctx context.Context, workspaceID, taskID, workNodeID, message string) error {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return err
	}
	runner, err := liveRouteRunner(route)
	if err != nil {
		return err
	}
	if err = m.authorizePersonalTaskContinuation(ctx, workspaceID, taskID); err != nil {
		return err
	}
	_, err = runner.ApplyCommand(ctx, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, RequestedByUserID: "control-plane", IdempotencyKey: operationKey("intervene", taskID), Command: runnerport.InterveneCommand{WorkNodeID: workNodeID, Message: message}})
	return mapRunnerPortError(err)
}

func (m *Manager) PauseTask(ctx context.Context, workspaceID, taskID, userID string) error {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return err
	}
	runner, err := liveRouteRunner(route)
	if err != nil {
		return err
	}
	_, err = runner.ApplyCommand(ctx, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, RequestedByUserID: userID, IdempotencyKey: operationKey("pause", taskID), Command: runnerport.PauseCommand{}})
	return mapRunnerPortError(err)
}

func (m *Manager) CancelTask(ctx context.Context, workspaceID, taskID, userID, reason string) error {
	var (
		record    persistedRecord
		hasRecord bool
	)
	if m.repository != nil {
		if loaded, err := m.repository.Get(ctx, taskID); err == nil {
			if loaded.WorkspaceID != workspaceID || loaded.DeletionPending {
				return ErrTaskNotFound
			}
			if isPersonalTask(loaded) {
				return m.cancelPersonalTask(ctx, loaded, workspaceID, userID)
			}
			record, hasRecord = loaded, true
		} else if !errors.Is(err, ErrTaskNotFound) {
			return err
		}
	}
	if m.recoveries != nil {
		active, err := m.recoveries.Active(ctx, recovery.Key{WorkspaceID: workspaceID, Kind: workflowRecoveryKind, RunID: taskID})
		if err != nil {
			return err
		}
		if active {
			return ErrStageNotResumable
		}
	}

	route, err := m.route(workspaceID, taskID)
	if err == nil {
		runner, runnerErr := liveRouteRunner(route)
		if runnerErr == nil {
			_, applyErr := runner.ApplyCommand(ctx, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, RequestedByUserID: userID, IdempotencyKey: operationKey("cancel", taskID), Command: runnerport.CancelCommand{Reason: strings.TrimSpace(reason)}})
			return mapRunnerPortError(applyErr)
		}
		err = runnerErr
	}
	if !hasRecord {
		return err
	}
	if errors.Is(err, ErrTaskNotFound) || errors.Is(err, ErrSandboxRouteUnavailable) {
		return m.cancelWithoutLiveRoute(ctx, record, reason)
	}
	return err
}

func (m *Manager) cancelWithoutLiveRoute(ctx context.Context, record persistedRecord, reason string) error {
	snapshot := cachedTaskSnapshot(record)
	if snapshot.Status == TaskCanceled {
		return nil
	}
	if record.FinalSnapshot != nil || terminalListStatus(snapshot.Status) {
		return ErrStageNotRunning
	}
	record, snapshot = buildCanceledPersistedRecord(record, snapshot, reason, m.nowTime())
	saved, err := m.repository.Save(ctx, record, record.Revision)
	if errors.Is(err, errRecordConflict) {
		if latest, getErr := m.repository.Get(ctx, record.TaskID); getErr == nil && cachedTaskSnapshot(latest).Status == TaskCanceled {
			return nil
		}
		return err
	}
	if err != nil {
		return err
	}
	m.cacheCreationRecord(saved)
	m.archiveCanceledRoute(record.TaskID, snapshot)
	return nil
}

func buildCanceledPersistedRecord(record persistedRecord, snapshot TaskSnapshot, reason string, now time.Time) (persistedRecord, TaskSnapshot) {
	snapshot.TaskID = record.TaskID
	snapshot.WorkspaceID = record.WorkspaceID
	snapshot.Status = TaskCanceled
	snapshot.RuntimeAvailable = false
	record.ActiveExecutionGeneration = max(record.ActiveExecutionGeneration, 1)
	record.RuntimeGeneration = max(record.RuntimeGeneration, 1)
	snapshot.ExecutionGeneration = record.ActiveExecutionGeneration
	snapshot.RuntimeGeneration = record.RuntimeGeneration
	applyCanceledCreationState(&record, &snapshot, reason, now)
	record.FinalSnapshot = &snapshot
	record.ListSnapshot = &snapshot
	record.TerminalAt = &now
	return record, snapshot
}

func applyCanceledCreationState(record *persistedRecord, snapshot *TaskSnapshot, reason string, now time.Time) {
	if record.Creation.Status == "" || record.Creation.Status == CreationSucceeded {
		return
	}
	msg := strings.TrimSpace(reason)
	if msg == "" {
		msg = "Canceled by user."
	}
	record.Creation.Status = CreationFailed
	record.Creation.Step = CreationDone
	record.Creation.UpdatedAt = now
	record.Creation.CompletedAt = &now
	record.Creation.Failure = &persistedCreationFailure{Code: "task.canceled", Step: CreationDone, Message: msg, Retryable: false}
	if snapshot.Creation == nil {
		return
	}
	snapshot.Creation.Status = CreationFailed
	snapshot.Creation.Phase = taskcontract.CreationDone
	snapshot.Creation.UpdatedAt = now
	snapshot.Creation.CompletedAt = &now
	snapshot.Creation.Failure = &CreationFailure{Code: "task.canceled", Message: msg, Retryable: false}
}

func (m *Manager) archiveCanceledRoute(taskID string, snapshot TaskSnapshot) {
	m.mu.RLock()
	rt := m.routes[taskID]
	m.mu.RUnlock()
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.last = snapshot.Clone()
	rt.archived = true
	rt.mu.Unlock()
}

func (m *Manager) PublishMergeRequest(ctx context.Context, workspaceID, taskID, _ string) (taskcontract.MergeRequestSnapshot, error) {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return taskcontract.MergeRequestSnapshot{}, err
	}
	runner, err := liveRouteRunner(route)
	if err != nil {
		return taskcontract.MergeRequestSnapshot{}, err
	}
	m.mu.RLock()
	record, exists := m.records[taskID]
	m.mu.RUnlock()
	if !exists || record.WorkspaceID != workspaceID || record.SandboxDeleted || record.Lost || record.Request.CreatedByUserID == "" {
		return taskcontract.MergeRequestSnapshot{}, ErrTaskNotFound
	}
	repositoryURL, err := normalizeRepositoryURL(record.Request.Repository)
	if err != nil {
		return taskcontract.MergeRequestSnapshot{}, err
	}
	// Publish credentials are deliberately re-resolved at the mutation boundary.
	// They travel only in this Runner request and are never stored in the Task
	// record, Snapshot, or route state.
	resolvedGit, err := m.resolveGit(ctx, record.Request.CreatedByUserID, repositoryURL, nil)
	if err != nil {
		return taskcontract.MergeRequestSnapshot{}, fmt.Errorf("refresh task Git credential: %w", err)
	}
	result, err := runner.PublishMergeRequest(ctx, runnerport.PublishMergeRequestRequest{
		ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID},
		Publish:        portPublish(m.publishConfig(resolvedGit)),
	})
	if err != nil {
		return taskcontract.MergeRequestSnapshot{}, mapRunnerPortError(err)
	}
	published := taskcontract.MergeRequestSnapshot{Provider: result.Provider, Branch: result.Branch, URL: result.URL, Number: result.Number}
	return published, m.persistPublishedMergeRequest(ctx, record, published)
}

// ApplyIDEIntent is the authenticated control-plane command-inbox boundary
// used by the embedded IDE. The browser never calls the Runner or ACP adapter
// directly, and the initiating user is retained in the Runner command.
func (m *Manager) ApplyIDEIntent(ctx context.Context, workspaceID, taskID, workNodeID, userID, intent, message string) error {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return err
	}
	runner, err := liveRouteRunner(route)
	if err != nil {
		return err
	}
	var command runnerport.Command
	switch intent {
	case "followup":
		command = runnerport.SendMessageCommand{WorkNodeID: workNodeID, Message: message}
	case "intervene":
		command = runnerport.InterveneCommand{WorkNodeID: workNodeID, Message: message}
	case "stop":
		command = runnerport.StopSessionCommand{WorkNodeID: workNodeID}
	default:
		return ErrInvalidIDEIntent
	}
	if intent != "stop" {
		if err := m.authorizePersonalTaskContinuation(ctx, workspaceID, taskID); err != nil {
			return err
		}
	}
	_, err = runner.ApplyCommand(ctx, runnerport.ApplyCommandRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, RequestedByUserID: userID, IdempotencyKey: operationKey("ide-"+intent, taskID), Command: command})
	return mapRunnerPortError(err)
}

// RestartStage is the legacy compatibility spelling for an empty-directive
// Resume. New callers use ResumeStage so every recovery creates a fenced
// execution generation and follows the same retention and side-effect gates.
// RestartStage 保留旧入口语义，身份和幂等键沿用当前请求；恢复由同一持久协议处理。
func (m *Manager) RestartStage(ctx context.Context, input ResumeStageInput) error {
	return m.ResumeStage(ctx, input)
}

func newResumeDirective(input ResumeStageInput) (*ResumeDirective, error) {
	if input.Text == "" && input.Markdown == "" {
		return nil, nil
	}
	id, err := randomID("resume-")
	if err != nil {
		return nil, err
	}
	directive := &ResumeDirective{ID: id, TargetWorkNodeID: input.WorkNodeID, Text: input.Text, Markdown: input.Markdown, Filename: input.Filename, CreatedBy: input.CreatedByUserID, CreatedAt: time.Now().UTC()}
	if input.Text != "" {
		directive.TextSize = int64(len([]byte(input.Text)))
		directive.TextSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(input.Text)))
	}
	if input.Markdown != "" {
		directive.MarkdownSize = int64(len([]byte(input.Markdown)))
		directive.MarkdownSHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(input.Markdown)))
	}
	if err := directive.Validate(input.WorkNodeID); err != nil {
		return nil, err
	}
	return directive, nil
}

func (m *Manager) ReadEventContent(ctx context.Context, workspaceID, taskID, contentID string, offset int64, limit int) (EventContentChunk, error) {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return EventContentChunk{}, err
	}
	pageLimit, err := requirePageLimit(limit, ErrInvalidEventContent)
	if err != nil {
		return EventContentChunk{}, err
	}
	runner, closeAfter := m.eventContentRunner(route, workspaceID, taskID)
	if runner == nil {
		return EventContentChunk{}, ErrSandboxRouteUnavailable
	}
	if closeAfter {
		defer closeRunner(runner)
	}
	chunk, err := runner.ReadEventContent(ctx, runnerport.ReadEventContentRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, ContentRef: contentID, Offset: offset, Limit: pageLimit})
	if err != nil {
		return EventContentChunk{}, mapRunnerPortError(err)
	}
	return EventContentChunk{ID: chunk.ContentRef, Offset: chunk.Offset, Data: string(chunk.Content), NextOffset: chunk.NextOffset, Size: chunk.Size, Done: chunk.EOF}, nil
}

func (m *Manager) ListStageFiles(ctx context.Context, workspaceID, taskID, workNodeID string, scope StageFileScope) (StageFileList, error) {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return StageFileList{}, err
	}
	runner, err := liveRouteRunner(route)
	if err != nil {
		return StageFileList{}, ErrStageFilesUnavailable
	}
	portScope, err := portStageFileScope(scope)
	if err != nil {
		return StageFileList{}, err
	}
	files, err := runner.ListStageFiles(ctx, runnerport.ListStageFilesRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, WorkNodeID: workNodeID, Scope: portScope})
	if err != nil {
		return StageFileList{}, mapRunnerPortError(err)
	}
	return stageFileList(files, scope), nil
}

func (m *Manager) ReadStageFile(ctx context.Context, workspaceID, taskID, workNodeID string, scope StageFileScope, path string, offset int64, limit int) (StageFileChunk, error) {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return StageFileChunk{}, err
	}
	runner, err := liveRouteRunner(route)
	if err != nil {
		return StageFileChunk{}, ErrStageFilesUnavailable
	}
	portScope, err := portStageFileScope(scope)
	if err != nil {
		return StageFileChunk{}, err
	}
	pageLimit, err := requirePageLimit(limit, ErrInvalidStageFile)
	if err != nil {
		return StageFileChunk{}, err
	}
	chunk, err := runner.ReadStageFile(ctx, runnerport.ReadStageFileRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, WorkNodeID: workNodeID, Scope: portScope, Path: path, Offset: offset, Limit: pageLimit})
	if err != nil {
		return StageFileChunk{}, mapRunnerPortError(err)
	}
	mediaType, text := chunk.MediaType, chunk.Text
	if mediaType == "" {
		mediaType, text = runnercontract.StageFileMediaType(chunk.Path), runnercontract.StageFileLikelyText(chunk.Content, chunk.Path)
	}
	digestAlgorithm := chunk.DigestAlgorithm
	if digestAlgorithm == "" {
		if scope == StageFileCode {
			digestAlgorithm = "git-object"
		} else {
			digestAlgorithm = "sha256"
		}
	}
	return StageFileChunk{StageFile: StageFile{Path: chunk.Path, Name: filepath.Base(chunk.Path), Size: chunk.SizeBytes, Digest: chunk.Digest, DigestAlgorithm: digestAlgorithm, MediaType: mediaType, Text: text}, WorkNodeID: chunk.WorkNodeID, Scope: scope, Revision: chunk.Revision, Offset: chunk.Offset, DataBase64: base64.StdEncoding.EncodeToString(chunk.Content), NextOffset: chunk.NextOffset, Done: chunk.EOF}, nil
}

func (m *Manager) ReadTaskDiff(ctx context.Context, workspaceID, taskID, workNodeID string, offset int64, limit int) (taskcontract.TaskDiffChunk, error) {
	route, err := m.route(workspaceID, taskID)
	if err != nil {
		return taskcontract.TaskDiffChunk{}, err
	}
	runner, err := liveRouteRunner(route)
	if err != nil {
		return taskcontract.TaskDiffChunk{}, ErrStageFilesUnavailable
	}
	pageLimit, err := requirePageLimit(limit, ErrInvalidStageFile)
	if err != nil || workNodeID == "" || offset < 0 {
		return taskcontract.TaskDiffChunk{}, ErrInvalidStageFile
	}
	chunk, err := runner.ReadTaskDiff(ctx, runnerport.ReadTaskDiffRequest{ExecutionScope: runnerport.ExecutionScope{WorkspaceID: workspaceID, TaskID: taskID}, WorkNodeID: workNodeID, Offset: offset, Limit: pageLimit})
	if err != nil {
		return taskcontract.TaskDiffChunk{}, mapRunnerPortError(err)
	}
	return taskcontract.TaskDiffChunk{WorkNodeID: workNodeID, BaseRevision: chunk.BaseRevision, Revision: chunk.Revision, Offset: chunk.Offset, Data: base64.StdEncoding.EncodeToString(chunk.Content), NextOffset: chunk.NextOffset, Done: chunk.EOF}, nil
}

func closedEvents() <-chan TaskEvent {
	channel := make(chan TaskEvent)
	close(channel)
	return channel
}

// KnowledgeParticipationContext reads durable execution identity without
// contacting a running Sandbox. Historical queries must survive its shutdown.
type KnowledgeParticipationContext struct {
	RunID, FlowID, FlowVersion, OwnerID string
	WorkNodes                           []string
}

func (m *Manager) KnowledgeParticipation(ctx context.Context, workspaceID, taskID string) (KnowledgeParticipationContext, error) {
	record, err := m.repository.Get(ctx, taskID)
	if err != nil || record.WorkspaceID != workspaceID || record.DeletionPending {
		return KnowledgeParticipationContext{}, ErrTaskNotFound
	}
	out := KnowledgeParticipationContext{RunID: taskID, FlowID: record.Request.FlowID, FlowVersion: record.Request.FlowVersion, OwnerID: record.Request.CreatedByUserID, WorkNodes: []string{}}
	if record.Request.ExecutableFlow != nil {
		for _, node := range record.Request.ExecutableFlow.WorkNodes {
			out.WorkNodes = append(out.WorkNodes, node.ID)
		}
	}
	if run, runErr := m.ResolveObservabilityRunByTask(ctx, workspaceID, taskID); runErr == nil {
		out.RunID = run.RunID
	}
	return out, nil
}

type taskDiagnosticLogReader interface {
	ReadDiagnosticLogs(context.Context, runnercontract.DiagnosticLogsRequest) (runnercontract.DiagnosticLogs, error)
}

// ReadDiagnosticLogs 通过已有任务路由到 Sandbox Runner；无路由时不自动恢复或重建。
// Workspace 不匹配返回 NotFound，旧 Runner 返回能力不可用，不降级为命令执行。
func (m *Manager) ReadDiagnosticLogs(ctx context.Context, request runnercontract.DiagnosticLogsRequest) (runnercontract.DiagnosticLogs, error) {
	if !request.Valid() {
		return runnercontract.DiagnosticLogs{}, ErrInvalidStageFile
	}
	route, err := m.route(request.WorkspaceID, request.TaskID)
	if err != nil {
		return runnercontract.DiagnosticLogs{}, err
	}
	reader, ok := route.runner.(taskDiagnosticLogReader)
	if !ok {
		return runnercontract.DiagnosticLogs{}, runnercontract.ErrDiagnosticLogsUnavailable
	}
	result, err := reader.ReadDiagnosticLogs(ctx, request)
	return result, mapRunnerPortError(err)
}

func validateArtifactStdio(configuration artifactruntime.Configuration, content artifactMCPConfiguration, lock sandbox.CapabilityLock) (bool, error) {
	for _, frozen := range lock.StdioMCP {
		if frozen.ID != configuration.Binding.ID || configuration.Binding.Version != "current" && frozen.Version != configuration.Binding.Version {
			continue
		}
		server, ok := content.MCPServers[frozen.ServerName]
		if !ok || configuration.MCPGateway || server.URL != "" || len(server.Headers) > 0 {
			return true, errors.New("invalid frozen stdio MCP configuration")
		}
		return true, mcpstdio.Match(mcpstdio.Server{Command: server.Command, Args: server.Args, Env: server.Env}, frozen)
	}
	return false, nil
}

// validateNewCodePromotion 只用于新计划创建；历史冻结图继续按原合同读取。
func validateNewCodePromotion(flow ExecutableFlow) error {
	dependencies := make(map[string][]string, len(flow.WorkNodes))
	var writers []string
	for _, node := range flow.WorkNodes {
		dependencies[node.ID] = node.DependsOn
		if node.PromoteChanges {
			writers = append(writers, node.ID)
		}
	}
	return executionmanifest.ValidateCodePromotionOrder(dependencies, writers)
}
