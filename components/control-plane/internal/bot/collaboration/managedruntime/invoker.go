// Package managedruntime adapts a Fusion-managed Agent Release to the durable
// Harness execution boundary. It deliberately does not execute a model in the
// Control Plane process.
package managedruntime

import (
	"context"
	"errors"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/managedrole"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/bot/collaboration"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

var (
	ErrInvalid     = errors.New("invalid managed Role Agent execution")
	ErrUnavailable = errors.New("managed Role Agent execution is unavailable")
)

// Definition is the immutable, non-secret execution definition resolved from
// the Agent Release lock. Skill and MCP references must already be pinned to a
// concrete release; the Harness capability resolver remains authoritative for
// their digest and runtime materialization.
type Definition struct {
	IdentitySource  string
	AgentID         string
	ReleaseID       string
	ReleaseDigest   string
	RolePrompt      string
	Capabilities    []assetlibrary.ManagedCapabilityReference
	MCPToolPolicies map[string]map[string]string
	DefaultModel    *assetlibrary.ManagedModelRecommendation
}

// RoleMemoryAgentID 返回旧角色记忆的资产身份；员工经验由独立权威冻结，不能进入旧角色记忆。
func (d Definition) RoleMemoryAgentID() string {
	if d.IdentitySource == "employee" {
		return ""
	}
	return d.AgentID
}

type WorkspaceBinding struct {
	WorkspaceID           string
	ConversationID        string
	Path                  string
	EnvironmentGeneration uint64
}

// WorkspaceResolver resolves the current Conversation workspace on every
// invocation. Path is a locator inside the user's Development Environment; it
// is never treated as authorization or assumed to be mounted in another Pod.
type WorkspaceResolver interface {
	ResolveConversationWorkspace(context.Context, identity.Principal, string, string) (WorkspaceBinding, error)
}

type StartRequest struct {
	ExecutionBinding *collaboration.ExecutionBinding
	// Target 是首次 Start 之前固定并随 Working 意图持久化的云执行环境；Start 重试也必须使用它。
	Target                   *collaboration.ExecutionTarget
	InvocationID             string
	SessionID                string
	TurnID                   string
	UserID                   string
	Workspace                WorkspaceBinding
	Definition               Definition
	Instruction              string
	ConnectionRef            string
	ConnectionRevision       uint64
	ProfileDigest            string
	CapabilitySnapshotDigest string
	// Memory 是本次 invocation 的冻结私有记忆；为 nil 表示临时角色或升级前遗留的旧格式恢复。
	Memory *collaboration.FrozenMemory
}

type State string

const (
	StateWorking       State = "working"
	StateInputRequired State = "input_required"
	StateCompleted     State = "completed"
	StateFailed        State = "failed"
)

type Execution struct {
	Content         []contentv1.Part
	UIArtifacts     []managedrole.UIArtifact
	LearningPending bool
	ID              string
	State           State
	Text            string
}

// ExecutionPort is implemented by the durable single-WorkNode Harness service.
// Start must be idempotent by InvocationID and persist its execution identity
// before returning. Get must recover state after a Control Plane restart.
//
// Start、Get、Cancel 与 Reconcile 都只能作用于 target 指定的原云执行环境：实现必须核对 owner、
// 环境标识与 generation，原环境不可达或已被重建时返回 ErrUnavailable，绝不解析当前环境替代。
// target 为空（无原目标证据）同样按 ErrUnavailable 处理，不猜测当前环境。
type ExecutionPort interface {
	Start(context.Context, identity.Principal, StartRequest) (Execution, error)
	Get(ctx context.Context, principal identity.Principal, workspaceID, conversationID, executionID string, target *collaboration.ExecutionTarget) (Execution, error)
}

func (i *Invoker) Cancel(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) error {
	if i == nil || principal.SubjectID == "" || lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole || strings.TrimSpace(input.ExecutionID) == "" {
		return collaboration.ErrInvalid
	}
	cancel, ok := i.config.Executions.(interface {
		Cancel(context.Context, identity.Principal, string, string, string, *collaboration.ExecutionTarget) error
	})
	if !ok {
		return collaboration.ErrExecutionUnavailable
	}
	if err := cancel.Cancel(ctx, principal, lock.WorkspaceID, input.ConversationID, input.ExecutionID, input.ExecutionTarget); err != nil {
		if errors.Is(err, ErrUnavailable) {
			return collaboration.ErrExecutionUnavailable
		}
		return collaboration.ErrInvocationFailed
	}
	return nil
}

// ExecutionReconciler 是 ExecutionPort 的可选能力：仅针对固定的原执行，用其所属 owner 的
// 身份请求取消并只读核对状态。实现不得要求调用方仍能访问 workspace（撤权正是它的使用场景），
// 但必须只作用于 owner 自己的执行环境与该执行，且只返回状态，不返回输出文本。
// target 是启动前固定的原云执行环境；缺失或与当前环境不符时必须 ErrUnavailable，不得改投。
type ExecutionReconciler interface {
	Reconcile(ctx context.Context, owner identity.Principal, workspaceID, conversationID, executionID string, target *collaboration.ExecutionTarget) (State, error)
}

// Reconcile 实现 collaboration.ExecutionReconciler。它不 Start、不解析当前 workspace，也不返回输出。
func (i *Invoker) Reconcile(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.ReconcileState, error) {
	if i == nil || principal.SubjectID == "" || lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole || strings.TrimSpace(input.ExecutionID) == "" || strings.TrimSpace(input.ConversationID) == "" {
		return "", collaboration.ErrInvalid
	}
	reconciler, ok := i.config.Executions.(ExecutionReconciler)
	if !ok {
		return "", collaboration.ErrExecutionUnavailable
	}
	state, err := reconciler.Reconcile(ctx, principal, lock.WorkspaceID, input.ConversationID, strings.TrimSpace(input.ExecutionID), input.ExecutionTarget)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return "", collaboration.ErrExecutionUnavailable
		}
		return "", collaboration.ErrInvocationFailed
	}
	switch state {
	case StateCompleted, StateFailed:
		return collaboration.ReconcileTerminal, nil
	case StateWorking, StateInputRequired:
		return collaboration.ReconcileRunning, nil
	default:
		return "", collaboration.ErrInvocationFailed
	}
}

type Config struct {
	Workspaces WorkspaceResolver
	Executions ExecutionPort
}

type Invoker struct{ config Config }

func New(config Config) (*Invoker, error) {
	if config.Workspaces == nil || config.Executions == nil {
		return nil, ErrInvalid
	}
	return &Invoker{config: config}, nil
}

func (i *Invoker) Invoke(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	if i == nil || principal.SubjectID == "" || strings.TrimSpace(lock.WorkspaceID) == "" || strings.TrimSpace(input.InvocationID) == "" || strings.TrimSpace(input.Instruction) == "" {
		return collaboration.InvokeOutput{}, collaboration.ErrInvalid
	}
	var execution Execution
	var err error
	if executionID := strings.TrimSpace(input.ExecutionID); executionID != "" {
		execution, err = i.config.Executions.Get(ctx, principal, lock.WorkspaceID, input.ConversationID, executionID, input.ExecutionTarget)
	} else {
		definition, resolveErr := definitionFromLock(lock)
		if resolveErr != nil {
			return collaboration.InvokeOutput{}, collaboration.ErrForbidden
		}
		definition, resolveErr = applyCapabilityAllowance(definition, input.CapabilityAllowance)
		if resolveErr != nil {
			return collaboration.InvokeOutput{}, collaboration.ErrForbidden
		}
		workspace, workspaceErr := i.config.Workspaces.ResolveConversationWorkspace(ctx, principal, lock.WorkspaceID, input.ConversationID)
		if workspaceErr != nil || validateWorkspace(lock, workspace) != nil {
			return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
		}
		execution, err = i.config.Executions.Start(ctx, principal, StartRequest{
			ExecutionBinding: input.ExecutionBinding, Target: input.ExecutionTarget, InvocationID: input.InvocationID, SessionID: input.SessionID, TurnID: input.TurnID, UserID: principal.SubjectID, Workspace: workspace,
			Definition: definition, Instruction: strings.TrimSpace(input.Instruction), Memory: input.Memory,
			ProfileDigest: input.ProfileDigest, CapabilitySnapshotDigest: input.CapabilitySnapshotDigest,
			ConnectionRef: allowanceConnection(input.CapabilityAllowance), ConnectionRevision: allowanceRevision(input.CapabilityAllowance),
		})
	}
	if err != nil {
		if errors.Is(err, collaboration.ErrPersonalCredentialRequired) {
			return collaboration.InvokeOutput{}, err
		}
		if errors.Is(err, ErrUnavailable) {
			return collaboration.InvokeOutput{}, collaboration.ErrExecutionUnavailable
		}
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	return mapExecution(execution)
}

func (i *Invoker) Poll(ctx context.Context, principal identity.Principal, lock collaboration.AgentLock, input collaboration.InvokeInput) (collaboration.InvokeOutput, error) {
	if i == nil || principal.SubjectID == "" || lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole || strings.TrimSpace(input.ExecutionID) == "" {
		return collaboration.InvokeOutput{}, collaboration.ErrInvalid
	}
	execution, err := i.config.Executions.Get(ctx, principal, lock.WorkspaceID, input.ConversationID, strings.TrimSpace(input.ExecutionID), input.ExecutionTarget)
	if err != nil {
		if errors.Is(err, ErrUnavailable) {
			return collaboration.InvokeOutput{}, collaboration.ErrExecutionUnavailable
		}
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	return mapExecution(execution)
}

func applyCapabilityAllowance(definition Definition, allowance *collaboration.CapabilityAllowance) (Definition, error) {
	if allowance == nil {
		return definition, nil
	}
	if allowance.SnapshotDigest == "" || allowance.SnapshotDigest != collaboration.CapabilitySnapshotDigest(allowance.Refs) {
		return Definition{}, ErrInvalid
	}
	selected := make([]assetlibrary.ManagedCapabilityReference, 0, len(allowance.Refs))
	for _, ref := range allowance.Refs {
		matched := false
		for _, released := range definition.Capabilities {
			if released.Kind == ref.Kind && released.Name == ref.Name && released.Version == ref.Version && released.Digest == ref.Digest {
				selected = append(selected, released)
				matched = true
				break
			}
		}
		if !matched {
			return Definition{}, ErrInvalid
		}
	}
	for _, released := range definition.Capabilities {
		if !released.IsRequired() {
			continue
		}
		found := false
		for _, ref := range selected {
			if ref.Kind == released.Kind && ref.Name == released.Name {
				found = true
				break
			}
		}
		if !found {
			return Definition{}, ErrInvalid
		}
	}
	definition.Capabilities = selected
	return definition, nil
}

func definitionFromLock(lock collaboration.AgentLock) (Definition, error) {
	if lock.ExecutionKind != assetlibrary.AgentExecutionManagedRole || lock.ManagedRole == nil || strings.TrimSpace(lock.ReleaseID) == "" || strings.TrimSpace(lock.ReleaseDigest) == "" || strings.TrimSpace(lock.ManagedRole.Instructions) == "" {
		return Definition{}, ErrInvalid
	}
	refs := append([]assetlibrary.ManagedCapabilityReference(nil), lock.ManagedRole.CapabilityRefs...)
	for _, ref := range refs {
		if (ref.Kind != "skill" && ref.Kind != "mcp") || strings.TrimSpace(ref.Name) == "" || strings.TrimSpace(ref.Version) == "" || ref.Version == "latest" || !strings.HasPrefix(ref.Digest, "sha256:") {
			return Definition{}, ErrInvalid
		}
	}
	var defaultModel *assetlibrary.ManagedModelRecommendation
	if lock.ManagedRole.DefaultModel != nil {
		copy := *lock.ManagedRole.DefaultModel
		defaultModel = &copy
	}
	agentID := lock.AssetID
	if lock.IdentitySource == "temporary" {
		agentID = ""
	}
	return Definition{IdentitySource: lock.IdentitySource, AgentID: agentID, ReleaseID: lock.ReleaseID, ReleaseDigest: lock.ReleaseDigest, RolePrompt: lock.ManagedRole.Instructions, Capabilities: refs, MCPToolPolicies: mcpassetpolicy.CloneBindings(lock.ManagedRole.MCPToolPolicies), DefaultModel: defaultModel}, nil
}

func validateWorkspace(lock collaboration.AgentLock, value WorkspaceBinding) error {
	if value.WorkspaceID != lock.WorkspaceID || strings.TrimSpace(value.ConversationID) == "" || strings.TrimSpace(value.Path) == "" || value.EnvironmentGeneration == 0 {
		return ErrInvalid
	}
	return nil
}

func mapExecution(value Execution) (collaboration.InvokeOutput, error) {
	if strings.TrimSpace(value.ID) == "" {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	result := collaboration.InvokeOutput{ExecutionID: value.ID}
	switch value.State {
	case StateWorking:
		result.Status = collaboration.SessionWorking
	case StateInputRequired:
		result.Status, result.Text = collaboration.SessionInputRequired, strings.TrimSpace(value.Text)
	case StateCompleted:
		result.Status, result.Text = collaboration.SessionReady, strings.TrimSpace(value.Text)
		result.Content = chatcontent.Clone(value.Content)
		if result.Content != nil {
			result.Text = strings.TrimSpace(chatcontent.Text(result.Content))
		}
	case StateFailed:
		return collaboration.InvokeOutput{}, collaboration.ErrExecutionFailed
	default:
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	if value.State != StateWorking && result.Text == "" && len(result.Content) == 0 {
		return collaboration.InvokeOutput{}, collaboration.ErrInvocationFailed
	}
	return result, nil
}

func allowanceConnection(a *collaboration.CapabilityAllowance) string {
	if a == nil || !a.ConnectorAuthorized {
		return ""
	}
	return a.ConnectionRef
}
func allowanceRevision(a *collaboration.CapabilityAllowance) uint64 {
	if a == nil || !a.ConnectorAuthorized {
		return 0
	}
	return a.ConnectionRevision
}
