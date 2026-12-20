import { useEffect, useMemo, useSyncExternalStore } from "react";
import { sessionFileCommands, type SessionFileCommands } from "../lib/session-file-commands";

export function useSessionFileCommands(workspaceId: string, conversationId: string, active: boolean, supplied?: SessionFileCommands) {
  const commands = useMemo(() => supplied ?? sessionFileCommands(workspaceId, conversationId), [workspaceId, conversationId, supplied]);
  const state = useSyncExternalStore(commands.subscribe, commands.snapshot);
  useEffect(() => active ? commands.attach() : undefined, [active, commands]);
  return { commands, ...state };
}
