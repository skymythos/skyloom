package taskcontract

import (
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

type TaskCreationSource struct {
	Kind           string `json:"kind"`
	ProposalID     string `json:"proposalId"`
	ConversationID string `json:"conversationId"`
	WorkspaceID    string `json:"workspaceId"`
	UserID         string `json:"userId"`
}

type CreateRequest struct {
	CreationSource        *TaskCreationSource                  `json:"-"`
	RuntimeID             string                               `json:"runtimeId,omitempty"`
	RequirementText       string                               `json:"requirementText,omitempty"`
	ExecutionTarget       ExecutionTarget                      `json:"executionTarget"`
	IdempotencyKey        string                               `json:"idempotencyKey"`
	WorkspaceID           string                               `json:"workspaceId"`
	ProjectID             string                               `json:"projectId,omitempty"`
	Title                 string                               `json:"title"`
	FlowID                string                               `json:"flowId"`
	FlowVersion           string                               `json:"flowVersion"`
	GitConnectorID        string                               `json:"gitConnectorId,omitempty"`
	Repository            string                               `json:"repository"`
	BaseBranch            string                               `json:"baseBranch"`
	FlowInputs            map[string]string                    `json:"flowInputs,omitempty"`
	ModelRef              ModelRef                             `json:"modelRef"`
	ModelSource           string                               `json:"modelSource,omitempty"`
	LocalCLI              *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	Documents             []TaskDocument                       `json:"documents"`
	WorkItems             []WorkItem                           `json:"workItems"`
	KnowledgeBaseIDs      []string                             `json:"knowledgeBaseIds,omitempty"`
	CreatedByUserID       string                               `json:"createdByUserId,omitempty"`
	RuntimeClass          string                               `json:"runtimeClass,omitempty"`
	RuntimeSize           string                               `json:"runtimeSize,omitempty"`
	ConnectorSelections   []ConnectorSelection                 `json:"connectorSelections,omitempty"`
	ArtifactConfiguration *artifactruntime.Selection           `json:"artifactConfiguration,omitempty"`
	// WorkloadID is assigned by an internal product surface (for example a
	// Serverless Agent Bot). WorkloadKind is derived server-side from
	// RuntimeClass so callers cannot relabel telemetry across product scopes.
	WorkloadID string `json:"workloadId,omitempty"`

	// LarkConnectionID 只记录显式选择，不保存用户凭据或运行租约。
	LarkConnectionID string `json:"larkConnectionId,omitempty"`
}
