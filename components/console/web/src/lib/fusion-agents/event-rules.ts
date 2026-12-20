// Connector 事件触发的纯函数：可选的 Connector、事件目录分组和参数映射。
// 事件类型和字段都来自服务端目录（GET /api/v1/connector-events/catalog），页面不维护副本。
import type { ConnectorEventCatalog } from "../../api/generated/models";
import type { ConnectorEventField } from "../../api/generated/models";
import type { ConnectorEventType } from "../../api/generated/models";
import type { MessageKey } from "../i18n";
import type { EventConnector } from "./contract";

export function githubRepositoryName(raw: string): string | undefined {
  try {
    const url = new URL(raw);
    if (url.protocol !== "https:" || url.host !== "github.com" || url.username || url.password || url.search || url.hash || url.pathname.includes("%")) return undefined;
    const parts = url.pathname.replace(/\.git$/, "").replace(/^\/+|\/+$/g, "").split("/");
    return parts.length === 2 && parts.every(part => part && !/[\\\s]/.test(part)) ? parts.join("/") : undefined;
  } catch { return undefined; }
}

/** 事件目录支持的 provider。顺序决定 Connector 选项的顺序。 */
export const EVENT_PROVIDERS = ["github", "linear", "jira"] as const;
export type EventProvider = (typeof EVENT_PROVIDERS)[number];
/** 没有 Connector 或无法解析 provider 时使用的回退。 */
const EVENT_PROVIDER: EventProvider = "github";

/** provider 的显示名称；目录新增 provider 时补这里和文案。 */
export const EVENT_PROVIDER_LABEL_KEY: Readonly<Record<EventProvider, MessageKey>> = {
  github: "agents.flows.eventProviderGithub",
  linear: "agents.flows.eventProviderLinear",
  jira: "agents.flows.eventProviderJira",
};

export function isEventProvider(provider: string): provider is EventProvider {
  return (EVENT_PROVIDERS as readonly string[]).includes(provider);
}

/** 支持的事件来源按 provider 排序，保留服务端就绪状态和未就绪条目供界面解释。 */
export function eventConnectors(connectors: readonly EventConnector[]): EventConnector[] {
  const rank = new Map(EVENT_PROVIDERS.map((provider, index) => [provider, index]));
  return connectors
    .filter((connector) => isEventProvider(connector.provider))
    .sort((left, right) => (rank.get(left.provider as EventProvider) ?? EVENT_PROVIDERS.length) - (rank.get(right.provider as EventProvider) ?? EVENT_PROVIDERS.length));
}

/**
 * Connector 当前对应的 provider：优先 Connector 本身；Connector 已被删除/停用时
 * 回退到已保存事件类型的前缀，以保留旧订阅的来源语义。
 */
export function eventProvider(connectorProvider: string | undefined, eventTypes: readonly string[]): EventProvider {
  if (connectorProvider && isEventProvider(connectorProvider)) return connectorProvider;
  const prefix = eventTypes[0]?.split(".")[0];
  return prefix && isEventProvider(prefix) ? prefix : EVENT_PROVIDER;
}

/**
 * 事件类型的 family：
 * - github.pull_request.opened / linear.issue.create → 第二段（pull_request / issue）；
 * - jira.issue_created → 去掉动作后缀（issue）。
 */
export function eventFamily(eventType: string): string {
  const parts = eventType.split(".");
  if (parts.length >= 3) return parts[1] ?? eventType;
  const second = parts[1] ?? eventType;
  return second.replace(/_(?:created|updated|deleted)$/, "") || second;
}

/** 按 family 分组，保持目录里的顺序。 */
export function groupEventTypes(events: ConnectorEventType[]): { family: string; events: ConnectorEventType[] }[] {
  const groups = new Map<string, ConnectorEventType[]>();
  for (const event of events) {
    const family = eventFamily(event.type);
    groups.set(family, [...(groups.get(family) ?? []), event]);
  }
  return [...groups].map(([family, items]) => ({ family, events: items }));
}

/** 目录里某个 provider 的事件类型；provider 不在目录里时为空。 */
export function catalogEvents(catalog: ConnectorEventCatalog | undefined, provider: string): ConnectorEventType[] {
  return catalog?.providers.find((item) => item.provider === provider)?.events ?? [];
}

/** 按事件类型全文过滤，忽略大小写和两端空白。搜索为空时返回全部。 */
export function filterEventTypes(events: ConnectorEventType[], query: string): ConnectorEventType[] {
  const needle = query.trim().toLocaleLowerCase();
  return needle ? events.filter((event) => event.type.toLocaleLowerCase().includes(needle)) : events;
}

/**
 * 所选事件类型可以映射的扁平字段，按目录顺序去重。
 * 映射的值是事件 data 的键名，所以同名字段只出现一次。
 */
export function eventMappingFields(events: ConnectorEventType[], selected: string[]): ConnectorEventField[] {
  const chosen = new Set(selected);
  const fields = new Map<string, ConnectorEventField>();
  for (const event of events) {
    if (!chosen.has(event.type)) continue;
    for (const field of event.fields) if (!fields.has(field.name)) fields.set(field.name, field);
  }
  return [...fields.values()];
}

/** 事件字段与流程参数同名的自动映射。已有选择保留，只补上还没有映射的同名字段。 */
export function sameNameMapping(fields: ConnectorEventField[], parameters: readonly { name: string }[], current: Readonly<Record<string, string>> = {}): Record<string, string> {
  const names = new Set(fields.map((field) => field.name));
  const mapping = { ...current };
  for (const parameter of parameters) if (names.has(parameter.name) && !mapping[parameter.name]) mapping[parameter.name] = parameter.name;
  return mapping;
}

/** 把参数映射整理成只含已选择项的对象；空值丢弃，保存时 formatEventMapping 会再清理一次。 */
export function withoutEmptyMapping(mapping: Readonly<Record<string, string>>): Record<string, string> {
  return Object.fromEntries(Object.entries(mapping).filter(([parameter, field]) => parameter && field));
}
