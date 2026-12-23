package collaboration

import (
	"context"
	"encoding/json"
	"time"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library/mcpassetpolicy"
	identity "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
	rolememory "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/role"
	agentconversationv1 "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
	"github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifactruntime"
)

const maxReasonLength = 2000

type ConversationAuthorizer interface {
	AuthorizeRoleAgentConversation(context.Context, identity.Principal, string, string) error
}

type Marketplace interface {
	Get(context.Context, identity.Principal, string) (assetlibrary.Asset, error)
	List(context.Context, identity.Principal, assetlibrary.ListRequest) ([]assetlibrary.Asset, error)
}

type Config struct {
	DirectInstructions interface {
		PreviewInstructions(context.Context, identity.Principal, string, string, string) (*agentconversationv1.InstructionSnapshot, error)
	}
	ResolveDirectActionMode      func(context.Context, identity.Principal, string, string) (string, error)
	ValidateExecutionBinding     func(context.Context, identity.Principal, string, ExecutionBinding) error
	ResolveModelExecutionBinding func(context.Context, identity.Principal, string, assetlibrary.ManagedModelRecommendation) (ExecutionBinding, error)
	ManagedCapabilities          ManagedCapabilityValidator
	ConfigurationResolver        RuntimeConfigurationResolver
	Repository                   Repository
	Marketplace                  Marketplace
	Conversations                ConversationAuthorizer
	Invoker                      Invoker
	// RoleMemory 与 ConversationScopes 供 managed 角色的私有记忆冻结使用；缺失时 managed 角色
	// 调用失败关闭，不回退 Memory。Memory 只服务 A2A 既有行为。
	RoleMemory         RoleMemoryStore
	ConversationScopes ConversationScopeResolver
	// RoleOutput 决定 owner 当前能否读取由私有记忆上下文产生的结果（含已终态的缓存结果）。
	// 生产必须配置；缺失时退化为仅在冻结回执仍可重放时放行，回执已清理则失败关闭。
	RoleOutput RoleOutputAuthorizer
	// ExecutionTargets 在首次 Start 之前固定 managed 调用的云执行环境（与 Working 意图同一次 CAS 持久化）。
	// 未配置时不记录目标，生产执行端口会拒绝没有原目标的 Start/Get/Cancel/对账（失败关闭）。
	ExecutionTargets ExecutionTargetResolver
	Cipher           CredentialCipher
}

// ManagedCapabilityValidator is backed by the existing Capability Registry.
// Its exact-release and digest checks prevent a same-name private capability
// from replacing the Release captured by a managed Role Agent.
type ManagedCapabilityValidator interface {
	ValidateManagedRoleCapabilities(context.Context, identity.Principal, string, []assetlibrary.ManagedCapabilityReference) error
}

type CredentialCipher interface {
	Version() string
	Wrap(context.Context, []byte, []byte) (string, error)
	Unwrap(context.Context, string, string, []byte) ([]byte, error)
}

type Service struct {
	employees          EmployeeResolver
	directWork         DirectWorkDispatcher
	contributions      *rolememory.Contributions
	directInstructions interface {
		PreviewInstructions(context.Context, identity.Principal, string, string, string) (*agentconversationv1.InstructionSnapshot, error)
	}
	resolveDirectActionMode      func(context.Context, identity.Principal, string, string) (string, error)
	validateExecutionBinding     func(context.Context, identity.Principal, string, ExecutionBinding) error
	resolveModelExecutionBinding func(context.Context, identity.Principal, string, assetlibrary.ManagedModelRecommendation) (ExecutionBinding, error)
	configurationResolver        RuntimeConfigurationResolver
	repository                   Repository
	marketplace                  Marketplace
	conversations                ConversationAuthorizer
	now                          func() time.Time
	invoker                      Invoker
	roleMemory                   RoleMemoryStore
	roleOutput                   RoleOutputAuthorizer
	executionTargets             ExecutionTargetResolver
	conversationScopes           ConversationScopeResolver
	cipher                       CredentialCipher
	managedCapabilities          ManagedCapabilityValidator
}

type RecommendRequest struct {
	TemporaryAgent *TemporaryAgent `json:"temporaryAgent,omitempty"`
	WorkspaceID    string          `json:"workspaceId"`
	ConversationID string          `json:"conversationId"`
	TurnID         string          `json:"turnId,omitempty"`
	AssetID        string          `json:"assetId"`
	ReleaseVersion string          `json:"releaseVersion,omitempty"`
	Reason         string          `json:"reason"`
	IdempotencyKey string          `json:"-"`
}

type DecisionRequest struct {
	ExecutionBinding      *ExecutionBinding          `json:"executionBinding,omitempty"`
	ArtifactConfiguration *artifactruntime.Selection `json:"artifactConfiguration,omitempty"`
	WorkspaceID           string                     `json:"workspaceId"`
	ConversationID        string                     `json:"conversationId"`
	RecommendationID      string                     `json:"recommendationId"`
	Decision              RecommendationStatus       `json:"decision"`
	ExpectedRevision      uint64                     `json:"expectedRevision"`
}

type LeaveRequest struct {
	WorkspaceID      string `json:"workspaceId"`
	ConversationID   string `json:"conversationId"`
	SessionID        string `json:"sessionId"`
	ExpectedRevision uint64 `json:"expectedRevision"`
}

type AgentSummary struct {
	AssetID       string                          `json:"assetId"`
	Name          string                          `json:"name"`
	DisplayName   string                          `json:"displayName"`
	Scope         string                          `json:"scope"`
	LatestVersion string                          `json:"latestVersion"`
	ReleaseID     string                          `json:"releaseId"`
	ExecutionKind assetlibrary.AgentExecutionKind `json:"executionKind"`
	Description   string                          `json:"description"`
	SkillNames    []string                        `json:"skillNames"`
	Streaming     bool                            `json:"streaming"`
}

func New(config Config) (*Service, error) {
	if config.Repository == nil || config.Marketplace == nil || config.Conversations == nil {
		return nil, ErrInvalid
	}
	return &Service{directInstructions: config.DirectInstructions, resolveDirectActionMode: config.ResolveDirectActionMode, validateExecutionBinding: config.ValidateExecutionBinding, resolveModelExecutionBinding: config.ResolveModelExecutionBinding, configurationResolver: config.ConfigurationResolver, repository: config.Repository, marketplace: config.Marketplace, conversations: config.Conversations, invoker: config.Invoker, roleMemory: config.RoleMemory, roleOutput: config.RoleOutput, executionTargets: config.ExecutionTargets, conversationScopes: config.ConversationScopes, cipher: config.Cipher, managedCapabilities: config.ManagedCapabilities, now: time.Now}, nil
}

func agentSummary(content assetlibrary.AgentContent) (string, []string, bool) {
	if content.ExecutionKind == assetlibrary.AgentExecutionManagedRole && content.ManagedRole != nil {
		names := make([]string, 0, len(content.ManagedRole.CapabilityRefs))
		for _, reference := range content.ManagedRole.CapabilityRefs {
			names = append(names, reference.Name)
		}
		return content.ManagedRole.Description, names, false
	}
	if content.A2A == nil {
		return "", nil, false
	}
	names := make([]string, 0, len(content.A2A.Skills))
	for _, skill := range content.A2A.Skills {
		names = append(names, skill.Name)
	}
	return content.A2A.Description, names, content.A2A.Capabilities.Streaming
}

func cloneManagedRole(value *assetlibrary.ManagedRoleSpec) *assetlibrary.ManagedRoleSpec {
	if value == nil {
		return nil
	}
	cloned := *value
	cloned.CapabilityRefs = append([]assetlibrary.ManagedCapabilityReference(nil), value.CapabilityRefs...)
	cloned.MCPToolPolicies = mcpassetpolicy.CloneBindings(value.MCPToolPolicies)
	if value.DefaultModel != nil {
		copy := *value.DefaultModel
		cloned.DefaultModel = &copy
	}
	return &cloned
}

func cloneSecurityDefinitions(values map[string]json.RawMessage) map[string]json.RawMessage {
	if len(values) == 0 {
		return nil
	}
	result := make(map[string]json.RawMessage, len(values))
	for name, value := range values {
		result[name] = append(json.RawMessage(nil), value...)
	}
	return result
}
