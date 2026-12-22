// Package automation 定义 Fusion Agents 与 Runner 的自动化执行语义合同。
// 不依赖 Workflow TaskSpec 或会话应用层；共同 Run/Attempt 状态使用 execution/run。
package automation

import (
	agentbot "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	executionrun "github.com/SkyMythos-ai/fusion-harness/contracts/execution/run/v1"
	observation "github.com/SkyMythos-ai/fusion-harness/contracts/observability/v1"
	"time"
)

const (
	Version               = "automation.fusion.io/v1alpha1"
	ManagedAgentVersion   = "automation.fusion.io/v2alpha1"
	ManagedAgentAuthoring = 2
)

type Field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Source   string `json:"source,omitempty"`
}
type EnvironmentVariable struct {
	Name  string `json:"name"`
	Value string `json:"value,omitempty"`
	// ValueFromSystemEnv reads the Runner process environment; ValueFromEnvironment
	// reads one platform value of the Run's Environment. Exactly one of Value,
	// ValueFromSystemEnv and ValueFromEnvironment may be set.
	ValueFromSystemEnv   string `json:"valueFromSystemEnv,omitempty"`
	ValueFromEnvironment string `json:"valueFromEnvironment,omitempty"`
}
type ManagedAgentReference struct {
	AgentID string `json:"agentId"`
	Version uint64 `json:"version"`
}

type Node struct {
	ManagedImageTemplateID string                 `json:"managedImageTemplateId,omitempty"`
	ManagedProtocol        string                 `json:"managedProtocol,omitempty"`
	ManagedAgentRef        *ManagedAgentReference `json:"managedAgentRef,omitempty"`
	ExecutionDigest        string                 `json:"executionDigest,omitempty"`
	ManagedImageDigest     string                 `json:"managedImageDigest,omitempty"`

	// 平台补齐通知协议时，隐式文件输出仍不要求配置产物存储。
	implicitFiles bool
	RolePrompt    string          `json:"rolePrompt,omitempty"`
	AgentRef      *AgentReference `json:"agentRef,omitempty"`
	Task          string          `json:"task,omitempty"`
	// RuntimeOverride 是步骤作者选择；空值按模型自动匹配，RuntimeID 只保存执行解析结果。
	RuntimeOverride   string       `json:"runtimeOverride,omitempty"`
	RuntimeID         string       `json:"agentRuntime,omitempty"`
	AgentCapabilities []Capability `json:"agentCapabilities,omitempty"`
	// LarkConnectionID 明确选择执行主体本人的连接，不携带授权凭据。
	LarkConnectionID string `json:"larkConnectionId,omitempty"`

	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Prompt  string  `json:"prompt"`
	Inputs  []Field `json:"inputs"`
	Outputs []Field `json:"outputs"`
	// Capabilities 是步骤从所在环境清单中选择的能力，格式见 CapabilityRef。
	Capabilities []string `json:"capabilities,omitempty"`
	// MCPAllowedTools 为节点选用的 MCP 能力裁剪允许调用的 Tool 白名单；未配置键时允许全部工具，[] 表示禁止全部。
	MCPAllowedTools map[string][]string          `json:"mcpAllowedTools,omitempty"`
	MCPToolPolicies map[string]map[string]string `json:"mcpToolPolicies,omitempty"`
	Model           string                       `json:"model"`
	ModelMode       string                       `json:"modelMode"`
	FallbackModel   string                       `json:"fallbackModel,omitempty"`
	Timeout         string                       `json:"timeout"`
	Retries         string                       `json:"retries"`
	Environment     []EnvironmentVariable        `json:"environment,omitempty"`
	// EnvironmentID 覆盖 Definition 的默认环境；空值沿用默认环境。
	EnvironmentID string `json:"environmentId,omitempty"`
	// Approval 仅为历史冻结版本保留，执行时忽略。
	Approval *Approval `json:"approval,omitempty"`
}

// Approval 保留历史冻结版本的序列化格式。
type Approval struct {
	// When 目前只能是 start。
	When string `json:"when"`
	// Approvers 是审批人的用户 id；为空时由 Run 创建者和工作区管理员审批。
	Approvers []string `json:"approvers,omitempty"`
}
type Edge struct {
	Source string `json:"source"`
	Target string `json:"target"`
}
type Graph struct {
	WorkNodes []Node `json:"workNodes"`
	Edges     []Edge `json:"edges"`
}

// StateBinding 把最近一次成功正式 Run 的节点输出带到本次 Run 的任务参数。
type StateBinding struct {
	From  string `json:"from"`
	Input string `json:"input"`
}

// Policy 是整个 Automation 的运行策略。零值表示不限制。
type Policy struct {
	// MaxConcurrentRuns 为同一流程同时执行的 Run 上限；0 继承 Workspace，并受平台上限约束。
	MaxConcurrentRuns int `json:"maxConcurrentRuns,omitempty"`
	// TimeoutMinutes 是一次 Run 的总时限，单位分钟；0 表示不限。
	TimeoutMinutes int `json:"timeoutMinutes,omitempty"`
	// MaxWaitMinutes 是 Run 在等待外部事件时的独立挂起有效期，单位分钟；0 默认 7 天。
	MaxWaitMinutes int `json:"maxWaitMinutes,omitempty"`
	// BudgetUSD 是一次 Run 的费用上限，单位美元，与 llmcost 一致；0 表示不限。
	BudgetUSD float64 `json:"budgetUsd,omitempty"`
	// WhenBusy 约束定时、Webhook 和 API 触发：queue 排队，skip 跳过；空值取平台默认。
	WhenBusy string `json:"whenBusy,omitempty"`
}
type Definition struct {
	AuthoringVersion int `json:"authoringVersion,omitempty"`

	// NotifyOnProgressOnly 由平台为最终步骤提供通知判断，不改变作者的任务和输出。
	NotifyOnProgressOnly bool           `json:"notifyOnProgressOnly,omitempty"`
	Repositories         []Repository   `json:"repositories,omitempty"`
	RunAs                string         `json:"runAs"`
	Notifications        []Notification `json:"notifications,omitempty"`
	ID                   string         `json:"id"`
	WorkspaceID          string         `json:"workspaceId"`
	Name                 string         `json:"name"`
	Description          string         `json:"description"`
	Revision             uint64         `json:"revision"`
	ExecutionClass       string         `json:"executionClass"`
	Activation           string         `json:"activation"`
	Graph                Graph          `json:"workGraph"`
	// EnvironmentID 是默认运行环境；空值表示发起 Run 时必须显式选择。
	EnvironmentID string  `json:"environmentId,omitempty"`
	Policy        *Policy `json:"policy,omitempty"`
	// Trigger 是触发方式；nil 表示手动。
	Trigger *Trigger `json:"trigger,omitempty"`
	// DeliverTo 是结果去向；nil 表示不主动投递。
	DeliverTo *DeliverTarget `json:"deliverTo,omitempty"`
	// State 是跨 Run 状态绑定；nil 表示各 Run 相互独立。
	State     *StateBinding `json:"state,omitempty"`
	UpdatedAt time.Time     `json:"updatedAt"`
	CreatedBy string        `json:"createdBy,omitempty"`
	UpdatedBy string        `json:"updatedBy"`
}
type Capability struct {
	Kind   string `json:"kind"`
	Ref    string `json:"ref"`
	SHA256 string `json:"sha256"`
	// Name 是 Marketplace 资产名称，派发时作为 Skill 目录名和 MCP 服务名。
	// 引入 Marketplace 引用前的 revision 没有这个字段，摘要因此不变。
	Name string `json:"name,omitempty"`
}
type Revision struct {
	AuthorDefinition *Definition `json:"authorDefinition,omitempty"`

	Schema       string       `json:"schema"`
	Definition   Definition   `json:"definition"`
	Capabilities []Capability `json:"capabilities"`
	Digest       string       `json:"digest"`
	PublishedAt  time.Time    `json:"publishedAt"`
}
type NodeResult struct {
	ManagedAgentRef *ManagedAgentReference `json:"managedAgentRef,omitempty"`
	ExecutionDigest string                 `json:"executionDigest,omitempty"`

	AttemptID  string                 `json:"attemptId,omitempty"`
	Generation uint64                 `json:"generation,omitempty"`
	Attempts   []executionrun.Attempt `json:"attempts,omitempty"`
	ID         string                 `json:"id"`
	Status     string                 `json:"status"`
	Attempt    int                    `json:"attempt"`
	Model      string                 `json:"model,omitempty"`
	Output     map[string]any         `json:"output,omitempty"`
	Error      string                 `json:"error,omitempty"`
	StartedAt  time.Time              `json:"startedAt,omitempty"`
	FinishedAt time.Time              `json:"finishedAt,omitempty"`
	Usage      *Usage                 `json:"usage,omitempty"`
	Wait       *ExternalWait          `json:"wait,omitempty"`
}

// EnvironmentCapability is one Skill or MCP release pinned by the Environment,
// frozen onto the Run exactly as the Environment listed it at admission.
type EnvironmentCapability struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Ref         string `json:"ref"`
	Digest      string `json:"digest"`
	WorkspaceID string `json:"workspaceId,omitempty"`
}

// RunEnvironment is the Environment snapshot frozen at Run admission. It holds
// no value: secrets are rendered again when the Run is dispatched.
type RunEnvironment struct {
	EnvironmentID string                  `json:"environmentId"`
	Revision      uint64                  `json:"revision"`
	Capabilities  []EnvironmentCapability `json:"capabilities"`
}

type HTTPHeader struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// MCPEndpoint is one Environment MCP capability rendered for a single Run.
// URL and Headers are transient credentials: they travel to the Runner in the
// execute request and are never persisted in a Run or a Revision.
type MCPEndpoint struct {
	Ref     string       `json:"ref"`
	Name    string       `json:"name"`
	URL     string       `json:"url"`
	Headers []HTTPHeader `json:"headers,omitempty"`
}

// VaultSecretBinding 描述一条由控制面 Vault 托管并受 allowed_hosts 约束的环境变量绑定，绝不含明文。
type VaultSecretBinding struct {
	EnvName      string   `json:"envName"`
	EntryID      string   `json:"entryId"`
	OrgID        string   `json:"orgId,omitempty"`
	WorkspaceID  string   `json:"workspaceId,omitempty"`
	OwnerID      string   `json:"ownerId,omitempty"`
	Purpose      string   `json:"purpose,omitempty"`
	AllowedHosts []string `json:"allowedHosts,omitempty"`
}

// NodeMaterialization is the per-WorkNode result of merging the Run
// Environment into one node: the effective capability reference lists, the
// digests and endpoints of the inherited capabilities, and the values resolved
// for valueFromEnvironment. The Control Plane computes it at dispatch; the
// Runner never reads an Environment itself.
type NodeMaterialization struct {
	Memory []FlowMemoryEntry `json:"memory,omitempty"`
	// GitCredentials 按 RunAs 当前个人授权派发，不进入 Run、revision 或 journal。
	GitCredentials []agentbot.GitCredential `json:"gitCredentials,omitempty"`
	NodeID         string                   `json:"nodeId"`
	MCPEndpoints   []MCPEndpoint            `json:"mcpEndpoints,omitempty"`
	Values         map[string]string        `json:"values,omitempty"`
	// VaultSecrets 仅传递受管密钥的 Vault 引用与白名单域名，执行层按沙箱签发 fph_ 占位符注入。
	VaultSecrets []VaultSecretBinding `json:"vaultSecrets,omitempty"`
	// Packages 是这个节点要下载安装的 Skill 和 CLI 包。
	Packages []CapabilityPackage `json:"packages,omitempty"`
	// LarkCLI 仅携带本次派发的代理短租约，不进入 Run 或 journal。
	LarkCLI []agentbot.LarkCLIConnection `json:"larkCli,omitempty"`
}

type Run struct {
	// Memory freezes the reviewed entries available to this Run before its first dispatch.
	Memory              *FlowMemorySnapshot    `json:"memory,omitempty"`
	ResourceResolutions []ResourceResolution   `json:"resourceResolutions,omitempty"`
	Targets             []WorkTarget           `json:"targets,omitempty"`
	Resources           []string               `json:"resources,omitempty"`
	Origin              *MessageOrigin         `json:"origin,omitempty"`
	Usage               *Usage                 `json:"usage,omitempty"`
	Observations        []observation.Fact     `json:"observations,omitempty"`
	TraceVersion        int                    `json:"traceVersion,omitempty"`
	RunAs               string                 `json:"runAs"`
	Notifications       []NotificationSnapshot `json:"notifications,omitempty"`
	ExecutionGeneration uint64                 `json:"executionGeneration,omitempty"`
	RuntimeGeneration   uint64                 `json:"runtimeGeneration,omitempty"`
	WriterEpoch         uint64                 `json:"writerEpoch,omitempty"`
	Sequence            uint64                 `json:"sequence,omitempty"`
	Recovery            executionrun.Recovery  `json:"recovery"`
	EventID             string                 `json:"eventId,omitempty"`
	CorrelationID       string                 `json:"correlationId,omitempty"`
	EventDepth          int                    `json:"eventDepth,omitempty"`
	// Trigger 冻结准入该 Run 的事件身份；引入快照前创建的历史 Run 不带此字段。
	Trigger      *RunTrigger `json:"trigger,omitempty"`
	ID           string      `json:"id"`
	WorkspaceID  string      `json:"workspaceId"`
	DefinitionID string      `json:"definitionId"`
	// DefinitionName is the flow name frozen at admission. It exists so a
	// terminal Run event can name the flow to a human without the consumer
	// reading the definition table.
	DefinitionName string         `json:"definitionName,omitempty"`
	Revision       uint64         `json:"revision"`
	Digest         string         `json:"digest"`
	Status         string         `json:"status"`
	Inputs         map[string]any `json:"inputs"`
	// UserMessage 是 IM 命令正文；在模板渲染后追加，不改写发布的 Prompt。
	UserMessage string       `json:"userMessage,omitempty"`
	Nodes       []NodeResult `json:"nodes"`
	CreatedBy   string       `json:"createdBy"`
	CreatedAt   time.Time    `json:"createdAt"`
	UpdatedAt   time.Time    `json:"updatedAt"`
	Failure     string       `json:"failure,omitempty"`
	// DeliverTo 在准入时从 revision 冻结，规则与 DefinitionName 相同。
	DeliverTo *DeliverTarget `json:"deliverTo,omitempty"`
	// Environment is frozen at admission: the Environment snapshot every node
	// was admitted against. Runs admitted for the retired Agent Cowork
	// assistant also stored agentCoworkId and causation; decoding ignores them.
	Environment *RunEnvironment `json:"environment,omitempty"`
	// Environments 按环境 ID 冻结节点实际用到的环境快照；Environment 仍存默认环境。
	Environments map[string]RunEnvironment `json:"environments,omitempty"`
	// Trial 表示试运行：不触发外部副作用的订阅与通知。
	Trial bool `json:"trial,omitempty"`
	// State 记录跨 Run 状态在本次准入时的加载结果。
	State *RunState `json:"state,omitempty"`
	// ActiveMillis 是不含 waiting 时间的累计执行毫秒数。
	ActiveMillis int64 `json:"activeMillis,omitempty"`
	// SuspendedAt 与 WaitExpiresAt 记录 Run 进入外部长等待挂起的墙钟边界与 7 天默认过期时间。
	SuspendedAt   *time.Time `json:"suspendedAt,omitempty"`
	WaitExpiresAt *time.Time `json:"waitExpiresAt,omitempty"`
	// WaitRevision 在每次进入受外部等待挂起时单调递增，用于恢复/唤醒时的严格 CAS 屏障。
	WaitRevision uint64 `json:"waitRevision,omitempty"`
	// Models 是准入时按流程所在工作区冻结的模型绑定，不含端点和密钥。
	// 派发和恢复都按其中的 CredentialSource 与 CredentialRevision 解析同一版本的凭据。
	// 引入凭据下发前创建的 Run 没有这个字段，控制面在下一次派发时补齐。
	Models []ModelBinding `json:"models,omitempty"`
}

type FlowMemorySnapshot struct {
	Entries []FlowMemoryEntry `json:"entries"`
}

type FlowMemoryEntry struct {
	ID          string `json:"id"`
	Revision    uint64 `json:"revision"`
	Content     string `json:"content"`
	NodeID      string `json:"nodeId"`
	SourceRunID string `json:"sourceRunId"`
}

type RunState struct {
	FromRunID string `json:"fromRunId,omitempty"`
	Status    string `json:"status"`
}

// RunTrigger 标识准入 Run 的持久化事件。
// 只有 Console RequestRun 产生的事件是 manual；订阅和入口事件均为 event，
// 调用方不得从任意事件数据推断触发方式。
type RunTrigger struct {
	Kind    string `json:"kind"`
	EventID string `json:"eventId"`
	Source  string `json:"source"`
	Type    string `json:"type"`
}

type ExecuteRequest struct {
	Targets            []WorkTarget          `json:"targets,omitempty"`
	Authorization      *AttemptAuthorization `json:"authorization,omitempty"`
	ExpectedGeneration uint64                `json:"expectedGeneration,omitempty"`
	CommandID          string                `json:"commandId,omitempty"`
	RunID              string                `json:"runId"`
	RunAs              string                `json:"runAs,omitempty"`
	Revision           Revision              `json:"revision"`
	Inputs             map[string]any        `json:"inputs"`
	UserMessage        string                `json:"userMessage,omitempty"`
	// Environment repeats the Run's frozen snapshot; Nodes carries the merged
	// capabilities, rendered MCP endpoints and resolved Environment values.
	Environment *RunEnvironment `json:"environment,omitempty"`
	// Environments 是 Run 冻结的各环境快照，节点按自己的环境 ID 取用。
	Environments map[string]RunEnvironment `json:"environments,omitempty"`
	// Approved 仅为历史请求保留，执行时忽略。
	Approved []string              `json:"approved,omitempty"`
	Nodes    []NodeMaterialization `json:"nodes,omitempty"`
	// Downloads 是 Packages 的下载凭据；没有包要下载时为空。
	Downloads *CapabilityDownloads `json:"downloads,omitempty"`
	// Models 是控制面按 Run.Models 解析的模型凭据，每个 DefinitionModels 的模型一项。
	// 它和 Downloads 一样是临时凭据：不进入请求摘要，Worker 不写入 journal、日志或磁盘。
	// Worker 没有自己的模型配置，所以定义用到的每个模型都必须有一项。
	Models []ModelCredential `json:"models,omitempty"`
	// WaitResolutions 为恢复执行时的外部长等待节点注入已校验的唤醒决定/产物。
	WaitResolutions []ExternalWaitResolution `json:"waitResolutions,omitempty"`
}

// WorkspaceID 返回请求所属的工作区。
func (r ExecuteRequest) WorkspaceID() string { return r.Revision.Definition.WorkspaceID }
