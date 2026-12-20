package agentbotv1

import executionmanifest "github.com/SkyMythos-ai/fusion-harness/contracts/execution/manifest/v1alpha1"

// ThinkingSelection preserves the runtime's own option identity and value.
// Default records the user's reset choice; Value remains an explicit native value.
type ThinkingSelection struct {
	ConfigID string `json:"configId"`
	Value    string `json:"value"`
	Default  bool   `json:"default,omitempty"`
}

type ThinkingOption struct {
	Value       string `json:"value"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// Only public labels and discrete values are exposed; ACP _meta is excluded.
type ThinkingConfiguration struct {
	ConfigID     string           `json:"configId"`
	Name         string           `json:"name"`
	DefaultValue string           `json:"defaultValue"`
	CurrentValue string           `json:"currentValue"`
	Options      []ThinkingOption `json:"options"`
}

type ConfigurationRequest struct {
	ProjectID         string                               `json:"projectId,omitempty"`
	LocalCLI          *executionmanifest.LocalCLISelection `json:"localCli,omitempty"`
	RuntimeGeneration uint64                               `json:"runtimeGeneration"`
	WorkspaceID       string                               `json:"workspaceId"`
	ConversationID    string                               `json:"conversationId"`
	RequestID         string                               `json:"requestId"`
	RuntimeID         string                               `json:"runtimeId"`
	Model             Model                                `json:"model"`
}

const ConfigurationPath = "/internal/v1/agent-sessions/configuration"
