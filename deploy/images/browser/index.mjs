import { readFile } from "node:fs/promises";
import { homedir } from "node:os";
import { join } from "node:path";
import { chromium as nativeChromium, devices, selectors, request, errors } from "./node_modules/playwright/index.mjs";

export { devices, selectors, request, errors };

// 所有受管连接共用 Sandbox 监督的浏览器进程；每次调用仍创建独立 BrowserContext。
// browser.close() 断开本次连接，停止功能时由运行时终止整个服务及其子进程。
async function readFeatureState() {
  const root = process.env.FUSION_RUNTIME_FEATURE_ROOT ?? join(homedir(), ".fusion/runtime-features/browser");
  let state, connection;
  try {
    state = JSON.parse(await readFile(join(root, "state.json"), "utf8"));
    connection = JSON.parse(await readFile(join(root, "connection.json"), "utf8"));
  } catch {
    throw new Error("浏览器功能尚未运行，请在 Sandbox → 附加功能中启用；任务脚本可使用 fusion-harness browser serve。");
  }
  if (state.status?.state !== "running") throw new Error("浏览器功能已停止，请在 Sandbox → 附加功能中启动。");
  const endpoint = new URL(connection.wsEndpoint);
  if (endpoint.protocol !== "ws:" || endpoint.hostname !== "127.0.0.1") throw new Error("浏览器连接信息无效，请重新启动浏览器功能。");
  return { mode: state.status?.mode === "headed" ? "headed" : "headless", connection };
}

async function connect(options = {}) {
  const { connection } = await readFeatureState();
  return nativeChromium.connectOverCDP(connection.wsEndpoint, { timeout: options.timeout ?? 15_000 });
}

export const chromium = {
  name: () => "chromium",
  async launch(options = {}) {
    const supported = new Set(["channel", "headless", "timeout"]);
    const { mode } = await readFeatureState();
    if (Object.keys(options).some((key) => !supported.has(key)) || (options.channel && options.channel !== "chromium")) {
      throw new Error("受管浏览器不支持这些启动参数；通过 newContext 配置视口、语言和会话。");
    }
    // 显示模式由 Sandbox 功能状态决定；headless:false 只在有头模式已开启时可用。
    if (options.headless === false && mode !== "headed") {
      throw new Error("当前浏览器为无头模式；请在 Sandbox → 附加功能中开启有头模式后重试。");
    }
    return connect(options);
  },
};
