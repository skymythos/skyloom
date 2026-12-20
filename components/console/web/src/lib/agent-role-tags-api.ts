import { useQuery } from "@tanstack/react-query";
import { httpClient } from "../api/client";
import { builtinAgentRoleLabel } from "./agent-roles";
import type { Translator } from "./i18n";
import { createRequestId } from "./request-id";

export interface AgentRoleTag {
  id: string;
  label: string;
  builtin: boolean;
  customized: boolean;
  sortOrder: number;
  revision: number;
  updatedBy: string;
  createdAt: string;
  updatedAt: string;
}

export interface CreateAgentRoleTagInput {
  workspaceId?: string;
  id?: string;
  label: string;
}

export interface SaveAgentRoleTagInput {
  workspaceId?: string;
  id: string;
  label: string;
  expectedRevision: number;
}

export interface DeleteAgentRoleTagInput {
  workspaceId?: string;
  id: string;
  expectedRevision?: number;
}

export const agentRoleTagsQueryKey = ["marketplace", "agent-role-tags"] as const;

async function listAgentRoleTags(): Promise<AgentRoleTag[]> {
  const result = await httpClient<{ data: { items: AgentRoleTag[] } }>("/api/v1/marketplace/agent-role-tag-list", {
    method: "GET",
  });
  return result.data.items;
}

export async function createAgentRoleTag(input: CreateAgentRoleTagInput): Promise<AgentRoleTag> {
  const result = await httpClient<{ data: AgentRoleTag }>("/api/v1/marketplace/agent-role-tag-create", {
    method: "POST",
    headers: { "Content-Type": "application/json", "Idempotency-Key": createRequestId() },
    body: JSON.stringify(input),
  });
  return result.data;
}

export async function saveAgentRoleTag(input: SaveAgentRoleTagInput): Promise<AgentRoleTag> {
  const result = await httpClient<{ data: AgentRoleTag }>("/api/v1/marketplace/agent-role-tag-save", {
    method: "POST",
    headers: { "Content-Type": "application/json", "Idempotency-Key": createRequestId() },
    body: JSON.stringify(input),
  });
  return result.data;
}

export async function deleteAgentRoleTag(input: DeleteAgentRoleTagInput): Promise<{ deleted: boolean; id: string }> {
  const result = await httpClient<{ data: { deleted: boolean; id: string } }>("/api/v1/marketplace/agent-role-tag-delete", {
    method: "POST",
    headers: { "Content-Type": "application/json", "Idempotency-Key": createRequestId() },
    body: JSON.stringify(input),
  });
  return result.data;
}

export function localizeAgentRoleTag(tag: AgentRoleTag, t: Translator): string {
  if (tag.builtin && !tag.customized) {
    return builtinAgentRoleLabel(t, tag.id) ?? tag.label;
  }
  return tag.label;
}

export function useAgentRoleTags() {
  return useQuery({
    queryKey: agentRoleTagsQueryKey,
    queryFn: listAgentRoleTags,
    retry: false,
  });
}
