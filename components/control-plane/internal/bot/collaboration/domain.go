// Package roleagent owns temporary, conversation-scoped collaborators used by
// AgentBot. A Role Agent never becomes a Workspace member and never inherits
// the inviting user's Personal Memory or credentials.
package collaboration

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	"strings"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

var (
	ErrInvalid           = errors.New("invalid Role Agent request")
	ErrForbidden         = errors.New("Role Agent operation forbidden")
	ErrNotFound          = errors.New("Role Agent record not found")
	ErrConflict          = errors.New("Role Agent record changed")
	ErrAgentUnavailable  = errors.New("Role Agent release is unavailable")
	ErrMemoryUnavailable = errors.New("Role Agent memory is unavailable")
	// ErrExecutionUnavailable means the managed execution boundary could not
	// be reached or read. The persisted invocation remains working and callers
	// may retry it with the same invocation/execution identity.
	ErrExecutionUnavailable     = errors.New("Role Agent execution is temporarily unavailable")
	ErrExecutionBindingRequired = errors.New("Role Agent execution binding is required")
	ErrInvocationFailed         = errors.New("Role Agent invocation failed")
	// ErrExecutionFailed 表示原执行回执明确报告失败（区别于查询本身出错）；仍满足 errors.Is(ErrInvocationFailed)。
	ErrExecutionFailed    = fmt.Errorf("%w: execution reported failure", ErrInvocationFailed)
	ErrUnsupportedBinding = errors.New("A2A protocol binding is unsupported")
)

// ErrPersonalCredentialRequired 要求执行用户配置自己的模型凭据。
var ErrPersonalCredentialRequired = errors.New("personal model credential is required")

type RecommendationSource string

const (
	RecommendationByUser      RecommendationSource = "user"
	RecommendationByMainAgent RecommendationSource = "main_agent"
)

type RecommendationStatus string

const (
	RecommendationPending   RecommendationStatus = "pending"
	RecommendationConfirmed RecommendationStatus = "confirmed"
	RecommendationDismissed RecommendationStatus = "dismissed"
)

type SessionStatus string

const (
	SessionReady         SessionStatus = "ready"
	SessionWorking       SessionStatus = "working"
	SessionInputRequired SessionStatus = "input_required"
	SessionFailed        SessionStatus = "failed"
	SessionLeft          SessionStatus = "left"
)

// AgentLock is the immutable, non-secret execution identity captured from one
// visible Marketplace Agent Release when a recommendation is created.
type AgentLock struct {
	IdentitySource         string                          `json:"identitySource,omitempty"`
	ExecutionKind          assetlibrary.AgentExecutionKind `json:"executionKind"`
	ManagedRole            *assetlibrary.ManagedRoleSpec   `json:"managedRole,omitempty"`
	ArtifactConfiguration  *artifactruntime.Selection      `json:"artifactConfiguration,omitempty"`
	ConfigurationSnapshots []artifactruntime.Snapshot      `json:"configurationSnapshots,omitempty"`
	WorkspaceID            string                          `json:"workspaceId"`
	AssetID                string                          `json:"assetId"`
	AssetName              string                          `json:"assetName"`
	DisplayName            string                          `json:"displayName"`
	ReleaseID              string                          `json:"releaseId"`
	ReleaseVersion         string                          `json:"releaseVersion"`
	ReleaseDigest          string                          `json:"releaseDigest"`
	InterfaceURL           string                          `json:"interfaceUrl"`
	ProtocolBinding        string                          `json:"protocolBinding"`
	ProtocolVersion        string                          `json:"protocolVersion"`
	Tenant                 string                          `json:"tenant,omitempty"`
	Streaming              bool                            `json:"streaming"`
	SecuritySchemes        []string                        `json:"securitySchemes"`
	SecurityDefinitions    map[string]json.RawMessage      `json:"securityDefinitions,omitempty"`
	SecurityRequirements   []json.RawMessage               `json:"securityRequirements,omitempty"`
}

type CredentialKind string

const (
	CredentialBearer CredentialKind = "bearer"
	CredentialAPIKey CredentialKind = "api_key"
)

// CredentialStatus is the non-secret configuration projected to Console.
// The encrypted value remains in Control Plane storage and is never returned.
type CredentialStatus struct {
	WorkspaceID  string         `json:"workspaceId"`
	UserID       string         `json:"userId"`
	AgentAssetID string         `json:"agentAssetId"`
	Scheme       string         `json:"scheme"`
	Kind         CredentialKind `json:"kind"`
	HeaderName   string         `json:"headerName,omitempty"`
	Configured   bool           `json:"configured"`
	Revision     uint64         `json:"revision"`
	UpdatedAt    time.Time      `json:"updatedAt"`
}

type SaveCredentialRequest struct {
	WorkspaceID      string         `json:"workspaceId"`
	AgentAssetID     string         `json:"agentAssetId"`
	Scheme           string         `json:"scheme"`
	Kind             CredentialKind `json:"kind"`
	HeaderName       string         `json:"headerName,omitempty"`
	Secret           *string        `json:"secret,omitempty"`
	ExpectedRevision uint64         `json:"expectedRevision"`
}

type DeleteCredentialRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	AgentAssetID     string `json:"agentAssetId"`
	Scheme           string `json:"scheme"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type ResolvedCredential struct {
	Authorization string
	Headers       map[string]string
}

type CredentialRecord = credentialRecord

type credentialRecord struct {
	CredentialStatus
	Ciphertext string
	KeyVersion string
}

type Recommendation struct {
	ID             string               `json:"id"`
	ConversationID string               `json:"conversationId"`
	WorkspaceID    string               `json:"workspaceId"`
	UserID         string               `json:"userId"`
	TurnID         string               `json:"turnId,omitempty"`
	Source         RecommendationSource `json:"source"`
	Reason         string               `json:"reason"`
	Agent          AgentLock            `json:"agent"`
	Status         RecommendationStatus `json:"status"`
	Revision       uint64               `json:"revision"`
	IdempotencyKey string               `json:"-"`
	CreatedAt      time.Time            `json:"createdAt"`
	UpdatedAt      time.Time            `json:"updatedAt"`
	DecidedAt      *time.Time           `json:"decidedAt,omitempty"`
}

// ExecutionBinding belongs to a conversation member, never to its Hub identity.
// Empty bindings retain the legacy managed/A2A execution path.
type ExecutionBinding struct {
	RuntimeID string                               `json:"runtimeId"`
	GatewayID string                               `json:"gatewayId,omitempty"`
	Model     string                               `json:"model,omitempty"`
	LocalCLI  *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
}

// Valid 区分云 Gateway 选择与个人 CLI 配置；个人 CLI 的空 ModelID 表示继承本机默认模型。
func (b ExecutionBinding) Valid() bool {
	if _, ok := agentruntime.Lookup(b.RuntimeID); !ok || strings.TrimSpace(b.RuntimeID) != b.RuntimeID {
		return false
	}
	if b.LocalCLI != nil {
		return b.LocalCLI.Validate() == nil && b.LocalCLI.RuntimeID == b.RuntimeID && b.GatewayID == "" && b.Model == ""
	}
	return b.GatewayID != "" && b.Model != ""
}

// Equal 比较冻结的非敏感身份，不以指针地址判定两次同配置选择冲突。
func (b ExecutionBinding) Equal(other ExecutionBinding) bool {
	if b.RuntimeID != other.RuntimeID || b.GatewayID != other.GatewayID || b.Model != other.Model {
		return false
	}
	if b.LocalCLI == nil || other.LocalCLI == nil {
		return b.LocalCLI == nil && other.LocalCLI == nil
	}
	return *b.LocalCLI == *other.LocalCLI
}

// ExecutionTarget 固定一次 managed 调用所属的云执行环境：owner、环境标识与 generation。
// 它在首次 Start 之前取得，并与 Working 意图同一次 CAS 持久化；之后的 Start 重试、Get、Cancel
// 与撤权对账都必须精确核对这个原目标，原环境不可达、被重建（generation 变化）时是 Unavailable/未知，
// 绝不改投当前环境。它独立于 ExecutionBinding（后者只是模型/runtime 选择锁，不含机器事实）。
type ExecutionTarget struct {
	Kind          string `json:"kind,omitempty"`
	OwnerID       string `json:"ownerId"`
	EnvironmentID string `json:"environmentId"`
	MachineID     string `json:"machineId,omitempty"`
	Generation    uint64 `json:"generation"`
}

const (
	ExecutionTargetCloud   = "development_environment"
	ExecutionTargetMachine = "personal_machine"
)

func (t ExecutionTarget) Valid() bool {
	if t.OwnerID == "" || t.Generation == 0 {
		return false
	}
	switch t.Kind {
	case "", ExecutionTargetCloud:
		return t.EnvironmentID != "" && t.MachineID == ""
	case ExecutionTargetMachine:
		return t.MachineID != "" && t.EnvironmentID == ""
	default:
		return false
	}
}

type Session struct {
	ExecutionBinding *ExecutionBinding `json:"executionBinding,omitempty"`
	// ExecutionTarget 为空表示没有原目标证据（未接入解析器或升级前的历史执行）：
	// 生产执行端口对这类执行的 Get/Cancel/对账一律 Unavailable，不猜测当前环境。
	ExecutionTarget  *ExecutionTarget `json:"executionTarget,omitempty"`
	ID               string           `json:"id"`
	RecommendationID string           `json:"recommendationId"`
	ConversationID   string           `json:"conversationId"`
	WorkspaceID      string           `json:"workspaceId"`
	UserID           string           `json:"userId"`
	Agent            AgentLock        `json:"agent"`
	Status           SessionStatus    `json:"status"`
	Revision         uint64           `json:"revision"`
	RemoteContextID  string           `json:"remoteContextId,omitempty"`
	RemoteTaskID     string           `json:"remoteTaskId,omitempty"`
	LastInvocationID string           `json:"lastInvocationId,omitempty"`
	// LastInvocationTurnID is retained for durable managed-execution recovery.
	// It remains internal; the Conversation Turn is its only user-visible locator.
	LastInvocationTurnID string           `json:"-"`
	LastInstruction      string           `json:"lastInstruction,omitempty"`
	ExecutionID          string           `json:"executionId,omitempty"`
	LastOutput           string           `json:"lastOutput,omitempty"`
	LastContent          []contentv1.Part `json:"lastContent,omitempty"`
	LastFailureCode      string           `json:"lastFailureCode,omitempty"`
	// MemoryIntent 是 managed 角色本次 invocation 的记忆冻结意图，只含 Frame 引用与摘要，
	// 不含记忆正文；正文只存在于 rolememory 的文件回执中。
	MemoryIntent *MemoryIntent `json:"memoryIntent,omitempty"`
	// CapabilityAllowance 是本次 invocation 冻进原生执行的能力引用。为空表示沿用发布物的全部能力。
	CapabilityAllowance *CapabilityAllowance `json:"capabilityAllowance,omitempty"`
	CreatedAt           time.Time            `json:"createdAt"`
	UpdatedAt           time.Time            `json:"updatedAt"`
	LeftAt              *time.Time           `json:"leftAt,omitempty"`
}

type EventType string

const (
	EventRecommended        EventType = "role_agent.recommended"
	EventConfirmed          EventType = "role_agent.confirmed"
	EventDismissed          EventType = "role_agent.dismissed"
	EventInvocationStarted  EventType = "role_agent.invocation.started"
	EventInvocationProgress EventType = "role_agent.invocation.progress"
	EventInvocationDone     EventType = "role_agent.invocation.completed"
	EventInvocationFailed   EventType = "role_agent.invocation.failed"
	EventLeft               EventType = "role_agent.left"
)

type Event struct {
	ID               string          `json:"id"`
	ConversationID   string          `json:"conversationId"`
	RecommendationID string          `json:"recommendationId,omitempty"`
	SessionID        string          `json:"sessionId,omitempty"`
	TurnID           string          `json:"turnId,omitempty"`
	Type             EventType       `json:"type"`
	ActorUserID      string          `json:"actorUserId"`
	Data             json.RawMessage `json:"data"`
	OccurredAt       time.Time       `json:"occurredAt"`
}

// InManagedDelegationScope 识别同一会话中可作为托管委派候选的已确认成员。
func (session Session) InManagedDelegationScope(ownerID, workspaceID, conversationID string) bool {
	agent := session.Agent
	return session.ID != "" && session.UserID == ownerID && session.WorkspaceID == workspaceID &&
		session.ConversationID == conversationID && session.Status != SessionLeft &&
		agent.ExecutionKind == assetlibrary.AgentExecutionManagedRole && agent.IdentitySource != "temporary" &&
		agent.AssetID != "" && agent.ReleaseID != "" && agent.ReleaseDigest != ""
}

type ConversationState struct {
	Recommendations []Recommendation `json:"recommendations"`
	Sessions        []Session        `json:"sessions"`
	Events          []Event          `json:"events"`
}

type InvocationRequest struct {
	InvocationID             string `json:"invocationId"`
	SessionID                string `json:"sessionId"`
	WorkspaceID              string `json:"workspaceId"`
	ConversationID           string `json:"conversationId"`
	TurnID                   string `json:"turnId"`
	Instruction              string `json:"instruction"`
	ProfileDigest            string `json:"profileDigest,omitempty"`
	CapabilitySnapshotDigest string `json:"capabilitySnapshotDigest,omitempty"`
	// CapabilityAllowance 限制本次原生执行可物化的 Skill/MCP。json 忽略，避免进入事件正文以外的外部合同。
	CapabilityAllowance *CapabilityAllowance `json:"-"`
}

// CapabilityAllowance 是本人配置与连接授权的交集。Refs 不含 Secret。
type CapabilityAllowance struct {
	Refs                []assetlibrary.ManagedCapabilityReference `json:"refs"`
	ConnectorAuthorized bool                                      `json:"connectorAuthorized"`
	// ConnectionRef 是已授权连接的标识，不是凭据。
	ConnectionRevision uint64 `json:"connectionRevision,omitempty"`
	ConnectionRef      string `json:"connectionRef,omitempty"`
	ProfileDigest      string `json:"profileDigest,omitempty"`
	SnapshotDigest     string `json:"snapshotDigest,omitempty"`
}

type InvocationResult struct {
	Content         []contentv1.Part `json:"content,omitempty"`
	InvocationID    string           `json:"invocationId"`
	SessionID       string           `json:"sessionId"`
	Status          SessionStatus    `json:"status"`
	Text            string           `json:"text"`
	ExecutionID     string           `json:"executionId,omitempty"`
	RemoteContextID string           `json:"remoteContextId,omitempty"`
	RemoteTaskID    string           `json:"remoteTaskId,omitempty"`
}

type DirectDispatchRequest struct {
	// 仅受信 Work 招募可请求新原生绑定；客户端 JSON 不能设置。
	FreshBinding                bool   `json:"-"`
	WorkIntent                  string `json:"workIntent,omitempty"`
	ExpectedRequirementRevision int64  `json:"expectedRequirementRevision,omitempty"`
	WorkspaceID                 string `json:"workspaceId"`
	ConversationID              string `json:"conversationId"`
	EmployeeID                  string `json:"employeeId,omitempty"`
	AgentAssetID                string `json:"agentAssetId,omitempty"`
	ReleaseVersion              string `json:"releaseVersion,omitempty"`
	Instruction                 string `json:"instruction"`
	ActionMode                  string `json:"actionMode,omitempty"`
	SessionID                   string `json:"sessionId,omitempty"`
	IdempotencyKey              string `json:"-"`
}

type DirectDispatchResult struct {
	Session    Session                                      `json:"session"`
	Invocation InvocationResult                             `json:"invocation"`
	Acceptance agentconversationv1.DirectDispatchAcceptance `json:"acceptance"`
}
