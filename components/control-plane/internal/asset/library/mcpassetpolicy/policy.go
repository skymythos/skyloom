package mcpassetpolicy

import (
	"context"
	"errors"
	"maps"
	"regexp"
	"time"
)

var (
	ErrNotFound         = errors.New("mcp asset policy not found")
	ErrRevisionConflict = errors.New("mcp asset policy revision conflict")
	ErrInvalid          = errors.New("invalid mcp asset policy")
	ErrForbidden        = errors.New("mcp asset policy forbidden")
)

var validToolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// ToolExecutionPolicy 定义单个 MCP 工具默认/单工具的执行门禁策略。
type ToolExecutionPolicy string

const (
	PolicyInherit ToolExecutionPolicy = ""
	PolicyAllow   ToolExecutionPolicy = "allow"
	PolicyAsk     ToolExecutionPolicy = "ask"
	PolicyDeny    ToolExecutionPolicy = "deny"
)

// Policy 存储单个 Marketplace MCP 资产的独立治理与执行策略，不修改不可变发布。
type Policy struct {
	AssetID       string                         `json:"assetId"`
	Builtin       bool                           `json:"builtin"`
	Enabled       bool                           `json:"enabled"`
	DefaultPolicy ToolExecutionPolicy            `json:"defaultPolicy"`
	ToolPolicies  map[string]ToolExecutionPolicy `json:"toolPolicies"`
	Revision      uint64                         `json:"revision"`
	UpdatedBy     string                         `json:"updatedBy,omitempty"`
	UpdatedAt     time.Time                      `json:"updatedAt,omitzero"`
}

// SaveRequest 显式携带并发乐观锁版本号；首次保存 expectedRevision=0。
type SaveRequest struct {
	AssetID          string                         `json:"assetId"`
	Enabled          bool                           `json:"enabled"`
	DefaultPolicy    ToolExecutionPolicy            `json:"defaultPolicy"`
	ToolPolicies     map[string]ToolExecutionPolicy `json:"toolPolicies"`
	ExpectedRevision uint64                         `json:"expectedRevision"`
}

// Store 原子保存 MCP 资产策略及审计。
type Store interface {
	GetMCPAssetPolicy(context.Context, string) (Policy, error)
	SaveMCPAssetPolicy(context.Context, Policy, uint64) (Policy, error)
}

// BuiltinEnabledFn 查询官方内置 MCP 是否处于平台启用状态。
type BuiltinEnabledFn func(context.Context, string) (bool, error)

// ResolveEffective 读取资产的实时有效策略，不存在记录时返回默认启用空策略。
func ResolveEffective(ctx context.Context, store Store, assetID string, builtin, builtinEnabled bool) (Policy, error) {
	enabled := !builtin || builtinEnabled
	if store == nil {
		return emptyPolicy(assetID, builtin, enabled), nil
	}
	policy, err := store.GetMCPAssetPolicy(ctx, assetID)
	if errors.Is(err, ErrNotFound) {
		return emptyPolicy(assetID, builtin, enabled), nil
	}
	if err != nil {
		return Policy{}, err
	}
	policy.AssetID = assetID
	policy.Builtin = builtin
	if builtin {
		policy.Enabled = builtinEnabled
	}
	if policy.ToolPolicies == nil {
		policy.ToolPolicies = map[string]ToolExecutionPolicy{}
	}
	return policy, nil
}

// ValidateSaveRequest 校验默认策略及单工具规则映射。
func ValidateSaveRequest(q SaveRequest) error {
	if !ValidDefaultPolicy(q.DefaultPolicy) {
		return ErrInvalid
	}
	return ValidateToolPolicies(q.ToolPolicies)
}

// BuildPolicyForSave 构造将持久化的一条资产策略。
func BuildPolicyForSave(assetID string, builtin, enabled bool, actorID string, now time.Time, q SaveRequest) Policy {
	return Policy{
		AssetID:       assetID,
		Builtin:       builtin,
		Enabled:       enabled,
		DefaultPolicy: q.DefaultPolicy,
		ToolPolicies:  CloneToolPolicies(q.ToolPolicies),
		Revision:      q.ExpectedRevision + 1,
		UpdatedBy:     actorID,
		UpdatedAt:     now.UTC(),
	}
}

// ProjectToolHints 提取供消费端会话提示使用的 allow/ask 默认策略与单工具提示（不含 deny）。
func ProjectToolHints(pol Policy) (string, map[string]string) {
	if !pol.Enabled {
		return "", nil
	}
	var def string
	if pol.DefaultPolicy == PolicyAllow || pol.DefaultPolicy == PolicyAsk {
		def = string(pol.DefaultPolicy)
	}
	var tools map[string]string
	for name, decision := range pol.ToolPolicies {
		if decision != PolicyAllow && decision != PolicyAsk {
			continue
		}
		if tools == nil {
			tools = make(map[string]string)
		}
		tools[name] = string(decision)
	}
	return def, tools
}

func emptyPolicy(assetID string, builtin, enabled bool) Policy {
	return Policy{
		AssetID:       assetID,
		Builtin:       builtin,
		Enabled:       enabled,
		DefaultPolicy: PolicyInherit,
		ToolPolicies:  map[string]ToolExecutionPolicy{},
	}
}

func ValidDefaultPolicy(policy ToolExecutionPolicy) bool {
	return policy == PolicyInherit || policy == PolicyAllow || policy == PolicyAsk || policy == PolicyDeny
}

func ValidToolPolicies(policies map[string]ToolExecutionPolicy) error {
	if len(policies) > 1000 {
		return ErrInvalid
	}
	for name, decision := range policies {
		if !validToolNamePattern.MatchString(name) || (decision != PolicyAllow && decision != PolicyAsk && decision != PolicyDeny) {
			return ErrInvalid
		}
	}
	return nil
}

func ValidateToolPolicies(policies map[string]ToolExecutionPolicy) error {
	return ValidToolPolicies(policies)
}

func CloneToolPolicies(policies map[string]ToolExecutionPolicy) map[string]ToolExecutionPolicy {
	if len(policies) == 0 {
		return map[string]ToolExecutionPolicy{}
	}
	return maps.Clone(policies)
}
