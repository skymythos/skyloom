package dagrun

import (
	"encoding/json"
	"maps"
	"slices"
	"time"

	agentbotv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentbot/v1"
	executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"
	modelv1 "github.com/SkyMythos-ai/fusion-harness/contracts/model/v1"
	llmcost "github.com/SkyMythos-ai/fusion-harness/libraries/platform/llmpricing"
)

// ModelSelection is the non-secret model snapshot frozen when a Task starts.
// Gateway configuration may change later without changing an in-flight Task.
type ModelSelection struct {
	Composer           *agentbotv1.ComposerSelection        `json:"composer,omitempty"`
	Source             string                               `json:"source,omitempty"`
	LocalCLI           *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	GatewayID          string                               `json:"gatewayId"`
	GatewayRevision    uint64                               `json:"gatewayRevision"`
	CredentialRevision uint64                               `json:"credentialRevision"`
	Profile            string                               `json:"profile"`
	ProviderID         string                               `json:"providerId"`
	ModelID            string                               `json:"modelId"`
	Protocol           string                               `json:"protocol"`
	modelv1.RuntimeCapabilities
	Pricing llmcost.Snapshot `json:"pricing"`
}

// Equal 比较两个模型选择快照是否等价。
func (selection ModelSelection) Equal(other ModelSelection) bool {
	return selection.equalIdentity(other) && selection.equalCapabilities(other) && selection.Pricing == other.Pricing
}

func (selection ModelSelection) equalIdentity(other ModelSelection) bool {
	return selection.Composer == other.Composer &&
		selection.Source == other.Source &&
		selection.LocalCLI == other.LocalCLI &&
		selection.GatewayID == other.GatewayID &&
		selection.GatewayRevision == other.GatewayRevision &&
		selection.CredentialRevision == other.CredentialRevision &&
		selection.Profile == other.Profile &&
		selection.ProviderID == other.ProviderID &&
		selection.ModelID == other.ModelID
}

func (selection ModelSelection) equalCapabilities(other ModelSelection) bool {
	return selection.Protocol == other.Protocol &&
		selection.RuntimeCapabilities.Equal(other.RuntimeCapabilities)
}

// Clone 隔离本机 CLI 冻结身份，防止 Flow、Snapshot 或执行回调互相修改。
func (selection ModelSelection) Clone() ModelSelection {
	selection.InputModalities = slices.Clone(selection.InputModalities)
	if selection.Composer != nil {
		raw, _ := json.Marshal(selection.Composer)
		var copy agentbotv1.ComposerSelection
		_ = json.Unmarshal(raw, &copy)
		selection.Composer = &copy
	}
	if selection.LocalCLI != nil {
		local := *selection.LocalCLI
		selection.LocalCLI = &local
	}
	return selection
}

// GitSelection is the non-secret repository authorization snapshot frozen
// when a Task starts.
type GitSelection struct {
	ConnectorID         string `json:"connectorId"`
	ConnectorRevision   uint64 `json:"connectorRevision"`
	CredentialRevision  uint64 `json:"credentialRevision"`
	Provider            string `json:"provider"`
	RepositoryAuthority string `json:"repositoryAuthority"`
	BaseRevision        string `json:"baseRevision"`
}

// RuntimeSelection is the non-secret Sandbox Runtime Profile frozen when a
// Task starts. Later Settings revisions affect only newly created Tasks.
type RuntimeSelection struct {
	Revision            uint64 `json:"revision"`
	RunnerImage         string `json:"runnerImage"`
	CPURequestMillis    int    `json:"cpuRequestMillis"`
	MemoryRequestMiB    int    `json:"memoryRequestMiB"`
	CPULimitMillis      int    `json:"cpuLimitMillis"`
	MemoryLimitMiB      int    `json:"memoryLimitMiB"`
	MaxRetentionSeconds int64  `json:"maxRetentionSeconds"`
}

type TaskDocument struct {
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	Source  string `json:"source"`
	URI     string `json:"uri,omitempty"`
	Version string `json:"version"`
	Content string `json:"content,omitempty"`
}

type WorkItem struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
	Title    string `json:"title"`
	URI      string `json:"uri"`
	Status   string `json:"status"`
}

type TaskContext struct {
	Objective             string                 `json:"objective"`
	FlowInputs            map[string]string      `json:"flowInputs"`
	Revision              int                    `json:"revision"`
	FrozenAt              time.Time              `json:"frozenAt"`
	RequirementSnapshotID string                 `json:"requirementSnapshotId,omitempty"`
	RequirementSHA256     string                 `json:"requirementSha256,omitempty"`
	RequirementPath       string                 `json:"requirementPath,omitempty"`
	WorkspaceInputsPath   string                 `json:"workspaceInputsPath,omitempty"`
	Documents             []TaskDocument         `json:"documents"`
	WorkItems             []WorkItem             `json:"workItems"`
	PersonalMemory        PersonalMemorySnapshot `json:"personalMemory"`
	ProjectMemory         ProjectMemorySnapshot  `json:"projectMemory"`
}

func (taskContext TaskContext) Clone() TaskContext {
	taskContext.FlowInputs = cloneStringMap(taskContext.FlowInputs)
	taskContext.Documents = append([]TaskDocument{}, taskContext.Documents...)
	taskContext.WorkItems = append([]WorkItem{}, taskContext.WorkItems...)
	taskContext.PersonalMemory = taskContext.PersonalMemory.Clone()
	taskContext.ProjectMemory = taskContext.ProjectMemory.Clone()
	return taskContext
}

func cloneStringMap(source map[string]string) map[string]string {
	cloned := make(map[string]string, len(source))
	maps.Copy(cloned, source)
	return cloned
}

func (taskContext TaskContext) MarshalJSON() ([]byte, error) {
	type taskContextJSON TaskContext
	return json.Marshal(taskContextJSON(taskContext.Clone()))
}

type StageRequest struct {
	ComposerRuntime     agentbotv1.ComposerRuntime
	SessionMessageID    string
	ComposerUserText    string
	AskQuestion         AskQuestionFunc
	TaskID              string
	Attempt             int
	RuntimeGeneration   int
	ExecutionGeneration int
	Stage               Stage
	TaskContext         TaskContext
	Model               ModelSelection
	// ResumeDirective is present only for the selected resume target. Downstream
	// worknodes consume its resulting artifacts rather than inheriting the full
	// human instruction.
	ResumeDirective *ResumeDirective
	InputArtifacts  []ResolvedArtifact
	WorkDir         string
	RuntimeDir      string
	AttemptDir      string
	OutputDir       string
	// Continuation 仅让普通聊天恢复原生 ACP 会话，不参与 DAG 结算。
	Continuation *SessionContinuation
}

// SessionContinuation 绑定原生会话和本次消息；模型来自此前已授权的会话选择。
type SessionContinuation struct {
	NativeSessionID string
	Message         string
	Model           *ModelSelection
}

// ResumeDirective is an immutable, user-supplied correction bound to one
// resumed Stage. Inline text and the optional Markdown document each have an
// independent content-addressed digest and size.
type ResumeDirective struct {
	ID               string    `json:"id"`
	TargetWorkNodeID string    `json:"targetWorkNodeId"`
	Text             string    `json:"text,omitempty"`
	TextSHA256       string    `json:"textSha256,omitempty"`
	TextSize         int64     `json:"textSize,omitempty"`
	Markdown         string    `json:"markdown,omitempty"`
	MarkdownSHA256   string    `json:"markdownSha256,omitempty"`
	MarkdownSize     int64     `json:"markdownSize,omitempty"`
	Filename         string    `json:"filename,omitempty"`
	CreatedBy        string    `json:"createdBy"`
	CreatedAt        time.Time `json:"createdAt"`
}

func (directive ResumeDirective) Clone() ResumeDirective {
	return directive
}
