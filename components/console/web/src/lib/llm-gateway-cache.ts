import type { QueryClient } from "@tanstack/react-query";

const consumerKeys = [
  ["models", "available"], ["chat-models"], ["managed-role-default-models"],
  ["task-composer-models"], ["thread-models"], ["admin", "developer-agent-cli-profiles"],
] as const;

export function invalidateLLMModelConsumers(client: QueryClient) {
  for (const queryKey of consumerKeys) void client.invalidateQueries({ queryKey });
}
