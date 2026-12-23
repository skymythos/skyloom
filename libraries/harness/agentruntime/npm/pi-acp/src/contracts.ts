import type * as acp from "@agentclientprotocol/sdk";
import type { Thinking } from "./thinking.js";

export const MODES: acp.SessionModeState["availableModes"] = [
  {
    id: "plan",
    name: "Plan",
    description: "Read-only tools; mutations and MCP calls are blocked",
  },
  {
    id: "default",
    name: "Default",
    description: "Pi with all configured tools and ACP permission checks",
  },
];

export function configOptions(
  modelIds: string[],
  currentModel: string,
  mode: string,
  thinking?: Thinking,
): acp.SessionConfigOption[] {
  const options: acp.SessionConfigOption[] = [
    {
      id: "model",
      name: "Model",
      category: "model",
      type: "select",
      currentValue: currentModel,
      options: modelIds.map((value) => ({ value, name: value })),
    },
    {
      id: "mode",
      name: "Mode",
      category: "mode",
      type: "select",
      currentValue: mode,
      options: MODES.map(({ id, name }) => ({ value: id, name })),
    },
  ];
  if (thinking && thinking.levels.length > 1) options.push({
    id: "thinking_level", name: "Thinking level", category: "thought_level",
    type: "select", currentValue: thinking.current,
    options: thinking.levels.map((value) => ({ value, name: value })),
  });
  return options;
}

export function promptText(blocks: acp.ContentBlock[]): string {
  const unsupported = blocks.filter(
    (block) => block.type !== "text" && block.type !== "resource_link",
  );
  if (unsupported.length)
    throw new Error(
      "Pi ACP 当前仅支持 text 和 resource_link prompt content block",
    );
  return blocks
    .map((block) => {
      if (block.type === "text") return block.text;
      if (block.type === "resource_link")
        return `[Resource: ${block.name}](${block.uri})`;
      throw new Error(
        "Pi ACP 当前仅支持 text 和 resource_link prompt content block",
      );
    })
    .join("\n");
}

export function isMutation(
  toolName: string,
  input: Record<string, unknown>,
): boolean {
  if (["bash", "edit", "write"].includes(toolName)) return true;
  return typeof input.command === "string";
}

export function toolKind(
  toolName: string,
  input: Record<string, unknown>,
): acp.ToolKind {
  if (toolName === "bash" || typeof input.command === "string") return "execute";
  if (toolName === "edit" || toolName === "write") return "edit";
  if (toolName === "read" || toolName === "obs_recall") return "read";
  if (toolName === "grep" || toolName === "find" || toolName === "ls") return "search";
  return "other";
}

export async function awaitSettledPrompt(
  prompt: () => Promise<void>,
  state: { cancelled: boolean; lastStopReason?: string; lastError?: string },
): Promise<acp.PromptResponse> {
  await prompt();
  if (state.cancelled || state.lastStopReason === "aborted")
    return { stopReason: "cancelled" };
  if (state.lastStopReason === "error")
    throw new Error(state.lastError ?? "Pi model returned an error");
  if (state.lastStopReason !== "stop" && state.lastStopReason !== "length")
    throw new Error("Pi CLI did not produce a final assistant result");
  return {
    stopReason: state.lastStopReason === "length" ? "max_tokens" : "end_turn",
  };
}
