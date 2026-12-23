export interface ThinkingSelection { configId: string; value: string; default?: boolean }
export interface ThinkingConfiguration {
  configId: string; name: string; defaultValue: string; currentValue: string;
  options: Array<{ value: string; name: string; description?: string }>;
}
export interface NativeConfiguration {
  workModes: Array<{ id: string; name: string; description?: string }>;
  currentWorkMode: string;
  thinking?: ThinkingConfiguration;
}
interface ChatRuntimeConfiguration {
  runtimeId: string;
  availableModels: import("./types").ChatAvailableModels;
  configurations: Array<{
    modelRef?: import("./types").ModelRef;
    configuration?: NativeConfiguration;
    errorCode?: string;
  }>;
}
export interface ChatConfiguration extends Partial<NativeConfiguration> {
  availableModels?: import("./types").ChatAvailableModels;
  runtimes?: import("./types").AgentRuntimeDescriptor[];
  runtimeConfigurations?: ChatRuntimeConfiguration[];
  executionPreferences?: import("../api/chat-execution-preferences").ChatExecutionPreferences;
}
export interface MessageQueueState { revision: number; paused: boolean; editingTurnId?: string }
export interface QueueControl {
  action: "pause" | "resume" | "begin_edit" | "end_edit" | "insert";
  turnId?: string; expectedRevision?: number; expectedQueueRevision: number;
}

export interface ComposerSelection {
  workspaceReferences?: import("./task-workspace-references").TaskWorkspaceReference[];
  documents?: Array<{ name: string; text: string }>;
  thinking?: ThinkingSelection;
  actionMode?: "confirm_each" | "smart_approval" | "automatic";
  workMode?: "default" | "plan";
  skills?: Array<{ id: string; version: string }>;
  agents?: Array<{ id: string; version: string }>;
  mcpSelection?: { environmentId: string; artifacts: Array<{ kind: "mcp"; id: string; version: string; templateVersion: string }> };
}
export interface SessionQueue extends MessageQueueState {
  workspaceId: string; taskId: string; workNodeId: string; sessionId: string;
  items: Array<{ id: string; text: string; revision: number; status: "queued" | "running" | "succeeded" | "failed" | "canceled"; model?: { gatewayId: string; profile: string; modelId?: string; composer?: ComposerSelection } }>;
}
