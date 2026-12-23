package remotetask

import (
	"context"
	"fmt"
	"strings"

	taskpolicy "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/policy"
	executioncore "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution"
	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"

	taskcontract "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/task/contract"
	llmgateway "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/model/gateway"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

var (
	_ taskcontract.TaskService               = (*Manager)(nil)
	_ taskcontract.DemoService               = (*Manager)(nil)
	_ taskcontract.EventService              = (*Manager)(nil)
	_ taskcontract.RuntimeService            = (*Manager)(nil)
	_ taskcontract.ObservabilityService      = (*Manager)(nil)
	_ taskcontract.ObservabilityRunService   = (*Manager)(nil)
	_ taskcontract.RuntimeRestoreService     = (*Manager)(nil)
	_ taskcontract.StageRestartService       = (*Manager)(nil)
	_ taskcontract.StageResumeService        = (*Manager)(nil)
	_ taskcontract.CompletionApprovalService = (*Manager)(nil)
	_ taskcontract.IDEIntentService          = (*Manager)(nil)
	_ taskcontract.TaskControlService        = (*Manager)(nil)
	_ taskcontract.TaskPublishService        = (*Manager)(nil)
	_ taskcontract.TaskLearningRetryService  = (*Manager)(nil)
)

// Application exposes the Manager through the explicit Task application
// ports used by transports. Keeping composition here makes unavailable
// capabilities a wiring decision instead of a runtime type assertion.
func (m *Manager) Application() taskcontract.Application {
	return taskcontract.Application{
		PersonalTasks:       m,
		Workspace:           m,
		ConversationArchive: m,
		TaskLearningRetry:   m,
		Tasks:               m,
		SessionModels:       m,
		Demo:                m,
		Events:              m,
		Runtime:             m,
		Observability:       m,
		ObservabilityRuns:   m,
		RuntimeRestore:      m,
		StageRestart:        m,
		StageResume:         m,
		RecoveryCommands:    m,
		UserQuestions:       m,
		CompletionApproval:  m,
		IDEIntent:           m,
		TaskControl:         m,
		TaskPublish:         m,
	}
}

func (m *Manager) Create(ctx context.Context, request taskcontract.CreateRequest) (string, error) {
	if llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) || agentbotv1.IsSandboxSubscriptionGateway(request.ModelRef.GatewayID) {
		return "", taskpolicy.ErrForbidden
	}
	return m.createFromRequest(ctx, request, false)
}

// CreatePersonalProviderTask 受理直接 Task 页面提交的个人官方模型执行。
// 入口主体必须与创建人一致。Automation 与其他内部调用仍使用 Create。
func (m *Manager) CreatePersonalProviderTask(ctx context.Context, request taskcontract.CreateRequest) (string, error) {
	if !llmgateway.IsPersonalProviderGateway(request.ModelRef.GatewayID) || !personalProviderTaskOwner(ctx, request.CreatedByUserID, request.WorkspaceID) ||
		request.WorkloadID != "" {
		return "", taskpolicy.ErrForbidden
	}
	return m.createFromRequest(ctx, request, true)
}

func (m *Manager) createFromRequest(ctx context.Context, request taskcontract.CreateRequest, personalProvider bool) (string, error) {
	if request.ModelSource == "subscription" {
		return "", taskpolicy.ErrForbidden
	}
	if err := rejectRetiredLocalExecution(CreateRequest{ExecutionTarget: request.ExecutionTarget, ModelSource: request.ModelSource, LocalCLI: request.LocalCLI}); err != nil {
		return "", err
	}
	intent, err := taskCreationIntent(request, personalProvider)
	if err != nil {
		return "", err
	}
	return m.createTask(ctx, intent)
}

func taskCreationIntent(request taskcontract.CreateRequest, personalProvider bool) (CreateRequest, error) {
	source, err := taskCreationSource(request)
	if err != nil {
		return CreateRequest{}, err
	}
	documents := append([]TaskDocument(nil), request.Documents...)
	if request.RequirementText != "" {
		if strings.TrimSpace(request.RequirementText) == "" || len(request.RequirementText) > 256<<10 {
			return CreateRequest{}, fmt.Errorf("%w: requirement text is empty or too long", executioncore.ErrInvalidIntent)
		}
		role := "primary"
		if len(documents) > 0 {
			role = "supplemental"
		}
		documents = append(documents, TaskDocument{Kind: "prd", Role: role, Title: "Task requirement", Source: "Direct input", Version: "inline-v1", Content: request.RequirementText})
	}
	return CreateRequest{
		ExecutionTarget:       request.ExecutionTarget,
		IdempotencyKey:        request.IdempotencyKey,
		RequirementText:       request.RequirementText,
		CreationSource:        source,
		WorkspaceID:           request.WorkspaceID,
		ProjectID:             request.ProjectID,
		Title:                 request.Title,
		FlowID:                request.FlowID,
		FlowVersion:           request.FlowVersion,
		Git:                   GitSelection{ConnectorID: request.GitConnectorID},
		Repository:            request.Repository,
		BaseBranch:            request.BaseBranch,
		FlowInputs:            cloneStringMap(request.FlowInputs),
		ModelRef:              llmgateway.ModelRef{GatewayID: request.ModelRef.GatewayID, Model: request.ModelRef.Model},
		ModelSource:           request.ModelSource,
		PersonalProviderModel: personalProvider,
		Documents:             documents,
		WorkItems:             append([]WorkItem(nil), request.WorkItems...),
		KnowledgeBaseIDs:      append([]string(nil), request.KnowledgeBaseIDs...),
		LarkConnectionID:      request.LarkConnectionID,
		ConnectorSelections:   append([]taskcontract.ConnectorSelection(nil), request.ConnectorSelections...),
		ArtifactConfiguration: artifactruntime.CloneSelection(request.ArtifactConfiguration),
		CreatedByUserID:       request.CreatedByUserID,
		RuntimeClass:          request.RuntimeClass,
		RuntimeSize:           request.RuntimeSize,
		WorkloadID:            request.WorkloadID,
	}, nil
}

func taskCreationSource(request taskcontract.CreateRequest) (*taskcontract.TaskCreationSource, error) {
	if request.CreationSource == nil {
		return nil, nil
	}
	value := *request.CreationSource
	if value.Kind != "chat_proposal" || strings.TrimSpace(value.ProposalID) == "" || strings.TrimSpace(value.ConversationID) == "" ||
		value.WorkspaceID != request.WorkspaceID || value.UserID != request.CreatedByUserID {
		return nil, fmt.Errorf("%w: invalid task creation source", executioncore.ErrInvalidIntent)
	}
	return &value, nil
}
