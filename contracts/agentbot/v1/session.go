// Package agentbotv1 defines the private Control Plane to personal-development-environment session transport.
// It carries session control and events; it is not a remote filesystem or shell API.
package agentbotv1

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
)

const RunPath = "/internal/v1/agent-sessions/run"
const PermissionPath = "/internal/v1/agent-sessions/permission"
const SidecarRunPath = "/internal/v1/agent-sessions/sidecar/run"
const EventType = "agent.acp"

type Model struct {
	Protocol   string `json:"protocol"`
	BaseURL    string `json:"baseUrl"`
	APIKey     string `json:"apiKey"`
	ModelID    string `json:"modelId"`
	ProviderID string `json:"providerId,omitempty"`
	// SubscriptionRevision selects the account authorized inside the personal
	// Sandbox. It is an opaque revision, with credentials held by the native CLI.
	SubscriptionRevision string `json:"subscriptionRevision,omitempty"`
	// Capabilities is frozen with the model identity so native sessions
	// can apply the selected catalog's context bound without re-resolving it.
	modelv1.Capabilities
	// Identity names the frozen upstream model lease independently of transient
	// bridge URLs and credentials. It contains no secret.
	Identity string `json:"identity,omitempty"`
}

// Equal 比较两个运行模型配置是否等价。
func (m Model) Equal(other Model) bool {
	return m.equalRouting(other) && m.equalCapabilities(other)
}

func (m Model) equalRouting(other Model) bool {
	return m.Protocol == other.Protocol &&
		m.BaseURL == other.BaseURL &&
		m.APIKey == other.APIKey &&
		m.ModelID == other.ModelID &&
		m.ProviderID == other.ProviderID &&
		m.SubscriptionRevision == other.SubscriptionRevision &&
		m.Identity == other.Identity
}

func (m Model) equalCapabilities(other Model) bool {
	return m.Capabilities.Equal(other.Capabilities)
}

// IsZero 报告运行模型是否为空。
func (m Model) IsZero() bool {
	return m.Equal(Model{})
}

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPServer exposes authorized platform capabilities, not filesystem tools.
// Headers are transient credentials and must not enter session metadata/events.
type MCPServer struct {
	CapabilityID   string   `json:"capabilityId,omitempty"`
	ReleaseVersion string   `json:"releaseVersion,omitempty"`
	CapabilityName string   `json:"capabilityName,omitempty"`
	ReadOnlyTools  []string `json:"readOnlyTools,omitempty"`
	// Type=stdio 在用户沙箱执行显式 argv；Env 只允许瞬态传输，不能写入事件或元数据。
	Type              string            `json:"type,omitempty"`
	Command           string            `json:"command,omitempty"`
	Args              []string          `json:"args,omitempty"`
	Env               map[string]string `json:"env,omitempty"`
	Name              string            `json:"name"`
	URL               string            `json:"url"`
	Headers           []HTTPHeader      `json:"headers,omitempty"`
	DefaultToolPolicy string            `json:"defaultToolPolicy,omitempty"`
	ToolPolicies      map[string]string `json:"toolPolicies,omitempty"`
}

// GitCredential is a transient user-authorized HTTPS Git credential. Token is
// transported only to the native Agent process and must never be persisted.
type GitCredential struct {
	ScopeURL   string `json:"scopeUrl"`
	Username   string `json:"username"`
	Token      string `json:"token"`
	Identity   string `json:"identity"`
	Provider   string `json:"provider,omitempty"`
	APIBaseURL string `json:"apiBaseUrl,omitempty"`
}

// LarkCLIConnection 是本轮官方 CLI 的临时代理连接。URL/Token 只用于运行时传输，
// 不携带飞书 UAT、RT 或 App Secret，也不得进入会话元数据与事件。
type LarkCLIConnection struct {
	ID               string   `json:"id"`
	Provider         string   `json:"provider"`
	AppID            string   `json:"appId"`
	ExternalSubject  string   `json:"externalSubject"`
	ExternalTenantID string   `json:"externalTenantId"`
	URL              string   `json:"url"`
	Token            string   `json:"token"`
	GrantedScopes    []string `json:"grantedScopes"`
}

// ValidateLarkCLIConnections 拒绝不完整或重复的本轮代理配置；调用者不能从模型输入构造它。
func ValidateLarkCLIConnections(connections []LarkCLIConnection) error {
	if len(connections) > 16 {
		return errors.New("too many Lark CLI connections")
	}
	seen := make(map[string]bool, len(connections))
	for _, connection := range connections {
		if seen[connection.ID] || !validLarkCLIConnection(connection) {
			return errors.New("invalid Lark CLI connection")
		}
		seen[connection.ID] = true
		if !validLarkCLIScopes(connection.GrantedScopes) {
			return errors.New("invalid Lark CLI connection scopes")
		}
	}
	return nil
}

func validLarkCLIConnection(connection LarkCLIConnection) bool {
	return validLarkCLIIdentity(connection) && validLarkCLITransport(connection) && validLarkCLILengths(connection)
}

func validLarkCLIIdentity(connection LarkCLIConnection) bool {
	return connection.ID != "" && (connection.Provider == "lark" || connection.Provider == "feishu") &&
		connection.AppID != "" && connection.ExternalSubject != "" && connection.ExternalTenantID != ""
}

func validLarkCLITransport(connection LarkCLIConnection) bool {
	u, err := url.Parse(connection.URL)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil &&
		u.RawQuery == "" && u.Fragment == "" && strings.TrimSpace(connection.Token) != ""
}

func validLarkCLILengths(connection LarkCLIConnection) bool {
	return len(connection.GrantedScopes) > 0 && len(connection.GrantedScopes) <= 256 && len(connection.ID) <= 256 &&
		len(connection.AppID) <= 512 && len(connection.ExternalSubject) <= 512 && len(connection.ExternalTenantID) <= 512 &&
		len(connection.URL) <= 2048 && len(connection.Token) <= 512
}

func validLarkCLIScopes(values []string) bool {
	seen := make(map[string]bool, len(values))
	for _, scope := range values {
		if scope == "" || len(scope) > 256 || strings.TrimSpace(scope) != scope || seen[scope] {
			return false
		}
		seen[scope] = true
	}
	return true
}

// LarkCLIConnectionSummary 仅输出可供 Agent 选择的公开标识，不包含代理租约或供应商凭据。
func LarkCLIConnectionSummary(connections []LarkCLIConnection) string {
	type summary struct {
		ID       string `json:"id"`
		Provider string `json:"provider"`
		Tenant   string `json:"tenant"`
	}
	rows := make([]summary, 0, len(connections))
	for _, connection := range connections {
		rows = append(rows, summary{connection.ID, connection.Provider, connection.ExternalTenantID})
	}
	encoded, _ := json.Marshal(rows)
	return string(encoded)
}

// RedactionValues returns transport representations that may be emitted by
// Git, HTTP clients, and credential helpers. Callers must redact every value.
func (credential GitCredential) RedactionValues() []string {
	pair := credential.Username + ":" + credential.Token
	encodedPair := base64.StdEncoding.EncodeToString([]byte(pair))
	values := []string{
		credential.Token,
		url.QueryEscape(credential.Token),
		url.PathEscape(credential.Token),
		pair,
		url.QueryEscape(pair),
		url.PathEscape(pair),
		url.UserPassword(credential.Username, credential.Token).String(),
		encodedPair,
		"Basic " + encodedPair,
	}
	seen := make(map[string]struct{}, len(values))
	result := values[:0]
	for _, value := range values {
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

type RunRequest struct {
	// LocalCLI 仅供个人机器成员执行使用，平台 ACP 会话拒绝此分支。
	LocalCLI           *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	MemberID           string                               `json:"memberId,omitempty"`
	RuntimeGeneration  uint64                               `json:"runtimeGeneration"`
	WorkspaceID        string                               `json:"workspaceId"`
	ConversationID     string                               `json:"conversationId"`
	TurnID             string                               `json:"turnId"`
	RuntimeID          string                               `json:"runtimeId"`
	Model              Model                                `json:"model"`
	SmartApprovalModel *Model                               `json:"smartApprovalModel,omitempty"`
	Prompt             string                               `json:"prompt"`
	Context            string                               `json:"context,omitempty"`
	// ProjectCoordinator 由 Runner 在准入时从项目主会话绑定重新计算；
	// true 收紧本机执行/写工具，任务通过持久 Thread 派发，不能由客户端声明角色。
	ProjectCoordinator bool `json:"projectCoordinator,omitempty"`
	// ThreadExecution 由 Runner 从持久 Conversation.ThreadID 与原始 Thread.kind 重算；
	// 控制面直连仅透传 Runner 只读能力，不接受客户端自报角色。仅执行 Thread 的原生请求
	// 可在同一 Turn 内有界自检，不授予额外权限或跨进程恢复能力。
	ThreadExecution   bool `json:"threadExecution,omitempty"`
	MemberWaitEnabled bool `json:"memberWaitEnabled,omitempty"`
	// InitialContext contains bounded historical reference data for the first
	// native session only. It must never trigger replay of previous turns.
	InitialContext string `json:"initialContext,omitempty"`
	// ContextBoundary is the explicit user-authorized clear-context timestamp.
	// A newer boundary starts a fresh native context while preserving files.
	ContextBoundary string             `json:"contextBoundary,omitempty"`
	ActionMode      string             `json:"actionMode"`
	WorkMode        string             `json:"workMode,omitempty"`
	Thinking        *ThinkingSelection `json:"thinking,omitempty"`
	// TimeoutSeconds 为显式整轮期限（秒）；0 表示不设期限，SkyBot 默认使用 0，由人工停止。
	// 正数仅供明确需要限时的调用方使用；单次网络/工具超时与此期限独立。
	TimeoutSeconds     int                 `json:"timeoutSeconds"`
	MCPServers         []MCPServer         `json:"mcpServers,omitempty"`
	SessionTools       *SessionTools       `json:"sessionTools,omitempty"`
	GitCredentials     []GitCredential     `json:"gitCredentials,omitempty"`
	LarkCLI            []LarkCLIConnection `json:"larkCli,omitempty"`
	ApprovedToolGrants []ApprovedToolGrant `json:"approvedToolGrants,omitempty"`
	// ThreadPassResume 仅由 Runner 从持久 thread_pass_states 检查点重算注入；
	// 普通 accept/start 请求携带此字段将被拒绝，禁止客户端伪造检查点或跳过预算。
	ThreadPassResume *ThreadPassResume `json:"threadPassResume,omitempty"`
	// MemberResume 仅由 Runner 从持久 member_invocations 账本注入，用于在环境重启后
	// 恢复协作成员的既有原生会话上下文，普通请求不得自带该字段。
	MemberResume *MemberResume `json:"memberResume,omitzero"`
}

// MemberResume 描述受管协作成员执行在环境重启后恢复原生会话的参数。
type MemberResume struct {
	NativeSessionID string `json:"nativeSessionId,omitempty"`
}

// ThreadPassResume 描述受管 Project Execution Thread 在环境重启后从已完成 Pass 检查点恢复的执行参数。
type ThreadPassResume struct {
	StartPass           int    `json:"startPass"`
	MaxPasses           int    `json:"maxPasses"`
	NativeSessionID     string `json:"nativeSessionId"`
	AfterNativeSequence uint64 `json:"afterNativeSequence"`
}

// ApprovedToolGrant grants a single-use pre-approval bound to the exact tool
// and canonicalized input digest after an interrupted permission wait wakes.
type ApprovedToolGrant struct {
	RequestID          string `json:"requestId"`
	ConversationID     string `json:"conversationId"`
	ContinuationTurnID string `json:"continuationTurnId,omitempty"`
	ToolName           string `json:"toolName"`
	InputSHA256        string `json:"inputSha256"`
	OptionID           string `json:"optionId"`
}

type PermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type Permission struct {
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	Kind        string             `json:"kind,omitempty"`
	ToolCallID  string             `json:"toolCallId,omitempty"`
	ToolName    string             `json:"toolName,omitempty"`
	Input       string             `json:"input,omitempty"`
	Reason      string             `json:"reason,omitempty"`
	InputSHA256 string             `json:"inputSha256,omitempty"`
	Options     []PermissionOption `json:"options"`
}

// CanonicalPermissionInputSHA256 returns the SHA-256 hex digest of a permission
// input, canonicalizing JSON key ordering when the input parses as valid JSON.
func CanonicalPermissionInputSHA256(input string) string {
	trimmed := strings.TrimSpace(input)
	if trimmed != "" {
		var parsed any
		if json.Unmarshal([]byte(trimmed), &parsed) == nil {
			if canonical, err := json.Marshal(parsed); err == nil {
				sum := sha256.Sum256(canonical)
				return hex.EncodeToString(sum[:])
			}
		}
	}
	sum := sha256.Sum256([]byte(trimmed))
	return hex.EncodeToString(sum[:])
}

type WorkModeOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type SessionConfiguration struct {
	WorkModes       []WorkModeOption       `json:"workModes"`
	CurrentWorkMode string                 `json:"currentWorkMode"`
	Thinking        *ThinkingConfiguration `json:"thinking,omitempty"`
}

type SidecarMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// SidecarRunRequest starts one short-lived, read-only native ACP session. It is
// never persisted or resumed; History is the caller-owned temporary transcript.
type SidecarRunRequest struct {
	LocalCLI          *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	RuntimeGeneration uint64                               `json:"runtimeGeneration"`
	WorkspaceID       string                               `json:"workspaceId"`
	ConversationID    string                               `json:"conversationId"`
	RequestID         string                               `json:"requestId"`
	RuntimeID         string                               `json:"runtimeId"`
	Model             Model                                `json:"model"`
	History           []SidecarMessage                     `json:"history,omitempty"`
	Prompt            string                               `json:"prompt"`
	TimeoutSeconds    int                                  `json:"timeoutSeconds"`
}

type PermissionResponse struct {
	MemberID          string `json:"memberId,omitempty"`
	RuntimeGeneration uint64 `json:"runtimeGeneration"`
	WorkspaceID       string `json:"workspaceId"`
	ConversationID    string `json:"conversationId"`
	TurnID            string `json:"turnId"`
	RequestID         string `json:"requestId"`
	OptionID          string `json:"optionId"`
}

// Event is an ordered NDJSON frame, scoped to one Turn. Only sanitized event
// data may be retained; Model.APIKey and process environment must never appear.
type Event struct {
	InputID                   string                `json:"inputId,omitempty"`
	InputState                string                `json:"inputState,omitempty"`
	Sequence                  uint64                `json:"sequence"`
	Kind                      string                `json:"kind"` // session, configuration, usage, message, thought, tool, plan, permission, permission_resolved, native_pass, completed, failed
	NativeSessionID           string                `json:"nativeSessionId,omitempty"`
	Text                      string                `json:"text,omitempty"`
	ToolID                    string                `json:"toolId,omitempty"`
	MCP                       *MCPToolIdentity      `json:"mcp,omitempty"`
	Title                     string                `json:"title,omitempty"`
	Status                    string                `json:"status,omitempty"`
	Data                      json.RawMessage       `json:"data,omitempty"`
	Permission                *Permission           `json:"permission,omitempty"`
	Configuration             *SessionConfiguration `json:"configuration,omitempty"`
	ContextUsage              *ContextUsage         `json:"contextUsage,omitempty"`
	ErrorCode                 string                `json:"errorCode,omitempty"`
	InputTokens               int                   `json:"inputTokens,omitempty"`
	OutputTokens              int                   `json:"outputTokens,omitempty"`
	ReasoningTokens           int                   `json:"reasoningTokens,omitempty"`
	CacheReadTokens           int                   `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens          int                   `json:"cacheWriteTokens,omitempty"`
	UsageScope                string                `json:"usageScope,omitempty"`
	ReasoningIncludedInOutput bool                  `json:"reasoningIncludedInOutput,omitempty"`
	ReportedCostUSD           *float64              `json:"reportedCostUsd,omitempty"`
}
