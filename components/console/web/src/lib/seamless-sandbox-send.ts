import {
  ensureCloudSandboxReadySharedWithTransport,
  useCloudSandboxWakeActive,
  withCloudSandboxAutoWakeCore,
  type SandboxWakeTransport,
} from "./cloud-sandbox-wake";
import type { ExecutionEnvironment } from "./execution-environment";
import * as httpApi from "./http-api";
import type { DevelopmentEnvironment } from "./types";

// 延迟读取导出函数，避免仅局部 mock `http-api` 的测试文件在模块加载阶段因缺少未测导出而报错。
const defaultTransport: SandboxWakeTransport = {
  listDevelopmentEnvironments: () => httpApi.listDevelopmentEnvironments(),
  createDevelopmentEnvironment: (input) => httpApi.createDevelopmentEnvironment(input),
  startDevelopmentEnvironment: (id) => httpApi.startDevelopmentEnvironment(id),
  getSandboxRuntimeOptions: () => httpApi.getSandboxRuntimeOptions(),
};

export { useCloudSandboxWakeActive };

/** 仅当冷态首轮请求显式依赖在线文件/仓库/成员招募或文件上传时，等待个人沙箱创建或启动至 ready。 */
export function ensureCloudSandboxReadyForPreparation(
  current: DevelopmentEnvironment | undefined,
  onUpdated: () => Promise<unknown> | void,
  signal?: AbortSignal,
  workspaceId?: string,
): Promise<DevelopmentEnvironment | undefined> {
  return ensureCloudSandboxReadySharedWithTransport(defaultTransport, {
    current,
    hasCurrent: current !== undefined,
    onUpdated,
    signal,
    workspaceId,
  });
}

/** 在个人云电脑休眠或唤醒中时，为显式用户写操作自动拉起沙箱并待就绪后重试。 */
export function runWithCloudSandboxWake<T>(
  run: () => Promise<T>,
  options?: { environment?: ExecutionEnvironment; workspaceId?: string; signal?: AbortSignal },
): Promise<T> {
  return withCloudSandboxAutoWakeCore(run, defaultTransport, options);
}
