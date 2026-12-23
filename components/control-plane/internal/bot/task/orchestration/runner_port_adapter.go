package remotetask

import (
	"errors"
	"path/filepath"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	runnercontract "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
)

func executionSnapshot(value runnerport.Execution) TaskSnapshot {
	result := TaskSnapshot{
		Questions: value.Questions,
		TaskID:    value.TaskID, WorkspaceID: value.WorkspaceID,
		Status: taskStatus(value.Status), RuntimeAvailable: true,
		RuntimeGeneration: int(value.RuntimeGeneration), ExecutionGeneration: int(value.ExecutionGeneration),
		WorkNodes: make([]StageSnapshot, 0, len(value.WorkNodes)),
	}
	if publication := value.MergeRequest; publication != nil {
		result.MergeRequest = &taskcontract.MergeRequestSnapshot{Provider: publication.Provider, Branch: publication.Branch, URL: publication.URL, Number: publication.Number}
	}
	byStage := make(map[string]int, len(value.WorkNodes))
	for _, worknode := range value.WorkNodes {
		result.WorkNodes = append(result.WorkNodes, StageSnapshot{ID: worknode.ID, Status: stageStatus(worknode.Status), Attempt: int(worknode.Attempt), Generation: int(worknode.Generation), Failure: worknode.FailureMessage, CodeRevision: worknode.CodeRevision, Result: worknode.Result})
		byStage[worknode.ID] = len(result.WorkNodes) - 1
	}
	for _, artifact := range value.Artifacts {
		index, ok := byStage[artifact.WorkNodeID]
		if !ok {
			continue
		}
		converted := ArtifactSnapshot{Name: artifact.Name, Path: artifact.Path, Size: artifact.SizeBytes, SHA256: artifact.Digest}
		worknode := &result.WorkNodes[index]
		if artifact.Attempt == 0 || int(artifact.Attempt) == worknode.Attempt {
			worknode.Artifacts = append(worknode.Artifacts, converted)
		}
	}
	if pending := value.PendingApproval; pending != nil {
		result.PendingApproval = &taskcontract.PendingApproval{
			ID: pending.ID, WorkNodeID: pending.WorkNodeID, Attempt: int(pending.Attempt),
			ExecutionGeneration: int(pending.ExecutionGeneration), RequestedAt: pending.RequestedAt, ExpiresAt: pending.ExpiresAt,
			Artifact: ArtifactSnapshot{Name: pending.Artifact.Name, Path: pending.Artifact.Path, Size: pending.Artifact.SizeBytes, SHA256: pending.Artifact.Digest},
		}
	}
	return result
}

func taskStatus(value runnerport.ExecutionStatus) TaskStatus {
	if value == runnerport.ExecutionPaused {
		return TaskPaused
	}
	if value == runnerport.ExecutionCompleted {
		return TaskCompleted
	}
	if value == runnerport.ExecutionFailed {
		return TaskFailed
	}
	if value == runnerport.ExecutionCanceled {
		return TaskCanceled
	}
	return TaskRunning
}

func stageStatus(value runnerport.StageStatus) StageStatus {
	switch value {
	case runnerport.StageRunning:
		return StageRunning
	case runnerport.StageCompleted:
		return StageCompleted
	case runnerport.StageFailed:
		return StageFailed
	case runnerport.StageSuperseded:
		return StageSuperseded
	default:
		return StagePending
	}
}

func taskEvent(value runnerport.Event) TaskEvent {
	result := TaskEvent{TaskID: value.TaskID, Seq: value.Sequence, At: value.OccurredAt, Type: string(value.Type), WorkNodeID: value.WorkNodeID, Attempt: int(value.Attempt)}
	if value.ContentRef != "" {
		result.Content = &ContentRef{ID: value.ContentRef}
	}
	if value.Execution != nil {
		snapshot := executionSnapshot(*value.Execution)
		result.Snapshot = &snapshot
	}
	if session := value.Session; session != nil {
		result.SchemaVersion = session.SchemaVersion
		result.Type = session.EventType
		result.SessionID = session.SessionID
		result.Message = session.Message
		result.Summary = session.Summary
		result.ToolName = session.ToolName
		result.ToolCallID = session.ToolCallID
		result.DurationMS = session.DurationMillis
		result.InputTokens = session.InputTokens
		result.OutputTokens = session.OutputTokens
		result.ReasoningTokens = session.ReasoningTokens
		result.CacheReadTokens = session.CacheReadTokens
		result.CacheWriteTokens = session.CacheWriteTokens
		result.ProviderID = session.ProviderID
		result.ModelID = session.ModelID
		result.Runtime = session.Runtime
		result.AgentName = session.AgentName
		result.Data = append(result.Data[:0], session.DataJSON...)
		if session.ContentID != "" {
			result.Content = &ContentRef{ID: session.ContentID, Size: session.ContentSize, SHA256: session.ContentSHA256, PreviewBytes: int(session.ContentPreview)}
		}
	}
	return result
}

func portPublish(value PublishConfig) runnerport.PublishConfig {
	return runnerport.PublishConfig{GitToken: value.GitToken, Provider: value.Provider, BaseURL: value.BaseURL, APIBaseURL: value.APIBaseURL, ProxyAddress: value.ProxyAddress, ProxyUser: value.ProxyUser, ProxyToken: value.ProxyToken}
}

func portGit(value GitSelection) runnerport.GitSelection {
	return runnerport.GitSelection{ConnectorID: value.ConnectorID, ConnectorRevision: value.ConnectorRevision, CredentialRevision: value.CredentialRevision, Provider: value.Provider, RepositoryAuthority: value.RepositoryAuthority, BaseRevision: value.BaseRevision}
}

func portDirective(value *ResumeDirective) *runnerport.ResumeDirective {
	if value == nil {
		return nil
	}
	return &runnerport.ResumeDirective{ID: value.ID, TargetWorkNodeID: value.TargetWorkNodeID, Text: value.Text, TextSHA256: value.TextSHA256, TextSize: value.TextSize, Markdown: value.Markdown, MarkdownSHA256: value.MarkdownSHA256, MarkdownSize: value.MarkdownSize, Filename: value.Filename, CreatedBy: value.CreatedBy, CreatedAt: value.CreatedAt}
}

func portManifest(value RuntimeArchiveManifest) runnerport.RuntimeArchiveManifest {
	return runnerport.RuntimeArchiveManifest{Version: uint32(value.Version), TaskID: value.TaskID, WorkspaceID: value.WorkspaceID, RuntimeGeneration: uint64(value.RuntimeGeneration), ExecutionGeneration: uint64(value.ExecutionGeneration), CreatedAt: value.CreatedAt}
}

func runtimeManifest(value runnerport.RuntimeArchiveManifest) RuntimeArchiveManifest {
	return RuntimeArchiveManifest{Version: int(value.Version), TaskID: value.TaskID, WorkspaceID: value.WorkspaceID, RuntimeGeneration: int(value.RuntimeGeneration), ExecutionGeneration: int(value.ExecutionGeneration), CreatedAt: value.CreatedAt}
}

func portStageFileScope(scope StageFileScope) (runnerport.StageFileScope, error) {
	switch scope {
	case StageFileCode:
		return runnerport.StageFileWorkspace, nil
	case StageFileArtifact:
		return runnerport.StageFileArtifacts, nil
	default:
		return "", ErrInvalidStageFile
	}
}

func stageFileList(value runnerport.StageFileList, scope StageFileScope) StageFileList {
	result := StageFileList{WorkNodeID: value.WorkNodeID, Scope: scope, Revision: value.Revision, Files: make([]StageFile, 0, len(value.Files))}
	for _, file := range value.Files {
		mediaType, text := file.MediaType, file.Text
		if mediaType == "" {
			mediaType, text = runnercontract.StageFileMediaType(file.Path), runnercontract.StageFileLikelyTextPath(file.Path)
		}
		digestAlgorithm := file.DigestAlgorithm
		if digestAlgorithm == "" {
			if scope == StageFileCode {
				digestAlgorithm = "git-object"
			} else {
				digestAlgorithm = "sha256"
			}
		}
		result.Files = append(result.Files, StageFile{Path: file.Path, Name: filepath.Base(file.Path), Size: file.SizeBytes, Digest: file.Digest, DigestAlgorithm: digestAlgorithm, MediaType: mediaType, Text: text})
	}
	return result
}

func operationKey(kind, taskID string) string {
	value, err := randomID(kind + "-" + taskID + "-")
	if err != nil {
		return kind + ":" + taskID
	}
	return value
}

func mapRunnerPortError(err error) error {
	switch {
	case errors.Is(err, runnerport.ErrSessionContinuationUnavailable):
		return taskcontract.ErrSessionContinuationUnavailable
	case errors.Is(err, runnerport.ErrSessionContinuationBusy):
		return taskcontract.ErrSessionContinuationBusy
	case err == nil:
		return nil
	case errors.Is(err, runnerport.ErrTaskNotFound):
		return ErrTaskNotFound
	case errors.Is(err, runnerport.ErrSessionChanged):
		return taskcontract.ErrSessionChanged
	case errors.Is(err, runnerport.ErrSessionModelUnavailable):
		return taskcontract.ErrSessionModelUnavailable
	case errors.Is(err, runnerport.ErrStageNotRunning):
		return ErrStageNotRunning
	case errors.Is(err, runnerport.ErrStageNotRestartable):
		return ErrStageNotRestartable
	case errors.Is(err, runnerport.ErrStageNotResumable):
		return ErrStageNotResumable
	case errors.Is(err, runnerport.ErrResumeBlocked):
		return ErrResumeBlocked
	case errors.Is(err, runnerport.ErrSideEffectConfirmationRequired):
		return ErrSideEffectConfirmationRequired
	case errors.Is(err, runnerport.ErrEventContentNotFound):
		return ErrEventContentNotFound
	case errors.Is(err, runnerport.ErrInvalidEventContent):
		return ErrInvalidEventContent
	case errors.Is(err, runnerport.ErrStageFileNotFound):
		return ErrStageFileNotFound
	case errors.Is(err, runnerport.ErrStageFilesUnavailable):
		return ErrStageFilesUnavailable
	case errors.Is(err, runnerport.ErrInvalidStageFile):
		return ErrInvalidStageFile
	case errors.Is(err, runnerport.ErrRuntimeArchiveInvalid):
		return ErrRuntimeArchiveInvalid
	case errors.Is(err, runnerport.ErrRuntimeArchiveAssigned):
		return ErrRuntimeArchiveAssigned
	default:
		return err
	}
}

func requirePageLimit(limit int, invalid error) (int32, error) {
	if limit < 1 || int64(limit) > int64(^uint32(0)>>1) {
		return 0, invalid
	}
	return int32(limit), nil
}
