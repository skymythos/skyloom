import { AgentAvatar, AssistantAvatar, type AgentAvatarState } from "./agent-avatar";
import { EmployeeAvatarPresetView, isEmployeeAvatarPreset } from "./employee/employee-avatar";

/** 成员在聊天中的头像：配置了角色定义头像时使用该头像，否则沿用平台 Agent 形象。 */
export function ChatMemberAvatar({ name, preset, size = 20, state, identity }: { name: string; preset?: string; size?: number; state?: AgentAvatarState; identity?: "assistant" }) {
  if (identity === "assistant") return <AssistantAvatar size={size} label={name} state={state} />;
  if (isEmployeeAvatarPreset(preset)) return <EmployeeAvatarPresetView preset={preset} size={size} label={name} state={state} />;
  return <AgentAvatar size={size} label={name} state={state} />;
}
