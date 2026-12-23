// 运行环境的 HTTP 实现，接入 environment-config。
// 列表读取 environments 和 environments/details；编排按所选能力补读资产配置状态。
// 保存时环境变量的期望版本号来自列表读到的详情，保存后用已知数据组成返回的环境，不再读取。
import { variableDraftIssues } from "../environment-variable-draft";
import { saveEnvironmentVariableDrafts, EnvironmentVariableSaveError } from "../environment-variable-save";
import type { EnvironmentVariable } from "../environment-config-api";
import { displayTime } from "./time";
import { environmentConfigEnvironmentDetailList } from "../../api/generated/environment-config/environment-config";
import type { EnvironmentDetails, EnvironmentUser } from "../../api/generated/models";
import {
  deleteLogicalEnvironment,
  listLogicalEnvironments,
  listPlatformEnvironmentValues,
  saveLogicalEnvironment,
  savePlatformEnvironmentValue,
  listArtifactEnvironmentValues,
  saveArtifactEnvironmentValue,
  type EnvironmentValueStatus,
  type LogicalEnvironment,
} from "../environment-config-api";
import { translate, type ConsoleLocale, type MessageKey, type MessageValues } from "../i18n";
import { LocalizedError } from "../i18n-errors";
import type { Capability, EnvironmentInput, RunEnvironment } from "./contract";
import { parseCapabilityRef } from "./capability-ref";

type Usage = RunEnvironment["usedBy"][number];
type Details = Omit<EnvironmentDetails, "variables"> & { variables?: EnvironmentVariable[] };

/** 页面当前语言。API 层没有 React 上下文，写入默认名称等内容时按它选择语言。 */
export function contentLocale(): ConsoleLocale {
  return typeof document !== "undefined" && document.documentElement.lang === "en" ? "en" : "zh-CN";
}

/**
 * 带翻译键的 Fusion Agents 错误。页面用 formatTranslatedError 按当前语言显示；
 * message 是创建时语言的译文，只供还在读 message 的旧调用方使用。
 */
export class AgentsError extends LocalizedError {
  constructor(messageKey: MessageKey, values: MessageValues = {}, options?: ErrorOptions) {
    super(messageKey, values, options);
    this.name = "AgentsError";
    this.message = translate(contentLocale(), messageKey, values);
  }
}

export class EnvironmentSaveIncompleteError extends AgentsError {
  constructor(
    readonly environment: RunEnvironment,
    readonly written: EnvironmentVariable[],
    cause: unknown,
  ) {
    super("environment.bindings.partialSave", {}, { cause });
    this.name = "EnvironmentSaveIncompleteError";
  }
}

/** 有流程在用环境时，服务端拒绝删除。users 是这些使用方。 */
export class EnvironmentInUseError extends AgentsError {
  constructor(readonly users: Usage[]) {
    super("agents.environments.error.inUse");
    this.name = "EnvironmentInUseError";
  }
}

/** 保存时环境的版本号已变化。页面据此重新读取环境。 */
export class EnvironmentConflictError extends AgentsError {
  constructor() {
    super("agents.environments.changedElsewhere");
    this.name = "EnvironmentConflictError";
  }
}

const MESSAGES: Record<string, MessageKey> = {
  "environment_config.forbidden": "agents.environments.error.forbidden",
  "environment_config.not_found": "agents.environments.error.notFound",
  "environment_config.capability_not_found": "agents.environments.error.capabilityNotFound",
  "environment_config.invalid": "agents.environments.error.invalid",
};

/** 服务端错误转换为带翻译键的错误。environment.in_use 带使用方。 */
export function environmentError(error: unknown): unknown {
  const { code, data } = (error ?? {}) as { code?: unknown; data?: unknown };
  if (typeof code !== "string") return error;
  if (code === "environment_config.revision_conflict") return new EnvironmentConflictError();
  if (code === "environment.in_use")
    return new EnvironmentInUseError(((data as { users?: EnvironmentUser[] } | undefined)?.users ?? []).map(usage));
  return MESSAGES[code] ? new AgentsError(MESSAGES[code], {}, { cause: error }) : error;
}

/** 助手也算使用方，名称原样显示。 */
function usage(user: EnvironmentUser): Usage {
  return { flowId: user.id, flowName: user.name, valueKeys: [], capabilities: [] };
}

/** 只返回已配置的环境变量。updatedAt 只显示到分钟，没有时间时为空。资产配置不在这里读取。 */
export function runEnvironment(
  env: LogicalEnvironment,
  values: EnvironmentValueStatus[],
  users: EnvironmentUser[],
  variables?: EnvironmentVariable[],
): RunEnvironment {
  return {
    id: env.id,
    name: env.name,
    description: env.description ?? "",
    ...(env.runtimeImageId ? { runtimeImageId: env.runtimeImageId } : {}),
    revision: env.revision,
    scope: env.scope ?? (env.workspaceId ? "workspace" : "platform"),
    workspaceId: env.workspaceId,
    availableCapabilities: env.capabilities,
    capabilitiesConfigured: env.capabilitiesConfigured,
    ownerUserId: env.ownerUserId,
    variables,
    values: [
      ...values
        .filter((v) => v.configured && !variables?.some((variable) => variable.key === v.key))
        .map((v) => ({ key: v.key, updatedAt: displayTime(v.updatedAt) })),
      ...(variables ?? [])
        .filter((v) => v.resolution.status === "resolved")
        .map((v) => ({ key: v.key, updatedAt: displayTime(v.updatedAt) })),
    ],
    assetValues: [],
    usedBy: users.map(usage),
  };
}

async function attempt<T>(work: Promise<T>): Promise<T> {
  try {
    return await work;
  } catch (error) {
    throw environmentError(error);
  }
}

export class HttpEnvironments {
  /** 最近一次读取的环境。保存和删除用它的版本号作为期望版本。 */
  private readonly loaded = new Map<string, LogicalEnvironment>();
  /** 最近一次读取的环境变量状态和使用方。保存环境变量用它的版本号作为期望版本。 */
  private readonly loadedDetails = new Map<string, Details>();

  constructor(private readonly workspaceId: string) {}

  /** 读取变量状态与当前能力的专属配置；失败时保留错误。 */
  async list(capabilities: Capability[] = []): Promise<RunEnvironment[]> {
    const [envs, details] = await Promise.all([this.read(), this.details()]);
    this.loadedDetails.clear();
    for (const [id, detail] of details) this.loadedDetails.set(id, detail);
    return Promise.all(
      envs.map(async (env) => {
        const result = runEnvironment(
          env,
          details.get(env.id)?.values ?? [],
          details.get(env.id)?.users ?? [],
          details.get(env.id)?.variables,
        );
        const assets = capabilities.filter((c) => c.template?.ownKeys.length);
        result.assetValues = (
          await Promise.all(
            assets.map(async (c) => {
              const statuses = await attempt(listArtifactEnvironmentValues(this.assetRequest(env.id, c.id)));
              return statuses
                .filter((v) => v.configured)
                .map((v) => ({ capabilityId: c.id, key: v.key, updatedAt: displayTime(v.updatedAt) }));
            }),
          )
        ).flat();
        return result;
      }),
    );
  }

  private assetRequest(environmentId: string, raw: string) {
    const ref = parseCapabilityRef(raw);
    if (!ref || ref.kind === "cli") throw new AgentsError("agents.environments.error.invalid");
    return { environmentId, artifactKind: ref.kind, artifactId: ref.assetId, artifactVersion: ref.version, workspaceId: this.workspaceId };
  }

  private async saveAssetValues(environmentId: string, values: EnvironmentInput["assetValues"]) {
    return (
      await Promise.all(
        [...new Set(values.map((v) => v.capabilityId))].map(async (raw) => {
          const statuses = await attempt(listArtifactEnvironmentValues(this.assetRequest(environmentId, raw)));
          const writes = await Promise.all(
            values
              .filter((v) => v.capabilityId === raw && v.value)
              .map((v) =>
                attempt(
                  saveArtifactEnvironmentValue({
                    ...this.assetRequest(environmentId, raw),
                    key: v.key,
                    value: v.value!,
                    expectedRevision: statuses.find((s) => s.key === v.key)?.revision ?? 0,
                  }),
                ),
              ),
          );
          const next = [...statuses.filter((s) => !writes.some((w) => w.key === s.key)), ...writes];
          return next.filter((v) => v.configured).map((v) => ({ capabilityId: raw, key: v.key, updatedAt: displayTime(v.updatedAt) }));
        }),
      )
    ).flat();
  }

  create(input: EnvironmentInput): Promise<RunEnvironment> {
    return this.save(null, input);
  }

  async update(id: string, input: EnvironmentInput): Promise<RunEnvironment> {
    try {
      return await this.save(await this.current(id), input);
    } catch (error) {
      if (error instanceof EnvironmentConflictError) this.forget(id);
      throw error;
    }
  }

  async remove(id: string): Promise<void> {
    const env = await this.current(id);
    await attempt(deleteLogicalEnvironment({ environmentId: id, expectedRevision: env.revision }));
    this.forget(id);
  }

  private forget(id: string) {
    this.loaded.delete(id);
    this.loadedDetails.delete(id);
  }

  private async read(): Promise<LogicalEnvironment[]> {
    const envs = (await attempt(listLogicalEnvironments(this.workspaceId))) ?? [];
    for (const env of envs) this.loaded.set(env.id, env);
    return envs;
  }

  /** 读取失败保留错误，不能把未知状态当成缺少变量。 */
  private async details(): Promise<Map<string, Details>> {
    const reply = await environmentConfigEnvironmentDetailList({ workspaceId: this.workspaceId });
    return new Map(
      (reply.data ?? []).map((d) => [
        d.environmentId,
        {
          ...d,
          variables: d.variables?.map((variable) => ({
            ...variable,
            binding:
              variable.binding.kind === "envRef"
                ? { kind: "envRef" as const, key: variable.binding.key! }
                : { kind: "literal" as const, value: variable.binding.value, secret: variable.binding.secret },
          })),
        },
      ]),
    );
  }

  private async current(id: string): Promise<LogicalEnvironment> {
    const env = this.loaded.get(id) ?? (await this.read()).find((e) => e.id === id);
    if (!env) throw new AgentsError("agents.environments.error.notFound");
    return env;
  }

  /**
   * 先保存环境，再并行写入填了新值的环境变量。修改时保留环境已有的指令；能力清单只在明确编辑时写入。
   * 返回的环境由已知数据组成：保存结果、列表读到的使用方和环境变量状态，加上这次写入的环境变量。
   */
  private async save(current: LogicalEnvironment | null, input: EnvironmentInput): Promise<RunEnvironment> {
    if (input.variables) {
      const issues = variableDraftIssues(input.variables, current ? this.loadedDetails.get(current.id)?.variables : []);
      if (issues.length) throw new AgentsError(issues[0].key, issues[0].values);
    }
    const runtimeImageId = input.runtimeImageId !== undefined ? input.runtimeImageId.trim() : current?.runtimeImageId;
    const environment = {
      id: current?.id,
      workspaceId: current ? (current.workspaceId ?? "") : this.workspaceId,
      name: input.name.trim(),
      description: input.description.trim(),
      ...(runtimeImageId !== undefined ? { runtimeImageId } : {}),
      instructions: current?.instructions,
      capabilities: input.capabilities,
    };
    const saved = await attempt(saveLogicalEnvironment({ environment, expectedRevision: current?.revision ?? 0 }));
    this.loaded.set(saved.id, saved);
    if (input.variables) return this.saveTypedVariables(saved, input);
    const statuses = current ? await this.valueStatuses(saved.id) : [];
    const written = await Promise.all(
      input.values
        .filter((v): v is { key: string; value: string } => Boolean(v.value))
        .map(({ key, value }) => {
          const expectedRevision = statuses.find((s) => s.key === key)?.revision ?? 0;
          return attempt(savePlatformEnvironmentValue({ environmentId: saved.id, key, value, expectedRevision }));
        }),
    );
    const values = [...statuses.filter((s) => !written.some((w) => w.key === s.key)), ...written];
    const users = this.loadedDetails.get(saved.id)?.users ?? [];
    this.loadedDetails.set(saved.id, { environmentId: saved.id, values, users });
    const result = runEnvironment(saved, values, users);
    result.assetValues = await this.saveAssetValues(saved.id, input.assetValues);
    return result;
  }

  private async saveTypedVariables(saved: LogicalEnvironment, input: EnvironmentInput): Promise<RunEnvironment> {
    const detail = this.loadedDetails.get(saved.id);
    const previous = detail?.variables ?? [];
    let variables = previous;
    const written: EnvironmentVariable[] = [];
    try {
      variables = await saveEnvironmentVariableDrafts(saved.id, input.variables!, previous, (variable) => written.push(variable));
      this.loadedDetails.set(saved.id, { environmentId: saved.id, values: detail?.values ?? [], users: detail?.users ?? [], variables });
      const result = runEnvironment(saved, detail?.values ?? [], detail?.users ?? [], variables);
      result.assetValues = await this.saveAssetValues(saved.id, input.assetValues);
      return result;
    } catch (error) {
      if (error instanceof EnvironmentVariableSaveError) {
        const environment = runEnvironment(saved, detail?.values ?? [], detail?.users ?? [], error.variables);
        this.loadedDetails.set(saved.id, {
          environmentId: saved.id,
          values: detail?.values ?? [],
          users: detail?.users ?? [],
          variables: error.variables,
        });
        throw new EnvironmentSaveIncompleteError(environment, error.written, error.cause);
      }
      throw new EnvironmentSaveIncompleteError(runEnvironment(saved, detail?.values ?? [], detail?.users ?? [], variables), written, error);
    }
  }

  /** 环境变量的状态和版本号。列表读到过详情时直接使用，否则读取一次。 */
  private async valueStatuses(id: string): Promise<EnvironmentValueStatus[]> {
    return this.loadedDetails.get(id)?.values ?? (await attempt(listPlatformEnvironmentValues(id))) ?? [];
  }
}
