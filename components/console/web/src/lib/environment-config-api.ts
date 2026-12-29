import { createRequestId } from "./request-id";
export type EnvironmentArtifactKind = "agent" | "mcp" | "skill";

type EnvironmentCapabilityKind = "skill" | "cli" | "mcp";

export interface EnvironmentCapability {
  kind: EnvironmentCapabilityKind;
  /** Marketplace asset name. Server-assigned. */
  name: string;
  /** `<kind>/<assetId>@<semver>`; an old Environment can still hold `<name>@<version>`. */
  ref: string;
  /** Resolved release digest. Server-assigned; client values are ignored. */
  digest: string;
  /** CLI only: "any" or GOOS/GOARCH. Server-assigned. */
  platform?: string;
  workspaceId?: string;
}

export interface EnvironmentCapabilityInput {
  kind: EnvironmentCapabilityKind;
  ref: string;
  workspaceId?: string;
}

export type LogicalEnvironmentScope = "workspace" | "platform" | "personal";

export interface LogicalEnvironment {
  id: string;
  /** Owning Workspace; absent on a legacy platform-level Environment. */
  workspaceId?: string;
  ownerUserId?: string;
  /** Derived server side from workspaceId. */
  scope?: LogicalEnvironmentScope;
  name: string;
  description?: string;
  instructions?: string;
  runtimeImageId?: string;
  capabilities?: EnvironmentCapability[];
  capabilitiesConfigured?: boolean;
  revision: number;
  createdAt: string;
  updatedAt: string;
}

export interface EnvironmentValueStatus {
  key: string;
  configured: boolean;
  revision: number;
  updatedAt?: string;
}

export interface ArtifactEnvironmentTemplate {
  artifactKind: EnvironmentArtifactKind;
  artifactId: string;
  artifactVersion: string;
  content: unknown;
  platformKeys: string[];
  ownKeys: string[];
  revision: number;
  updatedAt: string;
}
export interface ArtifactEnvironmentTemplateRelease extends ArtifactEnvironmentTemplate {
  version: string;
  digest: string;
  publishedAt: string;
  publishedBy?: string;
}

export interface ArtifactEnvironmentPreview {
  renderedContent: unknown;
  missingKeys: string[];
  ready: boolean;
}

interface Envelope<T> {
  code: string;
  info: string;
  data: T;
  total?: number;
}

class EnvironmentConfigClientError extends Error {
  constructor(
    public readonly status: number,
    public readonly code: string,
    message: string,
    public readonly data?: unknown,
  ) {
    super(message);
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(`/api/v1/environment-config${path}`, {
    ...init,
    headers: {
      Accept: "application/json",
      ...(init?.method === "POST" ? { "Idempotency-Key": createRequestId() } : {}),
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...init?.headers,
    },
  });
  let envelope: Envelope<T>;
  try {
    envelope = (await response.json()) as Envelope<T>;
  } catch {
    throw new EnvironmentConfigClientError(
      response.status,
      `http.${response.status}`,
      `environment_config.request_failed (HTTP ${response.status})`,
    );
  }
  if (!response.ok || envelope.code !== "ok")
    throw new EnvironmentConfigClientError(
      response.status,
      envelope.code || `http.${response.status}`,
      envelope.info || "environment_config.request_failed",
      envelope.data,
    );
  return envelope.data;
}

function query(values: Record<string, string | undefined>) {
  const search = new URLSearchParams(Object.entries(values).filter((entry): entry is [string, string] => Boolean(entry[1])));
  return search.size ? `?${search}` : "";
}

/** Without workspaceId the server returns every Environment the caller may use. */
export function listLogicalEnvironments(workspaceId?: string) {
  return request<LogicalEnvironment[]>(`/environments${query({ workspaceId })}`);
}
export function saveLogicalEnvironment(input: {
  environment: {
    id?: string;
    workspaceId?: string;
    scope?: LogicalEnvironmentScope;
    name: string;
    description?: string;
    instructions?: string;
    runtimeImageId?: string;
    capabilities?: EnvironmentCapabilityInput[];
  };
  expectedRevision: number;
}) {
  return request<LogicalEnvironment>("/environments/save", { method: "POST", body: JSON.stringify(input) });
}
export function deleteLogicalEnvironment(input: { environmentId: string; expectedRevision: number }) {
  return request<{ environmentId: string }>("/environments/delete", { method: "POST", body: JSON.stringify(input) });
}
export function listPlatformEnvironmentValues(environmentId: string) {
  return request<EnvironmentValueStatus[]>(`/platform-values${query({ environmentId })}`);
}
export function savePlatformEnvironmentValue(input: { environmentId: string; key: string; value: string; expectedRevision: number }) {
  return request<EnvironmentValueStatus>("/platform-values/save", { method: "POST", body: JSON.stringify(input) });
}
export function getArtifactEnvironmentTemplate(input: {
  artifactKind: EnvironmentArtifactKind;
  artifactId: string;
  artifactVersion: string;
  workspaceId?: string;
}) {
  return request<
    | ArtifactEnvironmentTemplate
    | {
        artifact: { kind: EnvironmentArtifactKind; id: string; version: string };
        content: unknown;
        platformKeys: string[];
        ownKeys: string[];
        revision: number;
        updatedAt: string;
      }
  >(`/artifact-template${query(input)}`).then(normalizeTemplate);
}
export function listArtifactEnvironmentValues(input: {
  artifactKind: EnvironmentArtifactKind;
  artifactId: string;
  artifactVersion: string;
  workspaceId?: string;
  environmentId: string;
}) {
  return request<EnvironmentValueStatus[]>(`/artifact-values${query(input)}`);
}
export function saveArtifactEnvironmentValue(input: {
  artifactKind: EnvironmentArtifactKind;
  artifactId: string;
  artifactVersion: string;
  workspaceId?: string;
  environmentId: string;
  key: string;
  value: string;
  expectedRevision: number;
}) {
  return request<EnvironmentValueStatus>("/artifact-values/save", { method: "POST", body: JSON.stringify(input) });
}
export function previewArtifactEnvironment(input: {
  artifactKind: EnvironmentArtifactKind;
  artifactId: string;
  artifactVersion: string;
  workspaceId?: string;
  environmentId: string;
}) {
  return request<ArtifactEnvironmentPreview>("/preview", { method: "POST", body: JSON.stringify(input) });
}
export function listArtifactEnvironmentTemplateReleases(input: {
  artifactKind: EnvironmentArtifactKind;
  artifactId: string;
  artifactVersion: string;
  workspaceId?: string;
}) {
  return request<ArtifactEnvironmentTemplateRelease[]>(`/template-releases${query(input)}`);
}
function normalizeTemplate(
  value:
    | ArtifactEnvironmentTemplate
    | {
        artifact: { kind: EnvironmentArtifactKind; id: string; version: string };
        content: unknown;
        platformKeys: string[];
        ownKeys: string[];
        revision: number;
        updatedAt: string;
      },
): ArtifactEnvironmentTemplate {
  if ("artifactKind" in value) return value;
  return {
    artifactKind: value.artifact.kind,
    artifactId: value.artifact.id,
    artifactVersion: value.artifact.version,
    content: value.content,
    platformKeys: value.platformKeys,
    ownKeys: value.ownKeys,
    revision: value.revision,
    updatedAt: value.updatedAt,
  };
}

/** 环境只写实际值；读取保留历史引用。敏感值读取时省略value，省略写入可保留原值。 */
export type EnvironmentVariableBinding = { kind: "literal"; value?: string; secret?: boolean } | { kind: "envRef"; key: string };
export interface EnvironmentVariable {
  key: string;
  binding: EnvironmentVariableBinding;
  secret: boolean;
  allowedHosts?: string[];
  allowedEmployeeIds?: string[];
  employeeAllowlistSet?: boolean;
  configured: boolean;
  revision: number;
  updatedAt?: string;
  legacy?: boolean;
  resolution: { status: "resolved" | "missing" | "cycle"; secret: boolean; missingKeys: string[] };
}
export interface EnvironmentVariableDraft {
  savedValueAvailable?: boolean;
  updatedAt?: string;
  rowId: string;
  key: string;
  binding: EnvironmentVariableBinding;
  secret: boolean;
  allowedHostsText?: string;
  revision: number;
}
export function getPersonalLogicalEnvironment() {
  return request<LogicalEnvironment>("/personal-environment");
}
export function listEnvironmentVariables(environmentId: string) {
  return request<EnvironmentVariable[]>(`/variables${query({ environmentId })}`);
}
export function saveEnvironmentVariable(input: {
  environmentId: string;
  key: string;
  binding: Extract<EnvironmentVariableBinding, { kind: "literal" }>;
  secret: boolean;
  allowedHosts?: string[];
  allowedEmployeeIds?: string[];
  expectedRevision: number;
}) {
  return request<EnvironmentVariable>("/variables/save", { method: "POST", body: JSON.stringify(input) });
}
export function deleteEnvironmentVariable(input: { environmentId: string; key: string; expectedRevision: number }) {
  return request<{ key: string }>("/variables/delete", { method: "POST", body: JSON.stringify(input) });
}
export async function ensureWorkspaceDefaultEnvironment(
  workspaceId: string,
  defaults?: { name?: string; description?: string },
): Promise<LogicalEnvironment> {
  const envs = await listLogicalEnvironments(workspaceId);
  const found = envs.find((item) => item.workspaceId === workspaceId && !item.ownerUserId);
  if (found) return found;
  return saveLogicalEnvironment({
    environment: {
      workspaceId,
      scope: "workspace",
      name: defaults?.name ?? "default",
      description: defaults?.description ?? "",
    },
    expectedRevision: 0,
  });
}
