package autopilot

import (
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/memory/engine"
	"github.com/SkyMythos-ai/fusion-harness/libraries/memory/store"
)

func SharedWorkspaceOwner(workspaceID, agentID string) string {
	if ws := strings.TrimSpace(workspaceID); ws != "" {
		return "workspace:" + ws
	}
	if ag := strings.TrimSpace(agentID); ag != "" {
		return "agent:" + ag
	}
	return "autopilot"
}

func ResolveMemoryScopeInput(agent ManagedAgent, callerUserID, conversationID string, isExternalIM, isMultiUser bool) engine.ScopeInput {
	caller := strings.TrimSpace(callerUserID)
	conv := strings.TrimSpace(conversationID)
	sharedOwner := SharedWorkspaceOwner(agent.WorkspaceID, agent.ID)
	owner, audienceKind, audienceID := resolveAgentAudience(agent, caller, conv, sharedOwner, isExternalIM, isMultiUser)

	return engine.ScopeInput{
		Owner:               owner,
		SharedOwner:         sharedOwner,
		Agent:               agent.ID,
		Workspace:           agent.WorkspaceID,
		AudienceKind:        audienceKind,
		AudienceID:          audienceID,
		Kind:                "autopilot",
		IncludePersonalBase: !isExternalIM && !isMultiUser && agent.SourceMode == SourceModeDirect && agent.Memory.KeepPerUserHistory,
		IsExternalIM:        isExternalIM,
		IsMultiUserSession:  isMultiUser,
	}
}

func resolveAgentAudience(agent ManagedAgent, caller, conv, sharedOwner string, isExternalIM, isMultiUser bool) (string, string, string) {
	if isMultiUser {
		return sharedOwner, "group", conv
	}
	if isExternalIM {
		if agent.Memory.KeepPerUserHistory && caller != "" {
			return caller, "direct_user", caller
		}
		return sharedOwner, "shared", conv
	}
	if !agent.Memory.KeepPerUserHistory {
		return sharedOwner, "shared", conv
	}
	if caller == "" {
		return sharedOwner, "personal", ""
	}
	return caller, "personal", ""
}

func ResolveMemoryChain(agent ManagedAgent, callerUserID, conversationID string, isExternalIM, isMultiUser bool) store.ReadChain {
	return engine.ResolveReadChain(ResolveMemoryScopeInput(agent, callerUserID, conversationID, isExternalIM, isMultiUser))
}

func ResolveManagedRunSpecMemoryScope(spec *managed.RunSpec) engine.ScopeInput {
	isExternal := spec.IsExternalIM || spec.AudienceKind == managed.MemoryAudienceIMDirect || spec.AudienceKind == managed.MemoryAudienceIMGroup
	isMultiUser := spec.IsMultiUserSession || spec.AudienceKind == managed.MemoryAudienceIMGroup
	kind := strings.TrimSpace(spec.MemoryScopeKind)
	if kind == "" {
		kind = string(spec.Domain)
	}
	includePersonal := spec.Domain != managed.DomainAutomation && !isExternal && !isMultiUser
	if strings.TrimSpace(spec.MemoryScopeKind) != "" {
		includePersonal = includePersonal && spec.IncludePersonalMem
	}
	owner, audienceKind, audienceID, sharedOwner := resolveSpecAudience(spec, isMultiUser, includePersonal)
	return engine.ScopeInput{
		Owner:               owner,
		SharedOwner:         sharedOwner,
		Agent:               strings.TrimSpace(spec.AgentID),
		Workspace:           strings.TrimSpace(spec.WorkspaceID),
		AudienceKind:        audienceKind,
		AudienceID:          audienceID,
		Kind:                kind,
		IncludePersonalBase: includePersonal,
		IsExternalIM:        isExternal,
		IsMultiUserSession:  isMultiUser,
	}
}

func resolveSpecAudience(spec *managed.RunSpec, isMultiUser, includePersonal bool) (string, string, string, string) {
	owner := strings.TrimSpace(spec.ActorUserID)
	sharedOwner := strings.TrimSpace(spec.MemorySharedOwner)
	audienceID := strings.TrimSpace(spec.AudienceID)
	if isMultiUser {
		return firstNonEmptyOwner(sharedOwner, owner), "group", audienceID, sharedOwner
	}
	if spec.AudienceKind == managed.MemoryAudienceIMDirect {
		if audienceID != "" && audienceID == owner {
			return owner, "direct_user", audienceID, sharedOwner
		}
		return firstNonEmptyOwner(sharedOwner, owner), "shared", audienceID, sharedOwner
	}
	if !includePersonal && sharedOwner != "" {
		return sharedOwner, "shared", audienceID, sharedOwner
	}
	return firstNonEmptyOwner(owner, sharedOwner), "", audienceID, sharedOwner
}

func firstNonEmptyOwner(primary, fallback string) string {
	if primary != "" {
		return primary
	}
	return fallback
}
