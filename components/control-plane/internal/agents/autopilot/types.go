// Package autopilot owns published Managed Agents, immutable versions, and multi-turn cloud Sessions.
package autopilot

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	automation "github.com/SkyMythos-ai/fusion-harness/contracts/automation/v1"
)

var (
	ErrInvalid                = errors.New("invalid autopilot request")
	ErrForbidden              = errors.New("autopilot access forbidden")
	ErrNotFound               = errors.New("autopilot resource not found")
	ErrConflict               = errors.New("autopilot revision or state conflict")
	ErrIMAppAlreadyBound      = fmt.Errorf("%w: im application already bound", ErrConflict)
	ErrOBOAccountLinkRequired = fmt.Errorf("%w: obo mcp requires linked platform account", ErrForbidden)
	ErrBotIMBindingRequired   = fmt.Errorf("%w: lark bot mcp requires active feishu or lark im binding", ErrInvalid)
	ErrUnpublished            = errors.New("managed agent has no published version")
	ErrUnavailable            = errors.New("autopilot runtime unavailable")
	ErrCredentialInvalid      = errors.New("im bot credentials rejected by provider")
	ErrProviderUnavailable    = errors.New("im provider unavailable")
	ErrMCPAuthRequired        = errors.New("mcp personal credentials or authorization required")
)

// IMAppAlreadyBoundError carries structured holder identity for conflict responses.
type IMAppAlreadyBoundError struct {
	AppID      string
	HolderKind string // "managed_agent" | "platform_bot"
	HolderName string
	HolderID   string
}

func (e *IMAppAlreadyBoundError) Error() string {
	if e == nil {
		return ErrIMAppAlreadyBound.Error()
	}
	switch e.HolderKind {
	case "managed_agent":
		if strings.TrimSpace(e.HolderName) != "" {
			return fmt.Sprintf("%s: already bound to Managed Agent %q", ErrIMAppAlreadyBound.Error(), e.HolderName)
		}
	case "platform_bot":
		return fmt.Sprintf("%s: already bound to platform shared IM connector", ErrIMAppAlreadyBound.Error())
	}
	return ErrIMAppAlreadyBound.Error()
}

func (e *IMAppAlreadyBoundError) Unwrap() error { return ErrIMAppAlreadyBound }

// MCPAuthorizationRequiredError 表示调用方需要为指定 MCP 资产补齐个人凭据或完成 OAuth 授权。
type MCPAuthorizationRequiredError struct {
	WorkspaceID string
	AssetID     string
	MCPID       string
	AuthType    string
	Err         error
}

func (e *MCPAuthorizationRequiredError) Error() string {
	if e == nil {
		return ErrMCPAuthRequired.Error()
	}
	if e.Err != nil {
		return fmt.Sprintf("%s (%s): %v", ErrMCPAuthRequired.Error(), e.AssetID, e.Err)
	}
	return fmt.Sprintf("%s (%s)", ErrMCPAuthRequired.Error(), e.AssetID)
}

func (e *MCPAuthorizationRequiredError) Unwrap() error { return ErrMCPAuthRequired }

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,62}$`)

// SourceMode identifies whether a Managed Agent is authored directly or from an Employee role.
type SourceMode string

const (
	SourceModeDirect   SourceMode = "direct"
	SourceModeEmployee SourceMode = "employee"
)

// CredentialMode selects workspace Vault credentials or caller OBO tokens for an MCP binding.
type CredentialMode string

const (
	CredentialModeWorkspace CredentialMode = "workspace"
	CredentialModeOBO       CredentialMode = "obo"
	CredentialModeBot       CredentialMode = "bot"
)

// VersionMode determines how an IM channel binds to Managed Agent versions.
type VersionMode string

const (
	VersionModeFollowLatest VersionMode = "follow_latest"
	VersionModePinned       VersionMode = "pinned"
)

// MCPBinding binds one MCP server and its per-tool Allow/Ask/Deny policy map to an agent.
type MCPBinding struct {
	MCPID          string                        `json:"mcpId"`
	CredentialMode CredentialMode                `json:"credentialMode,omitempty"`
	ToolPolicies   map[string]managed.ToolPolicy `json:"toolPolicies,omitempty"`
}

// IMHealth 表示 Managed Agent IM Bot 连接的运行时健康状态。
const (
	IMHealthReady    = "ready"
	IMHealthDegraded = "degraded"
	IMHealthPending  = "pending"
	IMHealthDisabled = "disabled"
)

// IMChannelBinding records one non-secret per-provider IM bot binding on a Managed Agent.
type IMChannelBinding struct {
	ConnectionID  string    `json:"connectionId,omitempty"`
	Provider      string    `json:"provider"`
	Enabled       bool      `json:"enabled"`
	BotName       string    `json:"botName"`
	AppID         string    `json:"appId,omitempty"`
	MaskedAppID   string    `json:"maskedAppId"`
	ExternalBotID string    `json:"externalBotId,omitempty"`
	Health        string    `json:"health,omitempty"`
	HealthReason  string    `json:"healthReason,omitempty"`
	StatusText    string    `json:"statusText"`
	WebhookURL    string    `json:"webhookUrl,omitempty"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// IMConnection 存储托管 Agent 的企业 IM 机器人加密连接与运行时状态（密文永不通过 JSON API 暴露）。
type IMConnection struct {
	ID                   string     `json:"id"`
	WorkspaceID          string     `json:"workspaceId"`
	AgentID              string     `json:"agentId"`
	Provider             string     `json:"provider"`
	ProviderFamily       string     `json:"providerFamily"`
	AppID                string     `json:"appId"`
	ExternalScope        string     `json:"externalScope"`
	ExternalBotID        string     `json:"externalBotId"`
	BotName              string     `json:"botName"`
	Enabled              bool       `json:"enabled"`
	Revision             uint64     `json:"revision"`
	KeyVersion           string     `json:"keyVersion"`
	CredentialCiphertext string     `json:"-"`
	Health               string     `json:"health"`
	HealthReason         string     `json:"healthReason,omitempty"`
	UpdatedBy            string     `json:"updatedBy,omitempty"`
	CreatedAt            time.Time  `json:"createdAt"`
	UpdatedAt            time.Time  `json:"updatedAt"`
	RevokedAt            *time.Time `json:"revokedAt,omitempty"`
}

// IMRoute 记录一条 IM 会话（连接、聊天、话题）与托管 Agent Session 的持久映射。
type IMRoute struct {
	ConnectionID string
	ChatID       string
	ThreadKey    string
	WorkspaceID  string
	AgentID      string
	SessionID    string
	UpdatedAt    time.Time
}

// BindIMChannelInput validates and stores non-secret summary metadata for one enterprise IM bot binding.
type BindIMChannelInput struct {
	Provider    string            `json:"provider"`
	BotName     string            `json:"botName,omitempty"`
	Credentials map[string]string `json:"credentials"`
}

// ChannelConfig declares IM bot and Session OpenAPI intake configuration for a Managed Agent.
type ChannelConfig struct {
	IMEnabled       bool               `json:"imEnabled,omitempty"`
	IMProvider      string             `json:"imProvider,omitempty"`
	IMBotName       string             `json:"imBotName,omitempty"`
	IMVersionMode   VersionMode        `json:"imVersionMode,omitempty"`
	IMPinnedVersion int                `json:"imPinnedVersion,omitempty"`
	OpenAPIEnabled  bool               `json:"openApiEnabled,omitempty"`
	IMBindings      []IMChannelBinding `json:"imBindings,omitempty"`
}

// MemoryPolicy configures per-caller memory isolation and team insight distillation.
type MemoryPolicy struct {
	KeepPerUserHistory    bool `json:"keepPerUserHistory,omitempty"`
	ExtractSharedInsights bool `json:"extractSharedInsights,omitempty"`
}

type TriggerKind string

const (
	TriggerKindSchedule TriggerKind = "schedule"
	TriggerKindWebhook  TriggerKind = "webhook"
)

type AgentTrigger struct {
	ID            string      `json:"id"`
	Kind          TriggerKind `json:"kind"`
	Name          string      `json:"name"`
	Enabled       bool        `json:"enabled"`
	CronExpr      string      `json:"cronExpr,omitempty"`
	Timezone      string      `json:"timezone,omitempty"`
	EventTopic    string      `json:"eventTopic,omitempty"`
	Prompt        string      `json:"prompt"`
	TargetLabel   string      `json:"targetLabel,omitempty"`
	LastSessionID string      `json:"lastSessionId,omitempty"`
	LastFiredAt   *time.Time  `json:"lastFiredAt,omitempty"`
	UpdatedAt     time.Time   `json:"updatedAt"`
}

// ManagedAgent is the workspace-level editable draft and published summary for 7x24 multi-turn service.
type ManagedAgent struct {
	ID               string                `json:"id"`
	WorkspaceID      string                `json:"workspaceId"`
	Slug             string                `json:"slug"`
	Name             string                `json:"name"`
	Responsibility   string                `json:"responsibility,omitempty"`
	SourceMode       SourceMode            `json:"sourceMode"`
	EmployeeRefID    string                `json:"employeeRefId,omitempty"`
	EmployeeSource   *EmployeeSource       `json:"employeeSource,omitempty"`
	ImportBaseline   *EmployeeImportFields `json:"importBaseline,omitempty"`
	Model            string                `json:"model,omitempty"`
	Instructions     string                `json:"instructions,omitempty"`
	EnvironmentID    string                `json:"environmentId,omitempty"`
	Revision         uint64                `json:"revision"`
	PublishedVersion *int                  `json:"publishedVersion,omitempty"`
	HasDraftChanges  bool                  `json:"hasDraftChanges"`
	Skills           []string              `json:"skills,omitempty"`
	Knowledge        []string              `json:"knowledge,omitempty"`
	MCPBindings      []MCPBinding          `json:"mcpBindings,omitempty"`
	Memory           MemoryPolicy          `json:"memory"`
	Channels         ChannelConfig         `json:"channels"`
	Triggers         []AgentTrigger        `json:"triggers,omitempty"`
	SessionSpec      *managed.SessionSpec  `json:"sessionSpec,omitempty"`
	CreatedBy        string                `json:"createdBy,omitempty"`
	UpdatedBy        string                `json:"updatedBy,omitempty"`
	CreatedAt        time.Time             `json:"createdAt"`
	UpdatedAt        time.Time             `json:"updatedAt"`
}

// ManagedAgentVersion is an immutable published snapshot referenced by channels and OpenAPI calls.
type ManagedAgentVersion struct {
	WorkspaceID         string                  `json:"workspaceId"`
	AgentID             string                  `json:"agentId"`
	Version             int                     `json:"version"`
	Digest              string                  `json:"digest"`
	Snapshot            ManagedAgent            `json:"snapshot"`
	ExecutionSpec       *PublishedExecutionSpec `json:"executionSpec,omitempty"`
	ExecutionDigest     string                  `json:"executionDigest,omitempty"`
	AutomationAvailable bool                    `json:"automationAvailable,omitempty"`
	PublishedBy         string                  `json:"publishedBy,omitempty"`
	PublishedAt         time.Time               `json:"publishedAt"`
}

// Session represents one stateful multi-turn execution conversation bound to a Managed Agent version.
type Session struct {
	ID                   string                        `json:"id"`
	WorkspaceID          string                        `json:"workspaceId"`
	AgentID              string                        `json:"agentId"`
	AgentName            string                        `json:"agentName,omitempty"`
	AgentSlug            string                        `json:"agentSlug"`
	AgentVersion         int                           `json:"agentVersion"`
	ManagedRunID         string                        `json:"managedRunId"`
	Summary              string                        `json:"summary,omitempty"`
	Model                string                        `json:"model,omitempty"`
	TraceID              string                        `json:"traceId,omitempty"`
	EnvironmentID        string                        `json:"environmentId,omitempty"`
	ImageDigest          string                        `json:"imageDigest,omitempty"`
	Channel              string                        `json:"channel"`
	CallerID             string                        `json:"callerId,omitempty"`
	ScopeKey             string                        `json:"scopeKey,omitempty"`
	Status               string                        `json:"status"`
	TurnCount            int                           `json:"turnCount"`
	InputTokens          uint64                        `json:"inputTokens,omitempty"`
	OutputTokens         uint64                        `json:"outputTokens,omitempty"`
	CacheReadTokens      uint64                        `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens     uint64                        `json:"cacheWriteTokens,omitempty"`
	ActiveElapsedMs      int64                         `json:"activeElapsedMs,omitempty"`
	WaitRevision         uint64                        `json:"waitRevision,omitempty"`
	PendingApproval      *managed.ToolApprovalRequest  `json:"pendingApproval,omitempty"`
	LastApprovalDecision *managed.ToolApprovalDecision `json:"lastApprovalDecision,omitempty"`
	ErrorMessage         string                        `json:"errorMessage,omitempty"`
	CreatedBy            string                        `json:"createdBy,omitempty"`
	CreatedAt            time.Time                     `json:"createdAt"`
	UpdatedAt            time.Time                     `json:"updatedAt"`
}

// SessionEvent records an immutable ordered audit/transcript event within a Session.
type SessionEvent struct {
	ID        string          `json:"id"`
	SessionID string          `json:"sessionId"`
	Seq       uint64          `json:"seq"`
	Kind      string          `json:"kind"`
	ActorID   string          `json:"actorId,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
}

type SessionInputAttachment struct {
	RelPath   string `json:"relPath"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind,omitempty"`
	SizeBytes int64  `json:"sizeBytes"`
	SHA256    string `json:"sha256,omitempty"`
	Data      []byte `json:"-"`
}

// CreateSessionInput configures creation of a new stateful session for a published Managed Agent.
type CreateSessionInput struct {
	IdempotencyKey string                   `json:"idempotencyKey,omitempty"`
	AgentVersion   int                      `json:"agentVersion,omitempty"`
	Channel        string                   `json:"channel,omitempty"`
	CallerID       string                   `json:"callerId,omitempty"`
	ScopeKey       string                   `json:"scopeKey,omitempty"`
	TriggerID      string                   `json:"triggerId,omitempty"`
	EventPayload   json.RawMessage          `json:"eventPayload,omitempty"`
	AudienceID     string                   `json:"audienceId,omitempty"`
	IsMultiUser    bool                     `json:"isMultiUser,omitempty"`
	InitialMessage string                   `json:"initialMessage"`
	Attachments    []SessionInputAttachment `json:"attachments,omitempty"`
}

// PostEventInput delivers a user turn, approval resolution, or termination command to an existing Session.
type PostEventInput struct {
	Type                 string                   `json:"type"`
	Text                 string                   `json:"text,omitempty"`
	Attachments          []SessionInputAttachment `json:"attachments,omitempty"`
	ApprovalID           string                   `json:"approvalId,omitempty"`
	ExpectedWaitRevision uint64                   `json:"expectedWaitRevision,omitempty"`
	Approved             *bool                    `json:"approved,omitempty"`
	Reason               string                   `json:"reason,omitempty"`
}

// SessionSubscription carries an initial session snapshot and live execution events from LiveHub.
type SessionSubscription struct {
	Snapshot Session
	Events   <-chan managed.LiveEvent
	Cancel   func()
}

// ValidateManagedAgent checks structural fields, slug syntax, source mode, and MCP tool policies.
func ValidateManagedAgent(agent ManagedAgent) error {
	if strings.TrimSpace(agent.WorkspaceID) == "" {
		return ErrInvalid
	}
	if slug := strings.TrimSpace(agent.Slug); slug != "" && !slugPattern.MatchString(slug) {
		return ErrInvalid
	}
	if nameLen := len(strings.TrimSpace(agent.Name)); nameLen == 0 || nameLen > 200 {
		return ErrInvalid
	}
	if err := validateAgentSource(agent.SourceMode, agent.EmployeeRefID); err != nil {
		return err
	}
	if err := validateAgentTriggers(agent.Triggers); err != nil {
		return err
	}
	return validateMCPBindings(agent.MCPBindings)
}

func validateAgentTriggers(triggers []AgentTrigger) error {
	seen := make(map[string]struct{}, len(triggers))
	for _, tr := range triggers {
		if err := validateSingleAgentTrigger(tr, seen); err != nil {
			return err
		}
	}
	return nil
}

func validateSingleAgentTrigger(tr AgentTrigger, seen map[string]struct{}) error {
	id := strings.TrimSpace(tr.ID)
	name := strings.TrimSpace(tr.Name)
	prompt := strings.TrimSpace(tr.Prompt)
	if id == "" || name == "" || len(name) > 200 || prompt == "" {
		return ErrInvalid
	}
	if _, dup := seen[id]; dup {
		return ErrInvalid
	}
	seen[id] = struct{}{}
	switch tr.Kind {
	case TriggerKindSchedule:
		return validateScheduleTriggerFields(tr.CronExpr, tr.Timezone)
	case TriggerKindWebhook:
		return nil
	default:
		return ErrInvalid
	}
}

func validateScheduleTriggerFields(cronExpr, timezone string) error {
	if _, err := automation.ParseCron(strings.TrimSpace(cronExpr)); err != nil {
		return fmt.Errorf("%w: invalid trigger cron %q", ErrInvalid, cronExpr)
	}
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		return nil
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return fmt.Errorf("%w: invalid trigger timezone %q", ErrInvalid, tz)
	}
	return nil
}

func validateAgentSource(mode SourceMode, employeeRefID string) error {
	if mode == "" {
		mode = SourceModeDirect
	}
	if mode != SourceModeDirect && mode != SourceModeEmployee {
		return ErrInvalid
	}
	if mode == SourceModeEmployee && strings.TrimSpace(employeeRefID) == "" {
		return fmt.Errorf("%w: employeeRefId is required in employee mode", ErrInvalid)
	}
	return nil
}

func validateMCPBindings(bindings []MCPBinding) error {
	for _, b := range bindings {
		if strings.TrimSpace(b.MCPID) == "" {
			return ErrInvalid
		}
		if b.CredentialMode != "" && b.CredentialMode != CredentialModeWorkspace && b.CredentialMode != CredentialModeOBO && b.CredentialMode != CredentialModeBot {
			return ErrInvalid
		}
		for _, pol := range b.ToolPolicies {
			if pol != managed.ToolPolicyAllow && pol != managed.ToolPolicyAsk && pol != managed.ToolPolicyDeny {
				return fmt.Errorf("%w: unsupported tool policy %q", ErrInvalid, pol)
			}
		}
	}
	return nil
}

func cloneManagedAgent(a ManagedAgent) ManagedAgent {
	if a.EmployeeSource != nil {
		source := *a.EmployeeSource
		a.EmployeeSource = &source
	}
	if a.ImportBaseline != nil {
		a.ImportBaseline = a.ImportBaseline.clone()
	}
	a.Skills = slices.Clone(a.Skills)
	a.Knowledge = slices.Clone(a.Knowledge)
	if a.PublishedVersion != nil {
		v := *a.PublishedVersion
		a.PublishedVersion = &v
	}
	if a.SessionSpec != nil {
		ss := *a.SessionSpec
		a.SessionSpec = &ss
	}
	if len(a.Channels.IMBindings) > 0 {
		a.Channels.IMBindings = slices.Clone(a.Channels.IMBindings)
	}
	if len(a.Triggers) > 0 {
		triggers := make([]AgentTrigger, len(a.Triggers))
		for i, tr := range a.Triggers {
			if tr.LastFiredAt != nil {
				ts := *tr.LastFiredAt
				tr.LastFiredAt = &ts
			}
			triggers[i] = tr
		}
		a.Triggers = triggers
	}
	if len(a.MCPBindings) > 0 {
		bindings := make([]MCPBinding, len(a.MCPBindings))
		for i, b := range a.MCPBindings {
			b.ToolPolicies = maps.Clone(b.ToolPolicies)
			bindings[i] = b
		}
		a.MCPBindings = bindings
	}
	return a
}

func cloneSession(s Session) Session {
	if s.PendingApproval != nil {
		req := *s.PendingApproval
		s.PendingApproval = &req
	}
	if s.LastApprovalDecision != nil {
		dec := *s.LastApprovalDecision
		s.LastApprovalDecision = &dec
	}
	return s
}
