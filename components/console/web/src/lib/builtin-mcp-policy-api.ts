import { httpClient } from "../api/client";
import { createRequestId } from "./request-id";

export interface BuiltinMCPPolicy {
  assetId: string;
  name: string;
  displayName: string;
  description: string;
  enabled: boolean;
  allowedTools: string[] | null;
  tools: string[];
  revision: number;
}
export type SaveBuiltinMCPPolicy = Pick<BuiltinMCPPolicy, "assetId" | "enabled" | "allowedTools"> & { expectedRevision: number };
export async function listBuiltinMCPPolicies(): Promise<BuiltinMCPPolicy[]> {
  const result = await httpClient<{ data: { items: BuiltinMCPPolicy[] } }>("/api/v1/marketplace/builtin-mcp-policy-list", { method: "GET" });
  return result.data.items;
}
export async function saveBuiltinMCPPolicy(input: SaveBuiltinMCPPolicy): Promise<BuiltinMCPPolicy> {
  const result = await httpClient<{ data: BuiltinMCPPolicy }>("/api/v1/marketplace/builtin-mcp-policy-save", {
    method: "POST", headers: { "Content-Type": "application/json", "Idempotency-Key": createRequestId() }, body: JSON.stringify(input),
  });
  return result.data;
}
