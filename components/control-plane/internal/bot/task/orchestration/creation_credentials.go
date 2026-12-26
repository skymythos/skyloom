package remotetask

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	runnerport "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/runner/port"
	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	"reflect"
	"strings"
	"time"

	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	gitconnector "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/connector/git"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/toolchain"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
)

// checkCreationPrerequisites 在受理前校验个人凭据，并为官方模型冻结无密钥的绑定。
func (m *Manager) checkCreationPrerequisites(ctx context.Context, request CreateRequest) (ModelSelection, error) {
	if err := rejectRetiredLocalExecution(request); err != nil {
		return ModelSelection{}, err
	}
	missing := []taskcontract.CredentialRequirement{}
	model, modelRequirement, err := m.checkCreationModelCredential(ctx, request)
	if err != nil {
		return ModelSelection{}, err
	}
	if modelRequirement != nil {
		missing = append(missing, *modelRequirement)
	}
	gitErr := m.checkCreationGitCredential(ctx, request)
	if errors.Is(gitErr, gitconnector.ErrNotFound) || errors.Is(gitErr, gitconnector.ErrSecretUnavailable) {
		missing = append(missing, taskcontract.CredentialRequirement{Kind: "git", Message: "个人 Git 连接尚未授权或凭据不可用，请到连接器页面授权仓库所属的 Git 服务后再创建任务。"})
	} else if gitErr != nil {
		return ModelSelection{}, gitErr
	}
	if len(missing) > 0 {
		return ModelSelection{}, taskcontract.NewTaskCredentialsRequired(request.WorkspaceID, missing)
	}
	return model, nil
}

func (m *Manager) checkCreationModelCredential(ctx context.Context, request CreateRequest) (ModelSelection, *taskcontract.CredentialRequirement, error) {
	if retiredLocalRequest(request) {
		return ModelSelection{}, nil, executioncore.ErrTargetUnavailable
	}
	if m.resolveModel == nil {
		return ModelSelection{}, nil, taskpolicy.ErrUnavailable
	}
	if request.WorkspaceID != "" {
		ctx = llmgateway.WithWorkspaceModelScope(ctx, request.WorkspaceID)
	}
	if request.PersonalProviderModel {
		if m.personalProviderModels == nil {
			return ModelSelection{}, nil, taskpolicy.ErrUnavailable
		}
		ctx = llmgateway.WithPersonalProviderModels(ctx)
	}
	resolved, err := m.resolveModel(ctx, request.CreatedByUserID, request.ModelRef)
	if errors.Is(err, llmgateway.ErrSecretUnavailable) {
		return ModelSelection{}, &taskcontract.CredentialRequirement{Kind: "llm", GatewayID: request.ModelRef.GatewayID, Model: request.ModelRef.Model, Message: "个人模型凭据尚未配置或不可用，请到连接器页面配置模型 API Key 后再创建任务。"}, nil
	}
	if err != nil {
		return ModelSelection{}, nil, fmt.Errorf("check task model credential: %w", err)
	}
	if !request.PersonalProviderModel {
		return ModelSelection{}, nil, nil
	}
	model, err := freezePersonalProviderSelection(request.ModelRef, resolved)
	return model, nil, err
}

func freezePersonalProviderSelection(ref llmgateway.ModelRef, resolved llmgateway.ResolvedModel) (ModelSelection, error) {
	if resolved.GatewayID != ref.GatewayID || resolved.Model != ref.Model ||
		resolved.CredentialSource != llmgateway.CredentialSourceUser || resolved.CredentialRevision == 0 {
		return ModelSelection{}, llmgateway.ErrSecretUnavailable
	}
	return modelSelection(newTaskModelCapabilities(resolved)), nil
}

func (m *Manager) checkCreationGitCredential(ctx context.Context, request CreateRequest) error {
	repositoryURL, err := normalizeRepositoryURL(request.Repository)
	if err != nil {
		return err
	}
	if m.resolveGit == nil {
		return errors.New("git credential resolution is unavailable")
	}
	var selection *gitconnector.Selection
	if request.Git.ConnectorID != "" {
		selection = &gitconnector.Selection{ConnectorID: request.Git.ConnectorID}
	}
	_, err = m.resolveGit(ctx, request.CreatedByUserID, repositoryURL, selection)
	return err
}

func creationPolicyRejected(err error) bool {
	// 配置与授权拒绝需要用户处理；仓储或服务故障继续使用原有退避策略。
	for _, rejection := range []error{
		toolchain.ErrNoMatch, toolchain.ErrInvalid, toolchain.ErrForbidden,
		taskpolicy.ErrForbidden, taskpolicy.ErrOrganizationInactive, taskpolicy.ErrDisabled,
		taskpolicy.ErrTokenExhausted, taskpolicy.ErrCostExhausted,
		taskcontract.ErrTaskCredentialsRequired, llmgateway.ErrSecretUnavailable,
		gitconnector.ErrSecretUnavailable,
	} {
		if errors.Is(err, rejection) {
			return true
		}
	}
	return false
}

func (m *Manager) createTask(ctx context.Context, request CreateRequest) (string, error) {
	if err := normalizeCreationRequest(&request); err != nil {
		return "", err
	}
	if request.IdempotencyKey != "" {
		if id, found, err := m.findCreationReceipt(ctx, request); found || err != nil {
			return id, err
		}
	}
	authorized, model, err := m.prepareCreation(ctx, request)
	if err != nil {
		return "", err
	}
	return m.acceptPreparedCreation(ctx, authorized, request, model)
}

func normalizeCreationRequest(request *CreateRequest) error {
	selections, selectionErr := normalizeTaskConnectorSelections(request.ConnectorSelections)
	if selectionErr != nil {
		return selectionErr
	}
	request.ConnectorSelections = selections
	if err := request.ExecutionTarget.Validate(); err != nil {
		return err
	}
	if err := rejectRetiredLocalExecution(*request); err != nil {
		return err
	}
	if err := validateTaskModelSource(*request); err != nil {
		return err
	}
	request.FrozenFlow = nil
	request.ExecutionCapabilities = nil
	request.FrozenAt = time.Time{}
	request.TaskID = ""
	request.Git = GitSelection{ConnectorID: strings.TrimSpace(request.Git.ConnectorID)}
	request.Runtime = RuntimeSelection{}
	request.KnowledgeSnapshotID = ""
	request.KnowledgeSnapshotSHA256 = ""
	request.PersonalMemory = PersonalMemorySnapshot{}
	request.ArtifactConfigurationSnapshots = nil
	return validateCreationRequest(request)
}

func validateCreationRequest(request *CreateRequest) error {
	if strings.TrimSpace(request.CreatedByUserID) == "" {
		return errors.New("authenticated task creator is required")
	}
	if strings.TrimSpace(request.WorkspaceID) == "" || strings.TrimSpace(request.Repository) == "" || strings.TrimSpace(request.BaseBranch) == "" {
		return fmt.Errorf("%w: workspace, repository, and base branch are required", executioncore.ErrInvalidIntent)
	}
	if len(request.Git.ConnectorID) > 200 {
		return fmt.Errorf("%w: Git connector id is too long", executioncore.ErrInvalidIntent)
	}
	for _, knowledgeBaseID := range request.KnowledgeBaseIDs {
		if len(strings.TrimSpace(knowledgeBaseID)) > 200 {
			return fmt.Errorf("%w: knowledge base id is too long", executioncore.ErrInvalidIntent)
		}
	}
	request.KnowledgeBaseIDs = normalizeCreateKnowledgeBaseIDs(request.KnowledgeBaseIDs)
	if len(request.KnowledgeBaseIDs) > 100 {
		return fmt.Errorf("%w: at most 100 knowledge bases may be selected", executioncore.ErrInvalidIntent)
	}

	return validateCreationKey(request)
}

func validateCreationKey(request *CreateRequest) error {
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	if strings.HasPrefix(request.IdempotencyKey, "workspace-agent-proposal:") && request.CreationSource == nil {
		return taskpolicy.ErrForbidden
	}
	if len(request.IdempotencyKey) > 200 {
		return fmt.Errorf("%w: idempotency key is too long", executioncore.ErrInvalidIntent)
	}
	return nil
}

func (m *Manager) prepareCreation(ctx context.Context, request CreateRequest) (context.Context, ModelSelection, error) {
	authorized, err := m.authorizeCreationIntent(ctx, request)
	if err != nil {
		return nil, ModelSelection{}, err
	}
	ctx = authorized
	if m.validateFlowInputs != nil {
		if err := m.validateFlowInputs(ctx, request); err != nil {
			return nil, ModelSelection{}, fmt.Errorf("%w: %w", executioncore.ErrInvalidIntent, err)
		}
	}
	acceptedModel, err := m.checkCreationPrerequisites(ctx, request)
	if err != nil {
		return nil, ModelSelection{}, err
	}

	return ctx, acceptedModel, nil
}

func (m *Manager) acceptPreparedCreation(requestContext, ctx context.Context, request CreateRequest, acceptedModel ModelSelection) (string, error) {
	var err error
	if request.IdempotencyKey == "" {
		request.IdempotencyKey, err = randomID("create-")
		if err != nil {
			return "", err
		}
	}
	digest, err := creationRequestSHA256(request)
	if err != nil {
		return "", fmt.Errorf("hash task creation intent: %w", err)
	}
	taskID, err := randomID("task-")
	if err != nil {
		return "", err
	}
	sandboxID, err := randomID("sandbox-")
	if err != nil {
		return "", err
	}
	runID, err := randomID("creation-")
	if err != nil {
		return "", err
	}
	now := m.now().UTC()
	request.TaskID = taskID
	record := persistedRecord{
		TaskID: taskID, WorkspaceID: request.WorkspaceID, SandboxID: sandboxID, Request: request,
		Model:             acceptedModel,
		RuntimeGeneration: 1, ActiveExecutionGeneration: 1,
		Creation: CreationState{RunID: runID, IdempotencyKey: request.IdempotencyKey, RequestSHA256: digest, Status: CreationQueued, Step: CreationAccepted, AcceptedAt: now, UpdatedAt: now},
	}
	accepted, err := m.creationRepository.AcceptCreation(ctx, creationAcceptRequest{Record: record, RunID: runID, IdempotencyKey: request.IdempotencyKey, RequestSHA256: digest, InitialStep: string(CreationAccepted)})
	if err := checkCreationAcceptance(requestContext, request, taskID, accepted, err); err != nil {
		return "", err
	}
	m.cacheCreationRecord(accepted.Record)
	if m.observabilityRuns != nil {
		_, _ = m.ensureObservabilityRun(ctx, accepted.Record)
	}
	select {
	case m.creationWake <- struct{}{}:
	default:
	}
	return accepted.Record.TaskID, nil
}

func checkCreationAcceptance(requestContext context.Context, request CreateRequest, taskID string, accepted creationAcceptance, err error) error {
	if err != nil {
		if errors.Is(err, errCreationIdempotencyConflict) {
			if accessErr := authorizeReceiptReader(requestContext, request); accessErr != nil {
				return accessErr
			}
			return errors.Join(ErrTaskCreationConflict, err)
		}
		return fmt.Errorf("accept task creation: %w", err)
	}
	if accepted.Record.TaskID != taskID {
		if err := authorizeReceiptReader(requestContext, request); err != nil {
			return err
		}
	}
	if err := matchingCreationSource(accepted.Record, request); err != nil {
		return err
	}
	return nil
}

func (m *Manager) findCreationReceipt(ctx context.Context, request CreateRequest) (string, bool, error) {
	if _, ok := iam.PrincipalFromContext(ctx); !ok || m.creationRepository == nil {
		return "", false, nil
	}
	if err := authorizeReceiptReader(ctx, request); err != nil {
		return "", false, err
	}
	digest, err := creationRequestSHA256(request)
	if err != nil {
		return "", false, fmt.Errorf("hash task creation intent: %w", err)
	}
	accepted, err := m.creationRepository.LookupCreation(ctx, request.WorkspaceID, request.CreatedByUserID, request.IdempotencyKey, digest)
	if errors.Is(err, errCreationJobUnavailable) {
		return "", false, nil
	}
	if errors.Is(err, errCreationIdempotencyConflict) {
		return "", false, ErrTaskCreationConflict
	}
	if err != nil {
		return "", false, err
	}
	if err := matchingCreationSource(accepted.Record, request); err != nil {
		return "", false, err
	}
	return accepted.Record.TaskID, true, nil
}

func matchingCreationSource(existing persistedRecord, request CreateRequest) error {
	source := request.CreationSource
	if reflect.DeepEqual(existing.Request.CreationSource, source) {
		return nil
	}
	if existing.Request.CreationSource == nil && source != nil && validLegacyProposalReceipt(existing, request, source) {
		return nil
	}
	return ErrTaskCreationConflict
}

func validLegacyProposalReceipt(existing persistedRecord, request CreateRequest, source *taskcontract.TaskCreationSource) bool {
	return source.Kind == "chat_proposal" && source.ProposalID != "" && source.ConversationID != "" &&
		request.IdempotencyKey == "workspace-agent-proposal:"+source.ProposalID &&
		existing.WorkspaceID == request.WorkspaceID && existing.Request.CreatedByUserID == request.CreatedByUserID &&
		source.WorkspaceID == request.WorkspaceID && source.UserID == request.CreatedByUserID
}

func authorizeReceiptReader(ctx context.Context, request CreateRequest) error {
	principal, ok := iam.PrincipalFromContext(ctx)
	if !ok || principal.SubjectID != request.CreatedByUserID || !principal.CanAccessWorkspace(request.WorkspaceID) {
		return taskpolicy.ErrForbidden
	}
	return nil
}

func (m *Manager) startRunner(ctx context.Context, runner runnerport.Client, record persistedRecord, publish PublishConfig, modelAPIKey string) (string, uint64, error) {
	if err := rejectRetiredLocalRecord(record); err != nil {
		return "", 0, err
	}
	if err := m.checkFrozenPersonalProviderTask(ctx, record); err != nil {
		return "", 0, err
	}
	spec, err := frozenRunnerV1Spec(m.proxyRecordModelBaseURL(record), m.knowledgeBaseURL)
	if err != nil {
		return "", 0, fmt.Errorf("%w: %w", runnerport.ErrExecutionManifestInvalid, err)
	}
	request := runnerport.StartExecutionRequest{Spec: spec, IdempotencyKey: "start:" + record.TaskID, Publish: portPublish(publish)}
	if m.usesInProcessRunner != nil && m.usesInProcessRunner(record.Sandbox, record.Sandbox.RunnerAccess) {
		var err error
		request.ModelAPIKey, err = m.managedTaskModelKey(ctx, record, modelAPIKey)
		if err != nil {
			return "", 0, err
		}
	}
	return startRunnerWithRequirement(ctx, runner, record, request)

}

func startRunnerWithRequirement(ctx context.Context, runner runnerport.Client, record persistedRecord, request runnerport.StartExecutionRequest) (string, uint64, error) {
	if record.Request.CreationSource != nil {
		input, inputErr := taskProposalRequirement(record)
		if inputErr != nil {
			return "", 0, inputErr
		}
		if input != "" {
			managedRunner, ok := runner.(interface {
				StartExecutionWithTaskRequirement(context.Context, runnerport.StartExecutionRequest, string, string, string) (runnerport.StartExecutionResult, error)
			})
			if !ok {
				return "", 0, errors.New("task runner cannot deliver approved requirement")
			}
			result, startErr := managedRunner.StartExecutionWithTaskRequirement(ctx, request, record.WorkspaceID, record.TaskID, input)
			return result.TaskID, result.ExecutionGeneration, mapRunnerPortError(startErr)
		}
	}
	result, err := runner.StartExecution(ctx, request)
	return result.TaskID, result.ExecutionGeneration, mapRunnerPortError(err)
}

func taskProposalRequirement(record persistedRecord) (string, error) {
	source := record.Request.CreationSource
	if source == nil {
		return "", nil
	}
	if !validTaskProposalSource(record, source) {
		return "", errors.New("approved task source is invalid")
	}
	documents := make([]TaskDocument, 0, len(record.Request.Documents))
	for _, document := range record.Request.Documents {
		if approvedInlineDocument(document) {
			documents = append(documents, document)
		}
	}
	if len(documents) == 0 {
		return "", errors.New("approved task has no inline requirement")
	}
	body, err := json.Marshal(struct {
		WorkspaceID string         `json:"workspaceId"`
		TaskID      string         `json:"taskId"`
		ProposalID  string         `json:"proposalId"`
		Documents   []TaskDocument `json:"documents"`
	}{record.WorkspaceID, record.TaskID, source.ProposalID, documents})
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func validTaskProposalSource(record persistedRecord, source *taskcontract.TaskCreationSource) bool {
	return record.TaskID != "" && record.Request.WorkspaceID == record.WorkspaceID && source.Kind == "chat_proposal" && source.WorkspaceID == record.WorkspaceID && source.UserID == record.Request.CreatedByUserID && source.ProposalID != "" && source.ConversationID != ""
}

func approvedInlineDocument(document TaskDocument) bool {
	return document.URI == "" && document.Content != "" && (document.Source == "inline" || document.Source == "Direct input")
}
