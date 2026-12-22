package rbac

import (
	"context"
	"fmt"

	iam "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

type ScopeType string

const (
	ScopePlatform  ScopeType = "platform"
	ScopeWorkspace ScopeType = "workspace"
)

type Scope struct {
	Type        ScopeType `json:"type"`
	WorkspaceID string    `json:"workspaceId,omitempty"`
}

type ResourceAttrs struct {
	OwnerUserID string
	Visibility  string
	Labels      map[string]string
}

type CheckRequest struct {
	Principal  iam.Principal
	Scope      Scope
	Permission Permission
	Resource   ResourceAttrs
}

type DenyReason string

const (
	ReasonUnauthenticated       DenyReason = "unauthenticated"
	ReasonSuspended             DenyReason = "account_suspended"
	ReasonWorkspaceInaccessible DenyReason = "workspace_inaccessible"
	ReasonMissingPermission     DenyReason = "missing_permission"
	ReasonNotOwner              DenyReason = "not_owner"
	ReasonExternalPolicyDenied  DenyReason = "external_policy_denied"
)

type Decision struct {
	Allowed      bool       `json:"allowed"`
	Reason       DenyReason `json:"reason,omitempty"`
	Missing      Permission `json:"missing,omitempty"`
	MatchedRoles []string   `json:"matchedRoles,omitempty"`
}

type RoleSummary struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	DisplayName string `json:"displayName"`
	IsSystem    bool   `json:"isSystem"`
}

type WorkspaceGrant struct {
	Roles       []RoleSummary `json:"roles"`
	Permissions []Permission  `json:"permissions"`
}

type EffectivePermissions struct {
	PlatformRoles              []RoleSummary             `json:"platformRoles"`
	PlatformPermissions        []Permission              `json:"platformPermissions"`
	GlobalWorkspacePermissions []Permission              `json:"globalWorkspacePermissions"`
	Workspaces                 map[string]WorkspaceGrant `json:"workspaces"`
}

type Authorizer interface {
	Evaluate(ctx context.Context, req CheckRequest) (Decision, error)
	Effective(ctx context.Context, principal iam.Principal) (EffectivePermissions, error)
}

type ExternalPolicyMode string

const (
	ExternalModeDisabled  ExternalPolicyMode = "disabled"
	ExternalModeGuardrail ExternalPolicyMode = "guardrail"
	ExternalModeDelegate  ExternalPolicyMode = "delegate"
)

type ExternalPolicyEvaluator interface {
	EvaluateExternal(ctx context.Context, req CheckRequest, localDecision Decision) (Decision, error)
	EffectiveExternal(ctx context.Context, principal iam.Principal) (EffectivePermissions, error)
}

type CompositeAuthorizer struct {
	Local    Authorizer
	Mode     ExternalPolicyMode
	External ExternalPolicyEvaluator
}

func NewCompositeAuthorizer(local Authorizer, mode ExternalPolicyMode, external ExternalPolicyEvaluator) *CompositeAuthorizer {
	return &CompositeAuthorizer{Local: local, Mode: mode, External: external}
}

func (c *CompositeAuthorizer) Evaluate(ctx context.Context, req CheckRequest) (Decision, error) {
	if c == nil || c.Local == nil {
		return deniedDecision(ReasonMissingPermission, req.Permission), nil
	}
	if c.Mode == ExternalModeDelegate {
		return c.evaluateDelegated(ctx, req)
	}
	local, err := c.Local.Evaluate(ctx, req)
	if err != nil || !local.Allowed || c.Mode != ExternalModeGuardrail {
		return local, err
	}
	return c.evaluateGuardrail(ctx, req, local)
}

func (c *CompositeAuthorizer) evaluateDelegated(ctx context.Context, req CheckRequest) (Decision, error) {
	if c.External == nil {
		return deniedDecision(ReasonExternalPolicyDenied, req.Permission), nil
	}
	decision, err := c.External.EvaluateExternal(ctx, req, Decision{})
	if err != nil {
		return deniedDecision(ReasonExternalPolicyDenied, req.Permission), fmt.Errorf("external policy delegate: %w", err)
	}
	return normalizeExternalDecision(decision), nil
}

func (c *CompositeAuthorizer) evaluateGuardrail(ctx context.Context, req CheckRequest, local Decision) (Decision, error) {
	if c.External == nil {
		return deniedDecision(ReasonExternalPolicyDenied, req.Permission), nil
	}
	ext, err := c.External.EvaluateExternal(ctx, req, local)
	if err != nil {
		return deniedDecision(ReasonExternalPolicyDenied, req.Permission), fmt.Errorf("external policy guardrail: %w", err)
	}
	if !ext.Allowed {
		return normalizeExternalDecision(ext), nil
	}
	return local, nil
}

func deniedDecision(reason DenyReason, missing Permission) Decision {
	return Decision{Allowed: false, Reason: reason, Missing: missing}
}

func normalizeExternalDecision(decision Decision) Decision {
	if !decision.Allowed && decision.Reason == "" {
		decision.Reason = ReasonExternalPolicyDenied
	}
	return decision
}

func (c *CompositeAuthorizer) Effective(ctx context.Context, principal iam.Principal) (EffectivePermissions, error) {
	if c == nil || c.Local == nil {
		return emptyEffective(), nil
	}
	if c.Mode == ExternalModeDelegate {
		if c.External == nil {
			return emptyEffective(), nil
		}
		eff, err := c.External.EffectiveExternal(ctx, principal)
		if err != nil {
			return emptyEffective(), fmt.Errorf("external effective permissions: %w", err)
		}
		return normalizeEffective(eff), nil
	}
	return c.Local.Effective(ctx, principal)
}

func emptyEffective() EffectivePermissions {
	return EffectivePermissions{
		PlatformRoles:              []RoleSummary{},
		PlatformPermissions:        []Permission{},
		GlobalWorkspacePermissions: []Permission{},
		Workspaces:                 map[string]WorkspaceGrant{},
	}
}

func normalizeEffective(eff EffectivePermissions) EffectivePermissions {
	if eff.PlatformRoles == nil {
		eff.PlatformRoles = []RoleSummary{}
	}
	if eff.PlatformPermissions == nil {
		eff.PlatformPermissions = []Permission{}
	}
	if eff.GlobalWorkspacePermissions == nil {
		eff.GlobalWorkspacePermissions = []Permission{}
	}
	if eff.Workspaces == nil {
		eff.Workspaces = map[string]WorkspaceGrant{}
	}
	return eff
}
