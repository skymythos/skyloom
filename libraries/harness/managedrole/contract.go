// Package managedrole defines the private Control Plane to Development
// Environment protocol for one Fusion-managed Role Agent execution.
package managedrole

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/agentruntime"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	contentv1 "github.com/SkyMythos-ai/fusion-harness/contracts/chatcontent/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	runnerv1 "github.com/SkyMythos-ai/fusion-harness/contracts/runner/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

const (
	StartPath   = "/internal/v1/managed-role-executions/start"
	CancelPath  = "/internal/v1/managed-role-executions/cancel"
	GetPath     = "/internal/v1/managed-role-executions/get"
	ProfilePath = "/internal/v1/managed-role-executions/profile"
	MaxBody     = 4 << 20
)

// ExecutionID 是 invocation 对应的确定性执行标识。Runner 用它建立回执，Control Plane 在
// 尚未记录执行 ID（例如 Start 响应丢失）且不得再次 Start 时，也用它只读核对原执行。
func ExecutionID(invocationID string) string {
	sum := sha256.Sum256([]byte(invocationID))
	return "task-" + hex.EncodeToString(sum[:8])
}

type State string

const (
	StateWorking       State = "working"
	StateInputRequired State = "input_required"
	StateCompleted     State = "completed"
	StateFailed        State = "failed"
)

type Model struct {
	GatewayID          string `json:"gatewayId"`
	GatewayRevision    uint64 `json:"gatewayRevision"`
	CredentialRevision uint64 `json:"credentialRevision"`
	ProviderID         string `json:"providerId"`
	ModelID            string `json:"modelId"`
	modelv1.Capabilities
	Protocol string `json:"protocol"`
	BaseURL  string `json:"baseUrl"`
	APIKey   string `json:"apiKey"`
}

// Equal 比较两个受管角色模型是否等价。
func (m Model) Equal(other Model) bool {
	return m.equalRevision(other) && m.equalCapabilities(other) && m.Protocol == other.Protocol && m.BaseURL == other.BaseURL && m.APIKey == other.APIKey
}

func (m Model) equalRevision(other Model) bool {
	return m.GatewayID == other.GatewayID &&
		m.GatewayRevision == other.GatewayRevision &&
		m.CredentialRevision == other.CredentialRevision &&
		m.ProviderID == other.ProviderID &&
		m.ModelID == other.ModelID
}

func (m Model) equalCapabilities(other Model) bool {
	return m.Capabilities.Equal(other.Capabilities)
}

// IsZero 报告受管角色模型是否为空值。
func (m Model) IsZero() bool {
	return m.Equal(Model{})
}

// StartRequest contains runtime secrets and must never be persisted or logged.
// The durable record stores only their non-secret revisions and the execution
// definition digest.
type StartRequest struct {
	// Coordinator 仅由控制面的持久根任务签发。子角色请求不得携带；凭据不进入执行账本。
	Coordinator *Coordinator `json:"coordinator,omitempty"`
	// MemberTools 只提供当前委派的帮助请求，不能签发 Main 招募/委派权限。
	MemberTools *Coordinator `json:"memberTools,omitempty"`
	// LarkCLI 是控制面为本次角色执行签发的短租约代理连接，不包含上游凭据。
	LarkCLI []agentbotv1.LarkCLIConnection `json:"larkCli,omitempty"`
	// LocalCLI 只携带个人机器确认的非敏感配置身份；与平台 Model 互斥，登录凭据始终留在本机。
	LocalCLI *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	// AgentID is the stable Hub asset identity; empty for temporary members and legacy callers.
	AgentID        string `json:"agentId,omitempty"`
	ActionMode     string `json:"actionMode,omitempty"`
	RuntimeID      string `json:"runtimeId,omitempty"`
	InvocationID   string `json:"invocationId"`
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	SessionID      string `json:"sessionId"`
	TurnID         string `json:"turnId"`
	ReleaseID      string `json:"releaseId"`
	ReleaseDigest  string `json:"releaseDigest"`
	// ProfileDigest 与 CapabilitySnapshotDigest 是本人配置和能力选择的非秘密摘要。
	// 空值不进入执行身份，以便升级前已经开始的执行仍能按原摘要恢复。
	ProfileDigest            string `json:"profileDigest,omitempty"`
	CapabilitySnapshotDigest string `json:"capabilitySnapshotDigest,omitempty"`
	RolePrompt               string `json:"rolePrompt"`
	Instruction              string `json:"instruction"`
	// InstructionContext is a frozen chat Turn projection, independent of the
	// published Role prompt and the user's bounded task instruction.
	InstructionContext string `json:"instructionContext,omitempty"`
	// MemoryContext 是 Control Plane 冻结的版本化角色记忆上下文。旧 Runner 的严格解码会拒绝
	// 这个未知字段，因此新格式不会被静默忽略。
	MemoryContext *MemoryContext          `json:"memoryContext,omitempty"`
	Model         Model                   `json:"model"`
	Capabilities  runnerv1.CapabilityLock `json:"capabilities,omitempty"`
	// CapabilityDownloadToken authorizes only the immutable Skill URLs in
	// Capabilities and is consumed before the execution starts.
	CapabilityDownloadToken string `json:"capabilityDownloadToken,omitempty"`
	// MCPSecrets is keyed by locked MCP capability ID. Values are transient
	// environment variables and must never enter the durable execution record.
	MCPSecrets            map[string]map[string]string `json:"mcpSecrets,omitempty"`
	ArtifactConfiguration []byte                       `json:"artifactConfiguration,omitempty"`
	// GitCredentials are user-authorized HTTPS Git credentials consumed by the
	// native process only. They must not enter durable execution records.
	GitCredentials []agentbotv1.GitCredential `json:"gitCredentials,omitempty"`
}

type Coordinator struct {
	RootID string               `json:"rootId"`
	Server agentbotv1.MCPServer `json:"server"`
}

const (
	MemoryContextVersion       = 1
	MemoryPolicyOwnerPrivate   = "owner_private"
	MemoryPolicyAudienceShared = "audience_shared"
	// MaxMemoryText 是渲染后冻结记忆文本的传输上限，由 Control Plane 冻结与 Runner 校验共用。
	// 原始条目预算为 128KiB（标题+正文）；引用渲染时正文每字节至多变成 3 字节（空行 "> \n"），
	// 每条元数据（标题至多 200 个字符，转义后约 2KiB，含 ID/revision）至多 64 条约 150KiB；
	// 二者共享同一原始预算，最坏约 410KiB，故 512KiB 对任何合法条目集合都足够。
	MaxMemoryText = 512 << 10
)

// MemoryContext 是一次 invocation 冻结的记忆上下文。Runner 只物化它，不是记忆权威。
// BindingDigest/SnapshotDigest 是 Control Plane 回执的身份，Runner 不能重算，只作为冲突身份；
// TextDigest 是 Text 的 SHA-256 十六进制，用于校验传输完整性。
type MemoryContext struct {
	Version        int    `json:"version"`
	Policy         string `json:"policy"`
	OwnerID        string `json:"ownerId"`
	AgentID        string `json:"agentId"`
	ReleaseID      string `json:"releaseId"`
	ReleaseDigest  string `json:"releaseDigest"`
	WorkspaceID    string `json:"workspaceId"`
	ProjectID      string `json:"projectId,omitempty"`
	AudienceKind   string `json:"audienceKind"`
	AudienceID     string `json:"audienceId"`
	BindingDigest  string `json:"bindingDigest"`
	SnapshotDigest string `json:"snapshotDigest"`
	TextDigest     string `json:"textDigest"`
	Text           string `json:"text,omitempty"`
}

// OwnerPrivate 报告本上下文是否属于 owner 私有受众；用于核对私有和共享执行的受众。
func (m *MemoryContext) OwnerPrivate() bool { return m != nil && m.Policy == MemoryPolicyOwnerPrivate }

// Identity 是参与请求幂等摘要的规范化身份（不含正文，正文由 TextDigest 代表）。
func (m *MemoryContext) Identity() string {
	if m == nil {
		return ""
	}
	raw, _ := json.Marshal(struct {
		Version                                                                                                                 int
		Policy, Owner, Agent, Release, ReleaseDigest, Workspace, Project, AudienceKind, Audience, Binding, Snapshot, TextDigest string
	}{m.Version, m.Policy, m.OwnerID, m.AgentID, m.ReleaseID, m.ReleaseDigest, m.WorkspaceID, m.ProjectID, m.AudienceKind, m.AudienceID, m.BindingDigest, m.SnapshotDigest, m.TextDigest})
	return string(raw)
}

func (m *MemoryContext) validate(r StartRequest) error {
	if m.Version != MemoryContextVersion {
		return errors.New("managed Role Agent memory context version is unsupported")
	}
	switch {
	case m.Policy == MemoryPolicyOwnerPrivate && m.AudienceKind == "user" && m.AudienceID == m.OwnerID:
	case m.Policy == MemoryPolicyAudienceShared && m.AudienceKind == "group":
	default:
		return errors.New("managed Role Agent memory policy and audience disagree")
	}
	for _, value := range []string{m.OwnerID, m.AudienceID, m.BindingDigest, m.SnapshotDigest} {
		if !idPattern.MatchString(value) {
			return errors.New("managed Role Agent memory identity is invalid")
		}
	}
	if m.ProjectID != "" && !idPattern.MatchString(m.ProjectID) {
		return errors.New("managed Role Agent memory identity is invalid")
	}
	if r.AgentID == "" || m.AgentID != r.AgentID || m.ReleaseID != r.ReleaseID || m.ReleaseDigest != r.ReleaseDigest || m.WorkspaceID != r.WorkspaceID {
		return errors.New("managed Role Agent memory context does not match the execution")
	}
	if len(m.Text) > MaxMemoryText {
		return errors.New("managed Role Agent memory text is too large")
	}
	sum := sha256.Sum256([]byte(m.Text))
	if m.TextDigest != hex.EncodeToString(sum[:]) {
		return errors.New("managed Role Agent memory text is corrupt")
	}
	return nil
}

// MemoryText 返回本次执行应物化的记忆文本：新格式只取已校验的 MemoryContext，没有冻结上下文时不注入记忆。
func (r StartRequest) MemoryText() string {
	if r.MemoryContext != nil {
		return r.MemoryContext.Text
	}
	return ""
}

type GetRequest struct {
	WorkspaceID    string `json:"workspaceId"`
	ConversationID string `json:"conversationId"`
	ExecutionID    string `json:"executionId"`
}

type UIArtifact struct {
	ToolCallID string          `json:"toolCallId"`
	Candidate  json.RawMessage `json:"candidate"`
}
type Execution struct {
	UIArtifacts []UIArtifact     `json:"uiArtifacts,omitempty"`
	Content     []contentv1.Part `json:"content,omitempty"`
	// NoFutureAccept 仅由原 Runner 的持久取消屏障证明；404 或取消请求成功不构成此证明。
	NoFutureAccept bool `json:"noFutureAccept,omitempty"`
	// LearningPending retains the bounded model lease after the business result is durable.
	LearningPending bool   `json:"learningPending,omitempty"`
	ExecutionID     string `json:"executionId"`
	State           State  `json:"state"`
	Text            string `json:"text,omitempty"`
	ErrorCode       string `json:"errorCode,omitempty"`
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func (r StartRequest) Validate() error {
	if err := agentbotv1.ValidateLarkCLIConnections(r.LarkCLI); err != nil {
		return err
	}
	if len(r.LarkCLI) != 0 && r.RuntimeID == "" {
		return errors.New("managed Role Agent CLI connection requires a native runtime")
	}
	if m := r.MemberTools; m != nil {
		u, err := url.Parse(m.Server.URL)
		if r.Coordinator != nil || !idPattern.MatchString(m.RootID) || r.RuntimeID == "" || m.Server.Name != "skymythos-work-member" || err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || len(m.Server.Headers) != 2 {
			return errors.New("managed Role Agent member capability is invalid")
		}
		if r.LocalCLI != nil && u.Scheme != "https" {
			return errors.New("local member tools require HTTPS")
		}
	}
	if c := r.Coordinator; c != nil {
		u, err := url.Parse(c.Server.URL)
		if !idPattern.MatchString(c.RootID) || r.RuntimeID == "" || c.Server.Name != "skymythos-role-coordinator" || err != nil || u.Host == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || len(c.Server.Headers) != 2 {
			return errors.New("managed Role Agent coordinator capability is invalid")
		}
		if r.LocalCLI != nil && u.Scheme != "https" {
			return errors.New("local coordinator requires HTTPS")
		}
	}
	if r.AgentID != "" && !idPattern.MatchString(r.AgentID) {
		return errors.New("managed Role Agent learning identity is invalid")
	}
	for _, value := range []string{r.InvocationID, r.WorkspaceID, r.ConversationID, r.SessionID, r.TurnID, r.ReleaseID} {
		if !idPattern.MatchString(value) {
			return errors.New("managed Role Agent identity is invalid")
		}
	}
	if r.RuntimeID != "" && r.ActionMode != "automatic" && r.ActionMode != "smart_approval" && r.ActionMode != "confirm_each" {
		return errors.New("member action mode is required")
	}
	if r.LocalCLI != nil {
		if r.LocalCLI.Validate() != nil || r.LocalCLI.RuntimeID != r.RuntimeID || !r.Model.IsZero() || len(r.GitCredentials) != 0 || len(r.LarkCLI) != 0 {
			return errors.New("managed Role Agent local CLI selection is invalid")
		}
	} else if r.RuntimeID != "" && !agentruntime.Supports(r.RuntimeID, runnerv1.ModelProtocol(r.Model.Protocol)) {
		return errors.New("member runtime does not support model protocol")
	}
	if strings.TrimSpace(r.ReleaseDigest) == "" || strings.TrimSpace(r.RolePrompt) == "" || strings.TrimSpace(r.Instruction) == "" || len(r.RolePrompt) > 64<<10 || len(r.Instruction) > 16<<10 || len(r.InstructionContext) > 128<<10 {
		return errors.New("managed Role Agent definition is invalid")
	}
	if r.MemoryContext != nil {
		if err := r.MemoryContext.validate(r); err != nil {
			return err
		}
	}
	if r.LocalCLI == nil && (r.Model.GatewayID == "" || r.Model.GatewayRevision == 0 || r.Model.CredentialRevision == 0 || r.Model.ProviderID == "" || r.Model.ModelID == "" || r.Model.Protocol == "" || r.Model.BaseURL == "" || r.Model.APIKey == "" || r.Model.ContextWindowTokens < 0 || r.Model.MaxOutputTokens < 0) {
		return errors.New("managed Role Agent model is incomplete")
	}
	if err := runnerv1.ValidateCapabilityLock(r.Capabilities); err != nil {
		return err
	}
	if len(r.Capabilities.Skills) > 0 && strings.TrimSpace(r.CapabilityDownloadToken) == "" {
		return errors.New("managed Role Agent Skill download token is missing")
	}
	lockedMCP := make(map[string]struct{}, len(r.Capabilities.LocalMCP)+len(r.Capabilities.RemoteMCP))
	for _, item := range r.Capabilities.StdioMCP {
		lockedMCP[item.ID] = struct{}{}
	}
	for _, item := range r.Capabilities.LocalMCP {
		lockedMCP[item.ID] = struct{}{}
	}
	for _, item := range r.Capabilities.RemoteMCP {
		lockedMCP[item.ID] = struct{}{}
	}
	for id := range r.MCPSecrets {
		if _, exists := lockedMCP[id]; !exists {
			return errors.New("managed Role Agent MCP secret is not locked")
		}
	}
	return nil
}

func (r GetRequest) Validate() error {
	for _, value := range []string{r.WorkspaceID, r.ConversationID, r.ExecutionID} {
		if !idPattern.MatchString(value) {
			return errors.New("managed Role Agent execution lookup is invalid")
		}
	}
	return nil
}

func (e Execution) Validate() error {
	if len(e.Content) > 0 && e.State != StateCompleted {
		return errors.New("content requires a completed execution")
	}
	encoded, err := json.Marshal(e.Content)
	if err != nil || len(encoded) > MaxBody {
		return errors.New("invalid execution content")
	}
	seenParts := map[string]bool{}
	seenTools := map[string]bool{}
	var composer chatcontent.Composer
	for _, part := range e.Content {
		if part.ID == "" || seenParts[part.ID] {
			return errors.New("invalid execution content identity")
		}
		seenParts[part.ID] = true
		switch part.Type {
		case contentv1.TextPart:
			if len(part.Text) > MaxBody {
				return errors.New("execution content text too large")
			}
		case contentv1.UIPart:
			if part.Format != contentv1.FusionUIFormat || seenTools[part.ToolCallID] || !composer.Present(part.ToolCallID, part.Candidate) {
				return errors.New("invalid execution UI content")
			}
			seenTools[part.ToolCallID] = true
		default:
			return errors.New("invalid execution content type")
		}
	}
	if len(e.UIArtifacts) > 8 {
		return errors.New("too many UI artifacts")
	}
	seen := map[string]bool{}
	for _, artifact := range e.UIArtifacts {
		if e.State != StateCompleted || !idPattern.MatchString(artifact.ToolCallID) || seen[artifact.ToolCallID] || len(artifact.Candidate) == 0 || len(artifact.Candidate) > 64<<10 || !json.Valid(artifact.Candidate) {
			return errors.New("invalid UI artifact")
		}
		seen[artifact.ToolCallID] = true
	}

	if e.NoFutureAccept && (e.State != StateFailed || e.ErrorCode != "cancelled_before_accept" || e.LearningPending) {
		return errors.New("invalid cancellation proof")
	}
	if !idPattern.MatchString(e.ExecutionID) {
		return errors.New("managed Role Agent execution identity is invalid")
	}
	switch e.State {
	case StateWorking:
		return nil
	case StateInputRequired, StateCompleted:
		if strings.TrimSpace(e.Text) == "" && len(e.Content) == 0 {
			return errors.New("managed Role Agent terminal output is empty")
		}
		return nil
	case StateFailed:
		if strings.TrimSpace(e.ErrorCode) == "" {
			return errors.New("managed Role Agent failure code is empty")
		}
		return nil
	default:
		return errors.New("managed Role Agent execution state is invalid")
	}
}
