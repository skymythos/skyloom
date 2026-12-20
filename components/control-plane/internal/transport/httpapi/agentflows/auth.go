package agentflowshttp

import (
	agentsservice "github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/openapikey"
)

func machineFlowCaller(caller openapikey.Caller, workspace, definitionID string) (agentsservice.FlowCaller, bool) {
	if caller.WorkspaceID != workspace {
		return agentsservice.FlowCaller{}, false
	}
	if definitionID != "" && !caller.Allows(openapikey.ScopeAutomationRunsCreate, openapikey.ResourceAutomationFlow, definitionID) {
		return agentsservice.FlowCaller{}, false
	}
	if definitionID == "" && !caller.HasScope(openapikey.ScopeAutomationRunsCreate) {
		return agentsservice.FlowCaller{}, false
	}
	return agentsservice.FlowCaller{
		Kind:         "token",
		TokenID:      caller.KeyID,
		WorkspaceID:  caller.WorkspaceID,
		DefinitionID: definitionID,
		Owner:        caller.OwnerSubjectID,
	}, true
}
