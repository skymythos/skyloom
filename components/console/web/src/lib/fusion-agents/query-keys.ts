// Fusion Agents 的查询键、缓存时间和写入通知。页面查询和 HTTP 实现共用这里的定义。
import type { FlowDefinition } from "./contract";

/** 页面查询和 HTTP 实现内部缓存使用的键。键前面还有 ["fusion-agents", 工作区]。 */
export type AgentsKey =
  | "environments" | "capabilities" | "im-groups" | "delivery-targets" | "members"
  | "flows" | "flow" | "definition" | "revision" | "trigger" | "schedule-preview"
  | "event-connectors" | "connector-event-catalog"
  | "runs" | "run" | "waits";

const MINUTE = 60_000;

/**
 * 数据在多长时间内不重新读取。
 * 冻结版本不会变化；试运行的草稿按运行的草稿版本缓存，编排写入后失效；定时预览只取决于 Cron 和时区；模型、成员、IM 群和应用市场很少变化；
 * 编排和环境由本客户端写入后主动失效；运行和待办总是重新读取。
 */
export const STALE_MS: Record<AgentsKey, number> = {
  revision: Infinity, definition: Infinity, "schedule-preview": Infinity,
  members: 5 * MINUTE, "im-groups": 5 * MINUTE, "delivery-targets": 5 * MINUTE, "capabilities": 5 * MINUTE,
  "event-connectors": 0, "connector-event-catalog": 5 * MINUTE,
  environments: 30_000, flows: 30_000, flow: 30_000, trigger: 30_000,
  runs: 0, run: 0, waits: 0,
};

/** 不再使用的数据保留多久。冻结版本不会变化，一直保留；其他键使用 QueryClient 的默认值。 */
export const GC_MS: Partial<Record<AgentsKey, number>> = { revision: Infinity };

/**
 * 本客户端写入后的通知。keys 是受影响的数据；provider 只让这些键失效。
 * flow 是写入方已经知道的最新编排，provider 直接写入缓存，不重新读取它。
 * removedFlowId 是已删除的编排，provider 移除它的缓存。
 * lazy 为 true 时只标记失效，不立即重新读取：调用方马上离开当前页面。
 * stale 中的键也受影响，但只标记失效，下次使用时再读取。
 */
export interface DataChange {
  keys: readonly AgentsKey[];
  flow?: FlowDefinition;
  removedFlowId?: string;
  lazy?: boolean;
  stale?: readonly AgentsKey[];
}

/** 保存、发布、暂停、恢复运行、删除、复制和新建编排。 */
export const FLOW_KEYS = ["flows", "flow", "definition"] as const satisfies readonly AgentsKey[];
/**
 * 编排写入后，环境列表中的使用方（流程列表的环境列和环境页的“在用”）可能变化。
 * 编辑页一直使用环境列表，所以只标记失效，不在每次自动保存后重新读取；回到列表或环境页时再读取。
 */
export const FLOW_STALE_KEYS = ["environments"] as const satisfies readonly AgentsKey[];
/** 发布：触发入口取自已发布的版本，一起失效。 */
export const PUBLISH_KEYS = [...FLOW_KEYS] as const satisfies readonly AgentsKey[];
/** 发起运行。 */
export const RUN_KEYS = ["runs", "run"] as const satisfies readonly AgentsKey[];
/** 取消运行：相关的待办一起关闭。 */
export const CANCEL_KEYS = ["runs", "run", "waits"] as const satisfies readonly AgentsKey[];
/** 发起和取消运行后，流程列表的最近一次运行会变化。列表通常不在当前页面，只标记失效。 */
export const RUN_STALE_KEYS = ["flows"] as const satisfies readonly AgentsKey[];
/** 处理待办。 */
export const WAIT_KEYS = ["waits", "run"] as const satisfies readonly AgentsKey[];
/** 新建、保存和删除环境。 */
export const ENVIRONMENT_KEYS = ["environments"] as const satisfies readonly AgentsKey[];

/**
 * HTTP 实现读取可以复用的数据时使用的缓存。key 不带工作区前缀。
 * staleTime 内再次读取同一个键时返回缓存，不发请求；同时进行的读取只发一次请求。
 */
export interface ReadCache {
  read<T>(key: readonly [AgentsKey, ...string[]], load: () => Promise<T>, staleTime: number): Promise<T>;
}

/** 不缓存：每次都直接读取。测试和没有 QueryClient 的调用方使用它。 */
export const DIRECT_READ: ReadCache = { read: (_key, load) => load() };

/** 运行结束后不再变化。 */
export function isRunFinished(status: string | undefined): boolean {
  return status === "succeeded" || status === "failed" || status === "canceled";
}
