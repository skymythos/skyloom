package collaboration

import (
	"encoding/json"

	assetlibrary "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/asset/library"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/chatcontent"
)

func CloneRecommendation(value Recommendation) Recommendation {
	return cloneRecommendation(value)
}

func CloneSession(value Session) Session {
	return cloneSession(value)
}

func CloneAgentLock(value AgentLock) AgentLock {
	return cloneAgentLock(value)
}

func CloneEvent(value Event) Event {
	return cloneEvent(value)
}

func sameRecommendationRequest(left, right Recommendation) bool {
	return left.ConversationID == right.ConversationID && left.TurnID == right.TurnID && left.Source == right.Source && left.Reason == right.Reason && left.Agent.ReleaseID == right.Agent.ReleaseID
}

func cloneRecommendation(value Recommendation) Recommendation {
	value.Agent = cloneAgentLock(value.Agent)
	return value
}

func cloneSession(value Session) Session {
	value.LastContent = chatcontent.Clone(value.LastContent)
	value.ExecutionBinding = cloneExecutionBinding(value.ExecutionBinding)
	value.Agent = cloneAgentLock(value.Agent)
	if value.ExecutionTarget != nil {
		target := *value.ExecutionTarget
		value.ExecutionTarget = &target
	}
	if value.MemoryIntent != nil {
		intent := *value.MemoryIntent
		value.MemoryIntent = &intent
	}
	value.CapabilityAllowance = cloneCapabilityAllowance(value.CapabilityAllowance)
	return value
}

func cloneCapabilityAllowance(value *CapabilityAllowance) *CapabilityAllowance {
	if value == nil {
		return nil
	}
	cloned := *value
	cloned.Refs = append([]assetlibrary.ManagedCapabilityReference(nil), value.Refs...)
	return &cloned
}

func cloneAgentLock(value AgentLock) AgentLock {
	value.ManagedRole = cloneManagedRole(value.ManagedRole)
	value.ArtifactConfiguration = cloneConfigurationSelection(value.ArtifactConfiguration)
	value.ConfigurationSnapshots = append(value.ConfigurationSnapshots[:0:0], value.ConfigurationSnapshots...)
	value.SecuritySchemes = append([]string(nil), value.SecuritySchemes...)
	if value.SecurityDefinitions != nil {
		original := value.SecurityDefinitions
		value.SecurityDefinitions = make(map[string]json.RawMessage, len(value.SecurityDefinitions))
		for name, definition := range original {
			value.SecurityDefinitions[name] = append(json.RawMessage(nil), definition...)
		}
	}
	value.SecurityRequirements = append([]json.RawMessage(nil), value.SecurityRequirements...)
	for index := range value.SecurityRequirements {
		value.SecurityRequirements[index] = append(json.RawMessage(nil), value.SecurityRequirements[index]...)
	}
	return value
}

func cloneEvent(value Event) Event {
	value.Data = append([]byte(nil), value.Data...)
	return value
}

func cloneExecutionBinding(value *ExecutionBinding) *ExecutionBinding {
	if value == nil {
		return nil
	}
	copy := *value
	if value.LocalCLI != nil {
		local := *value.LocalCLI
		copy.LocalCLI = &local
	}
	return &copy
}

func cloneExecutionTarget(value *ExecutionTarget) *ExecutionTarget {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
