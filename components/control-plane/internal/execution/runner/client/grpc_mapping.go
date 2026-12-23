package runnerclient

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/gen/go/fusion/runner/v1"
	runnerv1semantic "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	uq "github.com/SkyMythos-ai/fusion-harness/contracts/userquestion/v1"
	workspacecheckpoint "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/checkpoint/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func protoStartRequest(value runnerport.StartExecutionRequest) (*runnerv1.StartExecutionRequest, error) {
	if value.Spec.ManifestSchema != executionmanifest.APIVersion {
		return nil, fmt.Errorf("%w: unsupported execution Manifest schema", runnerport.ErrInvalidRequest)
	}
	if _, err := executionmanifest.DecodeStrict(value.Spec.ManifestYAML, value.Spec.ManifestSHA256); err != nil {
		return nil, fmt.Errorf("%w: %v", runnerport.ErrInvalidRequest, err)
	}
	spec := protoFrozenSpec(value.Spec)
	digest, err := digestFrozenSpec(spec)
	if err != nil {
		return nil, err
	}
	if value.Spec.SpecDigest != "" && value.Spec.SpecDigest != digest {
		return nil, fmt.Errorf("%w: frozen execution spec digest mismatch", runnerport.ErrInvalidRequest)
	}
	spec.SpecDigest = digest
	return &runnerv1.StartExecutionRequest{Spec: spec, IdempotencyKey: value.IdempotencyKey, Bootstrap: &runnerv1.ExecutionBootstrap{Publish: protoPublish(value.Publish)}}, nil
}

func protoFrozenSpec(value runnerport.FrozenExecutionSpec) *runnerv1.FrozenExecutionSpec {
	return &runnerv1.FrozenExecutionSpec{
		ManifestSchema:     value.ManifestSchema,
		ManifestYaml:       append([]byte(nil), value.ManifestYAML...),
		ManifestSha256:     value.ManifestSHA256,
		FrozenAtUnixMillis: unixMillis(value.FrozenAt),
	}
}

func protoGit(value runnerport.GitSelection) *runnerv1.GitSelection {
	return &runnerv1.GitSelection{ConnectorId: value.ConnectorID, ConnectorRevision: value.ConnectorRevision, CredentialRevision: value.CredentialRevision, Provider: value.Provider, RepositoryAuthority: value.RepositoryAuthority, BaseRevision: value.BaseRevision}
}

func protoPublish(value runnerport.PublishConfig) *runnerv1.PublishConfig {
	return &runnerv1.PublishConfig{GitToken: value.GitToken, Provider: value.Provider, ApiBaseUrl: value.APIBaseURL, ProxyAddress: value.ProxyAddress, ProxyUser: value.ProxyUser, ProxyToken: value.ProxyToken}
}

func protoCommand(value runnerport.Command) (*runnerv1.ExecutionCommand, error) {
	switch command := value.(type) {
	case runnerport.PauseCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_Pause{Pause: &runnerv1.PauseCommand{}}}, nil
	case runnerport.CancelCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_Cancel{Cancel: &runnerv1.CancelCommand{Reason: command.Reason}}}, nil
	case runnerport.RestartStageCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_RestartStage{RestartStage: &runnerv1.RestartStageCommand{WorkNodeId: command.WorkNodeID, Git: protoGit(command.Git), Publish: protoPublish(command.Publish)}}}, nil
	case runnerport.ResumeStageCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_ResumeStage{ResumeStage: &runnerv1.ResumeStageCommand{WorkNodeId: command.WorkNodeID, Instruction: command.Instruction, ExpectedExecutionGeneration: command.ExpectedExecutionGeneration, ExpectedAttempt: int64(command.ExpectedAttempt), ExpectedSessionId: command.ExpectedSessionID, ExpectedRuntimeGeneration: int64(command.ExpectedRuntimeGeneration), Directive: protoDirective(command.Directive), Git: protoGit(command.Git), Publish: protoPublish(command.Publish), ConfirmSideEffects: command.ConfirmSideEffects}}}, nil
	case runnerport.SendMessageCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_SendMessage{SendMessage: &runnerv1.SendMessageCommand{WorkNodeId: command.WorkNodeID, Message: command.Message}}}, nil
	case runnerport.InterveneCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_Intervene{Intervene: &runnerv1.InterveneCommand{WorkNodeId: command.WorkNodeID, Message: command.Message}}}, nil
	case runnerport.SessionQueueCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_SessionQueue{SessionQueue: &runnerv1.SessionQueueCommand{WorkNodeId: command.WorkNodeID, ControlJson: command.ControlJSON, ComposerRuntimeJson: command.ComposerRuntimeJSON}}}, nil
	case runnerport.SessionModelMessageCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_SessionModelMessage{SessionModelMessage: &runnerv1.SessionModelMessageCommand{WorkNodeId: command.WorkNodeID, Message: command.Message, ModelSelectionJson: command.ModelSelectionJSON, ExpectedSessionId: command.ExpectedSessionID, ExpectedAttempt: int64(command.ExpectedAttempt), ExpectedExecutionGeneration: command.ExpectedExecutionGeneration, ExpectedRuntimeGeneration: int64(command.ExpectedRuntimeGeneration), Force: command.Force, MessageId: command.MessageID, ComposerRuntimeJson: command.ComposerRuntimeJSON}}}, nil
	case runnerport.StopSessionCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_StopSession{StopSession: &runnerv1.StopSessionCommand{WorkNodeId: command.WorkNodeID}}}, nil
	case runnerport.RespondQuestionCommand:
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_RespondQuestion{RespondQuestion: &runnerv1.RespondQuestionCommand{
			QuestionId: command.QuestionID, Action: command.Action, AnswersJson: append([]byte(nil), command.Answers...), ExpectedRevision: command.ExpectedRevision,
			WorkNodeId: command.WorkNodeID, Attempt: command.Attempt, ExpectedExecutionGeneration: command.ExpectedExecutionGeneration,
		}}}, nil
	case runnerport.ApprovalDecisionCommand:
		decision, err := protoApprovalDecision(command.Decision)
		if err != nil {
			return nil, err
		}
		return &runnerv1.ExecutionCommand{Command: &runnerv1.ExecutionCommand_ApprovalDecision{ApprovalDecision: &runnerv1.ApprovalDecisionCommand{
			ApprovalId: command.ApprovalID, ExpectedExecutionGeneration: command.ExpectedExecutionGeneration,
			ExpectedArtifactDigest: command.ExpectedArtifactDigest, ExpectedRequestedAt: optionalApprovalTimestamp(command.ExpectedRequestedAt), ExpectedWorkNodeId: command.ExpectedWorkNodeID,
			Decision: decision, Reason: command.Reason, Publish: protoPublish(command.Publish),
		}}}, nil
	default:
		return nil, fmt.Errorf("%w: unsupported command type %T", runnerport.ErrInvalidRequest, value)
	}
}

func protoApprovalDecision(value runnerport.ApprovalDecision) (runnerv1.ApprovalDecision, error) {
	switch value {
	case runnerport.ApprovalApprove:
		return runnerv1.ApprovalDecision_APPROVAL_DECISION_APPROVE, nil
	case runnerport.ApprovalRequestChanges:
		return runnerv1.ApprovalDecision_APPROVAL_DECISION_REQUEST_CHANGES, nil
	case runnerport.ApprovalReject:
		return runnerv1.ApprovalDecision_APPROVAL_DECISION_REJECT, nil
	case runnerport.ApprovalTimeout:
		return runnerv1.ApprovalDecision_APPROVAL_DECISION_TIMEOUT, nil
	default:
		return runnerv1.ApprovalDecision_APPROVAL_DECISION_UNSPECIFIED, fmt.Errorf("%w: unsupported approval decision %q", runnerport.ErrInvalidRequest, value)
	}
}

func protoDirective(value *runnerport.ResumeDirective) *runnerv1.ResumeDirective {
	if value == nil {
		return nil
	}
	return &runnerv1.ResumeDirective{Id: value.ID, TargetWorkNodeId: value.TargetWorkNodeID, Text: value.Text, TextSha256: value.TextSHA256, TextSize: value.TextSize, Markdown: value.Markdown, MarkdownSha256: value.MarkdownSHA256, MarkdownSize: value.MarkdownSize, Filename: value.Filename, CreatedBy: value.CreatedBy, CreatedAtUnixMillis: unixMillis(value.CreatedAt)}
}

func execution(value *runnerv1.ExecutionProjection) (runnerport.Execution, error) {
	if value == nil || strings.TrimSpace(value.GetTaskId()) == "" || strings.TrimSpace(value.GetWorkspaceId()) == "" {
		return runnerport.Execution{}, fmt.Errorf("%w: incomplete execution projection", runnerport.ErrProtocolViolation)
	}
	statusValue, err := executionStatus(value.GetStatus())
	if err != nil {
		return runnerport.Execution{}, err
	}
	result := runnerport.Execution{TaskID: value.GetTaskId(), WorkspaceID: value.GetWorkspaceId(), Status: statusValue, RuntimeGeneration: value.GetRuntimeGeneration(), ExecutionGeneration: value.GetExecutionGeneration(), LastEventSequence: value.GetLastEventSequence(), FailureCode: value.GetFailureCode(), FailureMessage: value.GetFailureMessage(), WorkNodes: make([]runnerport.WorkNode, 0, len(value.GetWorknodes())), Artifacts: make([]runnerport.Artifact, 0, len(value.GetArtifacts()))}
	if raw := value.GetWorkspaceCheckpointJson(); len(raw) > 0 {
		var ref workspacecheckpoint.Ref
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&ref) != nil || decoder.Decode(new(any)) != io.EOF || strings.TrimSpace(ref.ID) == "" || len(ref.SHA256) != 64 || ref.SHA256 != strings.ToLower(ref.SHA256) {
			return runnerport.Execution{}, fmt.Errorf("%w: invalid workspace checkpoint reference", runnerport.ErrProtocolViolation)
		}
		if digest, decodeErr := hex.DecodeString(ref.SHA256); decodeErr != nil || len(digest) != 32 {
			return runnerport.Execution{}, fmt.Errorf("%w: invalid workspace checkpoint digest", runnerport.ErrProtocolViolation)
		}
		result.Checkpoint = &ref
	}
	seenQuestions := make(map[string]bool)
	for _, raw := range value.GetQuestionsJson() {
		var question uq.Question
		if json.Unmarshal(raw, &question) != nil || question.ID == "" || seenQuestions[question.ID] || question.WorkspaceID != result.WorkspaceID || question.TaskScope == nil || question.TaskScope.TaskID != result.TaskID || question.TaskScope.WorkNodeID == "" || question.TaskScope.Attempt < 1 || question.TaskScope.ExecutionGeneration < 1 || question.Revision == 0 || uq.ValidateSchema(question.Schema) != nil {
			return runnerport.Execution{}, fmt.Errorf("%w: invalid task question projection", runnerport.ErrProtocolViolation)
		}
		seenQuestions[question.ID] = true
		result.Questions = append(result.Questions, question)
	}
	if publication := value.GetMergeRequest(); publication != nil {
		if strings.TrimSpace(publication.GetProvider()) == "" || strings.TrimSpace(publication.GetBranch()) == "" || strings.TrimSpace(publication.GetUrl()) == "" || publication.GetNumber() < 1 {
			return runnerport.Execution{}, fmt.Errorf("%w: incomplete merge request projection", runnerport.ErrProtocolViolation)
		}
		result.MergeRequest = &runnerport.MergeRequest{Provider: publication.GetProvider(), Branch: publication.GetBranch(), URL: publication.GetUrl(), Number: int(publication.GetNumber())}
	}
	for _, worknode := range value.GetWorknodes() {
		if worknode == nil || strings.TrimSpace(worknode.GetWorkNodeId()) == "" {
			return runnerport.Execution{}, fmt.Errorf("%w: incomplete worknode projection", runnerport.ErrProtocolViolation)
		}
		stageStatusValue, statusErr := stageStatus(worknode.GetStatus())
		if statusErr != nil {
			return runnerport.Execution{}, statusErr
		}
		result.WorkNodes = append(result.WorkNodes, runnerport.WorkNode{ID: worknode.GetWorkNodeId(), Status: stageStatusValue, Attempt: worknode.GetAttempt(), Generation: worknode.GetGeneration(), StartedAt: fromUnixMillis(worknode.GetStartedAtUnixMillis()), CompletedAt: fromUnixMillis(worknode.GetCompletedAtUnixMillis()), FailureCode: worknode.GetFailureCode(), FailureMessage: worknode.GetFailureMessage(), CodeRevision: worknode.GetCodeRevision(), Result: worknode.GetResult()})
	}
	for _, artifact := range value.GetArtifacts() {
		if artifact != nil {
			result.Artifacts = append(result.Artifacts, runnerport.Artifact{WorkNodeID: artifact.GetWorkNodeId(), Attempt: artifact.GetAttempt(), Name: artifact.GetName(), Path: artifact.GetPath(), SizeBytes: artifact.GetSizeBytes(), Digest: artifact.GetDigest(), MediaType: artifact.GetMediaType()})
		}
	}
	for _, record := range value.GetApprovalJournal() {
		if record.GetCommandId() == "" || record.GetApprovalId() == "" {
			return runnerport.Execution{}, fmt.Errorf("%w: incomplete approval record", runnerport.ErrProtocolViolation)
		}
		var decision runnerport.ApprovalDecision
		switch record.GetDecision() {
		case runnerv1.ApprovalDecision_APPROVAL_DECISION_APPROVE:
			decision = runnerport.ApprovalApprove
		case runnerv1.ApprovalDecision_APPROVAL_DECISION_REQUEST_CHANGES:
			decision = runnerport.ApprovalRequestChanges
		case runnerv1.ApprovalDecision_APPROVAL_DECISION_REJECT:
			decision = runnerport.ApprovalReject
		case runnerv1.ApprovalDecision_APPROVAL_DECISION_TIMEOUT:
			decision = runnerport.ApprovalTimeout
		default:
			return runnerport.Execution{}, fmt.Errorf("%w: unknown approval decision", runnerport.ErrProtocolViolation)
		}
		result.ApprovalJournal = append(result.ApprovalJournal, runnerport.ApprovalRecord{RequestedAt: approvalTimestamp(record.GetRequestedAt()), ExecutionGeneration: record.GetExecutionGeneration(), ArtifactDigest: record.GetArtifactDigest(), WorkNodeID: record.GetWorkNodeId(), CommandID: record.GetCommandId(), ApprovalID: record.GetApprovalId(), Decision: decision, Reason: record.GetReason(), DecidedAt: fromUnixMillis(record.GetDecidedAtUnixMillis())})
	}
	if pending := value.GetPendingApproval(); pending != nil {
		artifact := pending.GetArtifact()
		if strings.TrimSpace(pending.GetApprovalId()) == "" || strings.TrimSpace(pending.GetWorkNodeId()) == "" || artifact == nil {
			return runnerport.Execution{}, fmt.Errorf("%w: incomplete pending approval projection", runnerport.ErrProtocolViolation)
		}
		requestedAt := fromUnixMillis(pending.GetRequestedAtUnixMillis())
		supported := pending.GetRequestedAt() != nil && pending.GetRequestedAt().CheckValid() == nil
		if supported {
			requestedAt = pending.GetRequestedAt().AsTime()
		}
		result.PendingApproval = &runnerport.PendingApproval{
			ID: pending.GetApprovalId(), WorkNodeID: pending.GetWorkNodeId(), Attempt: pending.GetAttempt(),
			ExecutionGeneration: pending.GetExecutionGeneration(), RequestedAt: requestedAt, RequestVersionSupported: supported,
			ExpiresAt: fromUnixMillis(pending.GetExpiresAtUnixMillis()),
			Artifact:  runnerport.Artifact{WorkNodeID: artifact.GetWorkNodeId(), Attempt: artifact.GetAttempt(), Name: artifact.GetName(), Path: artifact.GetPath(), SizeBytes: artifact.GetSizeBytes(), Digest: artifact.GetDigest(), MediaType: artifact.GetMediaType()},
		}
	}
	return result, nil
}

func executionStatus(value runnerv1.ExecutionStatus) (runnerport.ExecutionStatus, error) {
	switch value {
	case runnerv1.ExecutionStatus_EXECUTION_STATUS_PENDING:
		return runnerport.ExecutionPending, nil
	case runnerv1.ExecutionStatus_EXECUTION_STATUS_RUNNING:
		return runnerport.ExecutionRunning, nil
	case runnerv1.ExecutionStatus_EXECUTION_STATUS_PAUSED:
		return runnerport.ExecutionPaused, nil
	case runnerv1.ExecutionStatus_EXECUTION_STATUS_COMPLETED:
		return runnerport.ExecutionCompleted, nil
	case runnerv1.ExecutionStatus_EXECUTION_STATUS_FAILED:
		return runnerport.ExecutionFailed, nil
	case runnerv1.ExecutionStatus_EXECUTION_STATUS_CANCELED:
		return runnerport.ExecutionCanceled, nil
	default:
		return "", fmt.Errorf("%w: unknown execution status %d", runnerport.ErrProtocolViolation, value)
	}
}

func stageStatus(value runnerv1.StageStatus) (runnerport.StageStatus, error) {
	switch value {
	case runnerv1.StageStatus_STAGE_STATUS_PENDING:
		return runnerport.StagePending, nil
	case runnerv1.StageStatus_STAGE_STATUS_RUNNING:
		return runnerport.StageRunning, nil
	case runnerv1.StageStatus_STAGE_STATUS_COMPLETED:
		return runnerport.StageCompleted, nil
	case runnerv1.StageStatus_STAGE_STATUS_FAILED:
		return runnerport.StageFailed, nil
	case runnerv1.StageStatus_STAGE_STATUS_SUPERSEDED:
		return runnerport.StageSuperseded, nil
	default:
		return "", fmt.Errorf("%w: unknown worknode status %d", runnerport.ErrProtocolViolation, value)
	}
}

func event(value *runnerv1.ExecutionEvent) (runnerport.Event, error) {
	if value == nil || strings.TrimSpace(value.GetTaskId()) == "" || value.GetSequence() == 0 {
		return runnerport.Event{}, fmt.Errorf("%w: incomplete execution event", runnerport.ErrProtocolViolation)
	}
	eventTypeValue, err := eventType(value.GetType())
	if err != nil {
		return runnerport.Event{}, err
	}
	result := runnerport.Event{TaskID: value.GetTaskId(), Sequence: value.GetSequence(), OccurredAt: fromUnixMillis(value.GetOccurredAtUnixMillis()), Type: eventTypeValue, WorkNodeID: value.GetWorkNodeId(), Attempt: value.GetAttempt(), ContentRef: value.GetContentRef()}
	if session := value.GetSession(); session != nil {
		result.Session = &runnerport.SessionEvent{
			SchemaVersion:    session.GetSchemaVersion(),
			EventType:        session.GetEventType(),
			SessionID:        session.GetSessionId(),
			Message:          session.GetMessage(),
			Summary:          session.GetSummary(),
			ToolName:         session.GetToolName(),
			ToolCallID:       session.GetToolCallId(),
			DurationMillis:   session.GetDurationMillis(),
			InputTokens:      session.GetInputTokens(),
			OutputTokens:     session.GetOutputTokens(),
			ReasoningTokens:  session.GetReasoningTokens(),
			CacheReadTokens:  session.GetCacheReadTokens(),
			CacheWriteTokens: session.GetCacheWriteTokens(),
			ProviderID:       session.GetProviderId(),
			ModelID:          session.GetModelId(),
			Runtime:          session.GetRuntime(),
			AgentName:        session.GetAgentName(),
			DataJSON:         append([]byte(nil), session.GetDataJson()...),
		}
		if content := session.GetContent(); content != nil {
			result.Session.ContentID = content.GetId()
			result.Session.ContentSize = content.GetSizeBytes()
			result.Session.ContentSHA256 = content.GetSha256()
			result.Session.ContentPreview = content.GetPreviewBytes()
		}
	}
	if value.GetProjection() != nil {
		projection, projectionErr := execution(value.GetProjection())
		if projectionErr != nil {
			return runnerport.Event{}, projectionErr
		}
		result.Execution = &projection
	}
	return result, nil
}

func eventType(value runnerv1.ExecutionEventType) (runnerport.EventType, error) {
	switch value {
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_RUNTIME_STARTED:
		return runnerport.EventRuntimeStarted, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_STAGE_STARTED:
		return runnerport.EventStageStarted, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_STAGE_COMPLETED:
		return runnerport.EventStageCompleted, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_STAGE_FAILED:
		return runnerport.EventStageFailed, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_APPROVAL_REQUIRED:
		return runnerport.EventApprovalRequired, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_ARTIFACT_PUBLISHED:
		return runnerport.EventArtifactPublished, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_TASK_COMPLETED:
		return runnerport.EventTaskCompleted, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_TASK_FAILED:
		return runnerport.EventTaskFailed, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_RUNTIME_UNREACHABLE:
		return runnerport.EventRuntimeUnreachable, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_QUESTION_UPDATED:
		return runnerport.EventQuestionUpdated, nil
	case runnerv1.ExecutionEventType_EXECUTION_EVENT_TYPE_AGENT_SESSION:
		return runnerport.EventAgentSession, nil
	default:
		return "", fmt.Errorf("%w: unknown event type %d", runnerport.ErrProtocolViolation, value)
	}
}

func protoStageFileScope(value runnerport.StageFileScope) (runnerv1.StageFileScope, error) {
	switch value {
	case runnerport.StageFileWorkspace:
		return runnerv1.StageFileScope_STAGE_FILE_SCOPE_WORKSPACE, nil
	case runnerport.StageFileArtifacts:
		return runnerv1.StageFileScope_STAGE_FILE_SCOPE_ARTIFACTS, nil
	default:
		return runnerv1.StageFileScope_STAGE_FILE_SCOPE_UNSPECIFIED, runnerport.ErrInvalidStageFile
	}
}

func mapV1Error(ctxErr error, operation string, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr != nil {
		return ctxErr
	}
	if operation == "respond question" {
		switch status.Code(err) {
		case codes.NotFound:
			return runnerport.ErrQuestionNotFound
		case codes.FailedPrecondition, codes.AlreadyExists, codes.Aborted:
			return runnerport.ErrQuestionConflict
		}
	}
	for _, detail := range status.Convert(err).Details() {
		if runnerDetail, ok := detail.(*runnerv1.RunnerErrorDetail); ok {
			if mapped := runnerReasonError(runnerDetail.GetReason()); mapped != nil {
				return mapped
			}
		}
	}
	switch status.Code(err) {
	case codes.NotFound:
		return runnerport.ErrTaskNotFound
	case codes.InvalidArgument:
		switch operation {
		case "read event content":
			return runnerport.ErrInvalidEventContent
		case "list worknode files", "read worknode file":
			return runnerport.ErrInvalidStageFile
		case "export runtime", "import runtime", "verify runtime restore":
			return runnerport.ErrRuntimeArchiveInvalid
		default:
			return runnerport.ErrInvalidRequest
		}
	case codes.FailedPrecondition, codes.Unimplemented:
		switch operation {
		case "list worknode files", "read worknode file":
			return runnerport.ErrStageFilesUnavailable
		case "export runtime", "verify runtime restore":
			return runnerport.ErrRuntimeArchiveInvalid
		case "import runtime":
			return runnerport.ErrRuntimeArchiveAssigned
		}
	}
	return remoteRunnerError{operation: operation, code: status.Code(err)}
}

// remoteRunnerError preserves the remote gRPC classification while deliberately
// replacing its message with a local, secret-free diagnostic.
type remoteRunnerError struct {
	operation string
	code      codes.Code
}

func (err remoteRunnerError) Error() string {
	return fmt.Sprintf("runner v1 %s failed", err.operation)
}

func (err remoteRunnerError) Unwrap() error {
	return runnerport.ErrRemoteFailure
}

func (err remoteRunnerError) GRPCStatus() *status.Status {
	return status.New(err.code, err.Error())
}

func runnerReasonError(reason runnerv1.RunnerErrorReason) error {
	switch reason {
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_CONTINUATION_UNAVAILABLE:
		return runnerport.ErrSessionContinuationUnavailable
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_CONTINUATION_BUSY:
		return runnerport.ErrSessionContinuationBusy
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_CHANGED:
		return runnerport.ErrSessionChanged
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SESSION_MODEL_UNAVAILABLE:
		return runnerport.ErrSessionModelUnavailable
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_TASK_NOT_FOUND:
		return runnerport.ErrTaskNotFound
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_NOT_RUNNING:
		return runnerport.ErrStageNotRunning
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_NOT_RESTARTABLE:
		return runnerport.ErrStageNotRestartable
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_NOT_RESUMABLE:
		return runnerport.ErrStageNotResumable
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_RESUME_BLOCKED:
		return runnerport.ErrResumeBlocked
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_SIDE_EFFECT_CONFIRMATION_REQUIRED:
		return runnerport.ErrSideEffectConfirmationRequired
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_EVENT_CONTENT_NOT_FOUND:
		return runnerport.ErrEventContentNotFound
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_FILE_NOT_FOUND:
		return runnerport.ErrStageFileNotFound
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_STAGE_FILES_UNAVAILABLE:
		return runnerport.ErrStageFilesUnavailable
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_RUNTIME_ARCHIVE_INVALID:
		return runnerport.ErrRuntimeArchiveInvalid
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_RUNTIME_ARCHIVE_ASSIGNED:
		return runnerport.ErrRuntimeArchiveAssigned
	case runnerv1.RunnerErrorReason_RUNNER_ERROR_REASON_EXECUTION_MANIFEST_INVALID:
		return runnerport.ErrExecutionManifestInvalid
	default:
		return nil
	}
}

func protoRuntimeManifest(value runnerport.RuntimeArchiveManifest) *runnerv1.RuntimeArchiveManifest {
	return &runnerv1.RuntimeArchiveManifest{Version: value.Version, TaskId: value.TaskID, WorkspaceId: value.WorkspaceID, RuntimeGeneration: value.RuntimeGeneration, ExecutionGeneration: value.ExecutionGeneration, CreatedAtUnixMillis: unixMillis(value.CreatedAt)}
}

func runtimeManifest(value *runnerv1.RuntimeArchiveManifest) (runnerport.RuntimeArchiveManifest, error) {
	if value == nil || value.GetVersion() == 0 || value.GetTaskId() == "" || value.GetWorkspaceId() == "" || value.GetRuntimeGeneration() == 0 || value.GetExecutionGeneration() == 0 || value.GetCreatedAtUnixMillis() <= 0 {
		return runnerport.RuntimeArchiveManifest{}, fmt.Errorf("%w: invalid runtime archive manifest", runnerport.ErrProtocolViolation)
	}
	return runnerport.RuntimeArchiveManifest{Version: value.GetVersion(), TaskID: value.GetTaskId(), WorkspaceID: value.GetWorkspaceId(), RuntimeGeneration: value.GetRuntimeGeneration(), ExecutionGeneration: value.GetExecutionGeneration(), CreatedAt: fromUnixMillis(value.GetCreatedAtUnixMillis())}, nil
}

func validRuntimeManifest(value runnerport.RuntimeArchiveManifest) bool {
	return value.Version > 0 && value.TaskID != "" && value.WorkspaceID != "" && value.RuntimeGeneration > 0 && value.ExecutionGeneration > 0 && !value.CreatedAt.IsZero()
}

func sameRuntimeManifest(left, right runnerport.RuntimeArchiveManifest) bool {
	return left.Version == right.Version && left.TaskID == right.TaskID && left.WorkspaceID == right.WorkspaceID && left.RuntimeGeneration == right.RuntimeGeneration && left.ExecutionGeneration == right.ExecutionGeneration && left.CreatedAt.Equal(right.CreatedAt)
}

func digestFrozenSpec(value *runnerv1.FrozenExecutionSpec) (string, error) {
	digest, err := runnerv1semantic.DigestFrozenExecutionSpec(value)
	if err != nil {
		return "", fmt.Errorf("%w: %v", runnerport.ErrInvalidRequest, err)
	}
	return digest, nil
}

func unixMillis(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return value.UnixMilli()
}

func fromUnixMillis(value int64) time.Time {
	if value <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(value).UTC()
}

func optionalApprovalTimestamp(value time.Time) *timestamppb.Timestamp {
	if value.IsZero() {
		return nil
	}
	return timestamppb.New(value)
}

func approvalTimestamp(value *timestamppb.Timestamp) time.Time {
	if value == nil || value.CheckValid() != nil {
		return time.Time{}
	}
	return value.AsTime()
}
