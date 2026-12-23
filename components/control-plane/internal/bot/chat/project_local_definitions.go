package workspaceagent

import (
	"encoding/json"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agentruntime"
	"github.com/SkyMythos-ai/fusion-harness/libraries/harness/sessiontools"
)

func localProjectToolDefinition(name string) agentruntime.RuntimeToolDefinition {
	definition, ok := sessiontools.ProjectTool(name)
	if !ok {
		return agentruntime.RuntimeToolDefinition{}
	}
	kind := agentruntime.RuntimeToolCommand
	if definition.ReadOnly {
		kind = agentruntime.RuntimeToolQuery
	}
	return agentruntime.RuntimeToolDefinition{
		Kind: kind, Name: strings.TrimSuffix(name, "__v1"), Version: "v1",
		Description: definition.Description, InputSchema: json.RawMessage(definition.InputSchema),
		OutputSchema: json.RawMessage(definition.OutputSchema), Timeout: definition.Timeout, MaxOutputBytes: definition.MaxOutputBytes,
	}
}
