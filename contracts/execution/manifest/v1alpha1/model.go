// Package v1alpha1 defines the single, platform-neutral execution manifest
// compiled by Control Plane and consumed by one Task-owned Agent Runner.
package v1alpha1

import modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"

const (
	APIVersion             = "execution.fusion.io/v1alpha1"
	Kind                   = "AgentExecutionManifest"
	ObservabilityModeFull  = "full"
	StageWorkspaceLayoutV1 = "fusion.stage-workspace/v1"
	DefaultCodeServerPort  = 13337
	DefaultTerminalPort    = 17681
)

type Manifest struct {
	APIVersion string   `yaml:"apiVersion" json:"apiVersion"`
	Kind       string   `yaml:"kind" json:"kind"`
	Metadata   Metadata `yaml:"metadata" json:"metadata"`
	Spec       Spec     `yaml:"spec" json:"spec"`
}

type Metadata struct {
	ID              string `yaml:"id" json:"id"`
	Revision        uint64 `yaml:"revision" json:"revision"`
	TaskID          string `yaml:"taskId" json:"taskId"`
	WorkspaceID     string `yaml:"workspaceId" json:"workspaceId"`
	ProjectID       string `yaml:"projectId,omitempty" json:"projectId,omitempty"`
	CreatedByUserID string `yaml:"createdByUserId" json:"createdByUserId"`
	OrganizationID  string `yaml:"organizationId,omitempty" json:"organizationId,omitempty"`
	GeneratedAt     string `yaml:"generatedAt" json:"generatedAt"`
}

type Spec struct {
	ExecutionCapabilities *ExecutionCapabilitySnapshot `yaml:"executionCapabilities,omitempty" json:"executionCapabilities,omitempty"`
	Platform              Platform                     `yaml:"platform" json:"platform"`
	Task                  Task                         `yaml:"task" json:"task"`
	Flow                  Flow                         `yaml:"flow" json:"flow"`
}

type Platform struct {
	Observability Observability `yaml:"observability" json:"observability"`
}

type Observability struct {
	Mode string `yaml:"mode" json:"mode"`
}

type Task struct {
	Title          string                  `yaml:"title" json:"title"`
	Workspace      string                  `yaml:"workspace" json:"workspace"`
	Sandbox        Sandbox                 `yaml:"sandbox" json:"sandbox"`
	Repository     Repository              `yaml:"repository" json:"repository"`
	Requirement    Requirement             `yaml:"requirement" json:"requirement"`
	PersonalMemory PersonalMemorySnapshot  `yaml:"personalMemory,omitempty" json:"personalMemory,omitempty"`
	ProjectMemory  ProjectMemorySnapshot   `yaml:"projectMemory,omitempty" json:"projectMemory,omitempty"`
	Inputs         map[string]LiteralValue `yaml:"inputs,omitempty" json:"inputs,omitempty"`
}

type PersonalMemorySnapshot struct {
	SnapshotID             string                `yaml:"snapshotId,omitempty" json:"snapshotId,omitempty"`
	SHA256                 string                `yaml:"sha256,omitempty" json:"sha256,omitempty"`
	RecallEventID          string                `yaml:"recallEventId,omitempty" json:"recallEventId,omitempty"`
	Paused                 bool                  `yaml:"paused" json:"paused"`
	WorkflowLearningPaused bool                  `yaml:"workflowLearningPaused" json:"workflowLearningPaused"`
	Summary                string                `yaml:"summary,omitempty" json:"summary,omitempty"`
	Profile                *PersonalAgentProfile `yaml:"profile,omitempty" json:"profile,omitempty"`
	Entries                []PersonalMemoryEntry `yaml:"entries,omitempty" json:"entries,omitempty"`
}

// ProjectMemorySnapshot 是 Control Plane 在启动前冻结的项目经验投影。
// Runner 不持有项目记忆服务凭据，也不会读取运行期的最新值。
type ProjectMemorySnapshot struct {
	SnapshotID  string               `yaml:"snapshotId,omitempty" json:"snapshotId,omitempty"`
	SHA256      string               `yaml:"sha256,omitempty" json:"sha256,omitempty"`
	UserID      string               `yaml:"userId,omitempty" json:"userId,omitempty"`
	WorkspaceID string               `yaml:"workspaceId,omitempty" json:"workspaceId,omitempty"`
	ProjectID   string               `yaml:"projectId,omitempty" json:"projectId,omitempty"`
	Entries     []ProjectMemoryEntry `yaml:"entries,omitempty" json:"entries,omitempty"`
}

type ProjectMemoryEntry struct {
	MemoryID  string `yaml:"memoryId" json:"memoryId"`
	Revision  uint64 `yaml:"revision" json:"revision"`
	Title     string `yaml:"title" json:"title"`
	Content   string `yaml:"content" json:"content"`
	SourceURI string `yaml:"sourceUri,omitempty" json:"sourceUri,omitempty"`
}

type PersonalAgentProfile struct {
	ProfileID            string   `yaml:"profileId" json:"profileId"`
	Revision             uint64   `yaml:"revision" json:"revision"`
	Name                 string   `yaml:"name" json:"name"`
	Role                 string   `yaml:"role" json:"role"`
	BehaviorInstructions string   `yaml:"behaviorInstructions" json:"behaviorInstructions"`
	LongTermGoals        []string `yaml:"longTermGoals,omitempty" json:"longTermGoals,omitempty"`
}

type PersonalMemoryEntry struct {
	MemoryID    string `yaml:"memoryId" json:"memoryId"`
	Revision    uint64 `yaml:"revision" json:"revision"`
	Layer       string `yaml:"layer,omitempty" json:"layer,omitempty"`
	Category    string `yaml:"category" json:"category"`
	Title       string `yaml:"title" json:"title"`
	Content     string `yaml:"content" json:"content"`
	SourceKind  string `yaml:"sourceKind" json:"sourceKind"`
	SourceLabel string `yaml:"sourceLabel" json:"sourceLabel"`
	Reason      string `yaml:"reason,omitempty" json:"reason,omitempty"`
}

type Sandbox struct {
	Services SandboxServices `yaml:"services" json:"services"`
}

type SandboxServices struct {
	CodeServer DeveloperService `yaml:"codeServer" json:"codeServer"`
	Terminal   TerminalService  `yaml:"terminal" json:"terminal"`
}

type DeveloperService struct {
	ListenAddress string `yaml:"listenAddress" json:"listenAddress"`
	Port          int    `yaml:"port" json:"port"`
	Workspace     string `yaml:"workspace" json:"workspace"`
}

type TerminalService struct {
	ListenAddress    string `yaml:"listenAddress" json:"listenAddress"`
	Port             int    `yaml:"port" json:"port"`
	Transport        string `yaml:"transport" json:"transport"`
	WorkingDirectory string `yaml:"workingDirectory" json:"workingDirectory"`
}

type Repository struct {
	RepositoryID   string         `yaml:"repositoryId" json:"repositoryId"`
	Provider       string         `yaml:"provider" json:"provider"`
	Owner          string         `yaml:"owner,omitempty" json:"owner,omitempty"`
	Name           string         `yaml:"name,omitempty" json:"name,omitempty"`
	CloneURL       string         `yaml:"cloneUrl" json:"cloneUrl"`
	WebURL         string         `yaml:"webUrl,omitempty" json:"webUrl,omitempty"`
	BaseBranch     string         `yaml:"baseBranch" json:"baseBranch"`
	DeliveryBranch string         `yaml:"deliveryBranch" json:"deliveryBranch"`
	CloneBasePath  string         `yaml:"cloneBasePath" json:"cloneBasePath"`
	Authentication Authentication `yaml:"authentication" json:"authentication"`
}

type Requirement struct {
	Title   string              `yaml:"title" json:"title"`
	Sources []RequirementSource `yaml:"sources,omitempty" json:"sources,omitempty"`
	// Snapshot is the immutable, content-addressed requirement evidence consumed
	// by Runner V1. Source connector credentials never enter this contract.
	Snapshot *RequirementSnapshot `yaml:"snapshot,omitempty" json:"snapshot,omitempty"`
}

type RequirementSnapshot struct {
	SnapshotID string                `yaml:"snapshotId" json:"snapshotId"`
	SHA256     string                `yaml:"sha256" json:"sha256"`
	Documents  []RequirementDocument `yaml:"documents" json:"documents"`
}

type RequirementDocument struct {
	ID, Role, Kind, Title, Source, URI, Version, MediaType, Path, SHA256 string
	Size                                                                 int64
}

type RequirementSource struct {
	ID             string          `yaml:"id" json:"id"`
	Kind           string          `yaml:"kind" json:"kind"`
	Title          string          `yaml:"title" json:"title"`
	Required       bool            `yaml:"required" json:"required"`
	URI            string          `yaml:"uri,omitempty" json:"uri,omitempty"`
	MediaType      string          `yaml:"mediaType,omitempty" json:"mediaType,omitempty"`
	Authentication *Authentication `yaml:"authentication,omitempty" json:"authentication,omitempty"`
	Connector      *Connector      `yaml:"connector,omitempty" json:"connector,omitempty"`
	Locator        map[string]any  `yaml:"locator,omitempty" json:"locator,omitempty"`
}

type Connector struct {
	Name           string            `yaml:"name" json:"name"`
	Version        string            `yaml:"version" json:"version"`
	Address        string            `yaml:"address" json:"address"`
	Authentication Authentication    `yaml:"authentication" json:"authentication"`
	Headers        map[string]Header `yaml:"headers,omitempty" json:"headers,omitempty"`
}

type Authentication struct {
	Type                         string `yaml:"type" json:"type"`
	TokenFromSystemEnv           string `yaml:"tokenFromSystemEnv,omitempty" json:"tokenFromSystemEnv,omitempty"`
	APIKeyFromSystemEnv          string `yaml:"apiKeyFromSystemEnv,omitempty" json:"apiKeyFromSystemEnv,omitempty"`
	RegionFromSystemEnv          string `yaml:"regionFromSystemEnv,omitempty" json:"regionFromSystemEnv,omitempty"`
	AccessKeyIDFromSystemEnv     string `yaml:"accessKeyIdFromSystemEnv,omitempty" json:"accessKeyIdFromSystemEnv,omitempty"`
	SecretAccessKeyFromSystemEnv string `yaml:"secretAccessKeyFromSystemEnv,omitempty" json:"secretAccessKeyFromSystemEnv,omitempty"`
	SessionTokenFromSystemEnv    string `yaml:"sessionTokenFromSystemEnv,omitempty" json:"sessionTokenFromSystemEnv,omitempty"`
}

type Header struct {
	Value              string `yaml:"value,omitempty" json:"value,omitempty"`
	ValueFromSystemEnv string `yaml:"valueFromSystemEnv,omitempty" json:"valueFromSystemEnv,omitempty"`
	ValueFromManifest  string `yaml:"valueFromManifest,omitempty" json:"valueFromManifest,omitempty"`
}

type LiteralValue struct {
	Type  string `yaml:"type" json:"type"`
	Value string `yaml:"value" json:"value"`
}

type Flow struct {
	Source    FlowSource               `yaml:"source" json:"source"`
	Policy    FlowPolicy               `yaml:"policy" json:"policy"`
	WorkNodes []Stage                  `yaml:"worknodes" json:"worknodes"`
	Outputs   map[string]OutputBinding `yaml:"outputs,omitempty" json:"outputs,omitempty"`
}

type FlowSource struct {
	Kind    string `yaml:"kind" json:"kind"`
	Name    string `yaml:"name" json:"name"`
	Version string `yaml:"version" json:"version"`
	Digest  string `yaml:"digest,omitempty" json:"digest,omitempty"`
}

type FlowPolicy struct {
	TaskBudget TaskBudget     `yaml:"taskBudget" json:"taskBudget"`
	Recovery   RecoveryPolicy `yaml:"recovery" json:"recovery"`
	Failure    FailurePolicy  `yaml:"failure" json:"failure"`
}

type TaskBudget struct {
	MaxWallTime string `yaml:"maxWallTime,omitempty" json:"maxWallTime,omitempty"`
	MaxTokens   int64  `yaml:"maxTokens,omitempty" json:"maxTokens,omitempty"`
	MaxCost     *Money `yaml:"maxCost,omitempty" json:"maxCost,omitempty"`
}

type RecoveryPolicy struct {
	MaxAttemptsPerStage      int `yaml:"maxAttemptsPerStage" json:"maxAttemptsPerStage"`
	MaxRetriesPerAttempt     int `yaml:"maxRetriesPerAttempt" json:"maxRetriesPerAttempt"`
	MaxReworksPerTarget      int `yaml:"maxReworksPerTarget" json:"maxReworksPerTarget"`
	MaxTotalReworks          int `yaml:"maxTotalReworks" json:"maxTotalReworks"`
	MaxGateRepairsPerAttempt int `yaml:"maxGateRepairsPerAttempt" json:"maxGateRepairsPerAttempt"`
}

type FailurePolicy struct {
	BlockDependentStages        bool `yaml:"blockDependentStages" json:"blockDependentStages"`
	ContinueIndependentBranches bool `yaml:"continueIndependentBranches" json:"continueIndependentBranches"`
}

type Stage struct {
	EmployeeID         string                  `yaml:"employeeId,omitempty" json:"employeeId,omitempty"`
	ID                 string                  `yaml:"id" json:"id"`
	DisplayName        string                  `yaml:"displayName" json:"displayName"`
	Source             *StageSource            `yaml:"source,omitempty" json:"source,omitempty"`
	DependsOn          []string                `yaml:"dependsOn,omitempty" json:"dependsOn,omitempty"`
	Workspace          string                  `yaml:"workspace" json:"workspace"`
	WorkspaceLayout    string                  `yaml:"workspaceLayout" json:"workspaceLayout"`
	Inputs             map[string]InputBinding `yaml:"inputs,omitempty" json:"inputs,omitempty"`
	Outputs            []StageOutput           `yaml:"outputs" json:"outputs"`
	Agent              Agent                   `yaml:"agent" json:"agent"`
	Prompt             string                  `yaml:"prompt" json:"prompt"`
	Skills             []VersionReference      `yaml:"skills,omitempty" json:"skills,omitempty"`
	MCPServers         []MCPServer             `yaml:"mcpServers,omitempty" json:"mcpServers,omitempty"`
	Subagents          []Subagent              `yaml:"subagents,omitempty" json:"subagents,omitempty"`
	AttemptBudget      AttemptBudget           `yaml:"attemptBudget" json:"attemptBudget"`
	Interaction        Interaction             `yaml:"interaction" json:"interaction"`
	CompletionApproval *CompletionApproval     `yaml:"completionApproval,omitempty" json:"completionApproval,omitempty"`
	UnitGate           *UnitGate               `yaml:"unitGate,omitempty" json:"unitGate,omitempty"`
	Environment        []EnvironmentVariable   `yaml:"environment,omitempty" json:"environment,omitempty"`
	Caches             []VersionReference      `yaml:"caches,omitempty" json:"caches,omitempty"`
	PromoteChanges     bool                    `yaml:"promoteChanges,omitempty" json:"promoteChanges,omitempty"`
}

type StageSource struct {
	StageTemplate VersionReference `yaml:"stageTemplate" json:"stageTemplate"`
}

type InputBinding struct {
	From string `yaml:"from" json:"from"`
}

type OutputBinding struct {
	From string `yaml:"from" json:"from"`
}

type StageOutput struct {
	Name         string `yaml:"name" json:"name"`
	Type         string `yaml:"type" json:"type"`
	MediaType    string `yaml:"mediaType,omitempty" json:"mediaType,omitempty"`
	Path         string `yaml:"path,omitempty" json:"path,omitempty"`
	SchemaRef    string `yaml:"schemaRef,omitempty" json:"schemaRef,omitempty"`
	SchemaDigest string `yaml:"schemaDigest,omitempty" json:"schemaDigest,omitempty"`
	GateKind     string `yaml:"gateKind,omitempty" json:"gateKind,omitempty"`
	Required     bool   `yaml:"required" json:"required"`
}

type Agent struct {
	Model   Model         `yaml:"model" json:"model"`
	Runtime AgentRuntime  `yaml:"runtime" json:"runtime"`
	Hooks   []RuntimeHook `yaml:"hooks,omitempty" json:"hooks,omitempty"`
}

type Model struct {
	Source                      string             `yaml:"source,omitempty" json:"source,omitempty"`
	LocalCLI                    *LocalCLISelection `yaml:"localCli,omitempty" json:"localCli,omitempty"`
	Provider                    string             `yaml:"provider" json:"provider"`
	Name                        string             `yaml:"name" json:"name"`
	Profile                     string             `yaml:"profile,omitempty" json:"profile,omitempty"`
	Protocol                    string             `yaml:"protocol,omitempty" json:"protocol,omitempty"`
	modelv1.RuntimeCapabilities `yaml:",inline"`
	Gateway                     ModelGateway `yaml:"gateway,omitempty" json:"gateway,omitzero"`
	Reasoning                   *Reasoning   `yaml:"reasoning,omitempty" json:"reasoning,omitempty"`
}

type ModelGateway struct {
	ID                  string `yaml:"id" json:"id"`
	Revision            uint64 `yaml:"revision" json:"revision"`
	CredentialRevision  uint64 `yaml:"credentialRevision" json:"credentialRevision"`
	Address             string `yaml:"address" json:"address"`
	APIKeyFromSystemEnv string `yaml:"apiKeyFromSystemEnv" json:"apiKeyFromSystemEnv"`
	PricingDigest       string `yaml:"pricingDigest,omitempty" json:"pricingDigest,omitempty"`
}

type Reasoning struct {
	Effort string `yaml:"effort" json:"effort"`
}

type AgentRuntime struct {
	Name       string            `yaml:"name" json:"name"`
	Version    string            `yaml:"version" json:"version"`
	Profile    VersionReference  `yaml:"profile" json:"profile"`
	Adapter    VersionReference  `yaml:"adapter" json:"adapter"`
	Resolution RuntimeResolution `yaml:"resolution" json:"resolution"`
	Settings   RuntimeSettings   `yaml:"settings" json:"settings"`
}

type RuntimeResolution struct {
	ResolvedBy      string `yaml:"resolvedBy" json:"resolvedBy"`
	Mapping         string `yaml:"mapping" json:"mapping"`
	MappingRevision string `yaml:"mappingRevision" json:"mappingRevision"`
	ModelKey        string `yaml:"modelKey" json:"modelKey"`
}

type RuntimeSettings struct {
	SessionMode      string `yaml:"sessionMode" json:"sessionMode"`
	SubagentsEnabled bool   `yaml:"subagentsEnabled" json:"subagentsEnabled"`
}

type RuntimeHook struct {
	// Name and Version identify a platform-published handler. Runtime Hooks do
	// not execute caller-provided commands, URLs, or scripts.
	Name                 string             `yaml:"name" json:"name"`
	Version              string             `yaml:"version" json:"version"`
	Phase                string             `yaml:"phase" json:"phase"`
	Order                int                `yaml:"order,omitempty" json:"order,omitempty"`
	Enabled              bool               `yaml:"enabled" json:"enabled"`
	FailurePolicy        string             `yaml:"failurePolicy" json:"failurePolicy"`
	Timeout              string             `yaml:"timeout" json:"timeout"`
	RequiredCapabilities []VersionReference `yaml:"requiredCapabilities,omitempty" json:"requiredCapabilities,omitempty"`
	Config               RuntimeHookConfig  `yaml:"config,omitempty" json:"config,omitempty"`
}

// RuntimeHookConfig is deliberately small and typed. Handler-specific
// unstructured configuration would turn a frozen Manifest into an arbitrary
// runtime extension channel.
type RuntimeHookConfig struct {
	ReportMissing bool `yaml:"reportMissing,omitempty" json:"reportMissing,omitempty"`
}

type VersionReference struct {
	Name    string `yaml:"name" json:"name"`
	Version string `yaml:"version" json:"version"`
}

type MCPServer struct {
	// Stdio 只冻结命令和环境键；个人环境值由运行配置注入。
	Command        string            `yaml:"command,omitempty" json:"command,omitempty"`
	Args           []string          `yaml:"args,omitempty" json:"args,omitempty"`
	EnvKeys        []string          `yaml:"envKeys,omitempty" json:"envKeys,omitempty"`
	Name           string            `yaml:"name" json:"name"`
	Version        string            `yaml:"version,omitempty" json:"version,omitempty"`
	Transport      string            `yaml:"transport" json:"transport"`
	Address        string            `yaml:"address" json:"address"`
	Authentication Authentication    `yaml:"authentication" json:"authentication"`
	Headers        map[string]Header `yaml:"headers,omitempty" json:"headers,omitempty"`
}

type Subagent struct {
	Name        string             `yaml:"name" json:"name"`
	Description string             `yaml:"description,omitempty" json:"description,omitempty"`
	Model       Inheritance        `yaml:"model" json:"model"`
	Runtime     Inheritance        `yaml:"runtime" json:"runtime"`
	Prompt      string             `yaml:"prompt" json:"prompt"`
	Skills      []VersionReference `yaml:"skills,omitempty" json:"skills,omitempty"`
	MCPServers  []string           `yaml:"mcpServers,omitempty" json:"mcpServers,omitempty"`
}

type Inheritance struct {
	InheritFrom string `yaml:"inheritFrom" json:"inheritFrom"`
}

type AttemptBudget struct {
	// Timeout 为空表示不限单次执行时长；用户显式填写 PT30M 等正时长才启用计时。
	Timeout   string `yaml:"timeout" json:"timeout"`
	MaxTurns  int    `yaml:"maxTurns,omitempty" json:"maxTurns,omitempty"`
	MaxTokens int64  `yaml:"maxTokens,omitempty" json:"maxTokens,omitempty"`
	MaxCost   *Money `yaml:"maxCost,omitempty" json:"maxCost,omitempty"`
}

type Money struct {
	Amount   string `yaml:"amount" json:"amount"`
	Currency string `yaml:"currency" json:"currency"`
}

type Interaction struct {
	Questions InteractionPolicy `yaml:"questions" json:"questions"`
	Approval  InteractionPolicy `yaml:"approval" json:"approval"`
}

type InteractionPolicy struct {
	Enabled   bool   `yaml:"enabled" json:"enabled"`
	Timeout   string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
	OnTimeout string `yaml:"onTimeout,omitempty" json:"onTimeout,omitempty"`
}

// CompletionApproval freezes a deterministic human gate after a Stage has
// produced and frozen the named Artifact. Presence means the gate is required.
type CompletionApproval struct {
	Artifact  string `yaml:"artifact" json:"artifact"`
	Timeout   string `yaml:"timeout" json:"timeout"`
	OnTimeout string `yaml:"onTimeout" json:"onTimeout"`
}

type UnitGate struct {
	Shell   string `yaml:"shell" json:"shell"`
	Command string `yaml:"command" json:"command"`
	Timeout string `yaml:"timeout,omitempty" json:"timeout,omitempty"`
}

type EnvironmentVariable struct {
	Name               string `yaml:"name" json:"name"`
	Value              string `yaml:"value,omitempty" json:"value,omitempty"`
	ValueFromSystemEnv string `yaml:"valueFromSystemEnv,omitempty" json:"valueFromSystemEnv,omitempty"`
}
