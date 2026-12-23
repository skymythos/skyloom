package agentbotv1

import (
	"encoding/json"
	taskworkspace "github.com/SkyMythos-ai/fusion-harness/contracts/workspace/task/v1"
)

type CapabilityReference struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

// ComposerSelection is a non-secret snapshot for one message, not a Flow edit.
type ComposerSelection struct {
	WorkspaceReferences []taskworkspace.Reference `json:"workspaceReferences,omitempty"`
	Documents           []ComposerDocument        `json:"documents,omitempty"`
	Thinking            *ThinkingSelection        `json:"thinking,omitempty"`
	ActionMode          string                    `json:"actionMode,omitempty"`
	WorkMode            string                    `json:"workMode,omitempty"`
	Skills              []CapabilityReference     `json:"skills,omitempty"`
	Agents              []CapabilityReference     `json:"agents,omitempty"`
	MCPSelection        json.RawMessage           `json:"mcpSelection,omitempty"`
}

// ComposerRuntime is invocation-scoped and must never enter a queue snapshot.
type ComposerRuntime struct {
	MemberServer *MCPServer  `json:"memberServer,omitempty"`
	Instructions string      `json:"instructions,omitempty"`
	MCPServers   []MCPServer `json:"mcpServers,omitempty"`
}

type ComposerDocument struct {
	Name string `json:"name"`
	Text string `json:"text"`
}
