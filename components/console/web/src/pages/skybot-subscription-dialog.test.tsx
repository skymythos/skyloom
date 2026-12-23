// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { createRef } from "react";
import { afterEach, expect, it, vi } from "vitest";
import type { SkybotSubscriptionStatus } from "../api/generated/models";
import { type SubscriptionProvider } from "../lib/skybot-subscriptions";
import { SkybotSubscriptionDialog } from "./skybot-subscription-dialog";

afterEach(async () => {
  cleanup();
  await act(async () => { await new Promise<void>(resolve => setTimeout(resolve, 0)); });
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

const userId = "u1";
const workspace = "w1";
const environmentId = "my-env";
const urls = {
  openai: "https://auth.openai.com/api/accounts/authorize?client_id=dynamic_agent_client&code_challenge=cc&code_challenge_method=S256&nonce=nn&redirect_uri=http%3A%2F%2F127.0.0.1%3A1455%2Fauth%2Fcallback&response_type=code&state=sample",
  claude: "https://claude.com/cai/oauth/authorize?state=sample",
  qwen: "https://chat.qwen.ai/authorize?code=ABCD",
  agy: "https://accounts.google.com/o/oauth2/v2/auth?client_id=agy&redirect_uri=http%3A%2F%2F127.0.0.1%3A43123%2Foauth2callback&response_type=code&state=sample",
};
const validCallbacks = {
  openai: "http://127.0.0.1:1455/auth/callback?code=openai-code&state=sample",
  claude: "http://localhost:43210/callback?code=claude-code&state=sample",
  agy: "http://127.0.0.1:43123/oauth2callback?code=agy-code&state=sample",
} as const;
const labels = { openai: "OpenAI", claude: "Claude", qwen: "Qwen", agy: "Antigravity" };
const subscriptionRoute = `/api/v1/workspaces/${workspace}/skybot/subscriptions/`;

const reply = (data: unknown) => new Response(JSON.stringify({ code: "ok", data }), { status: 200, headers: { "Content-Type": "application/json" } });
const requestBody = (init?: RequestInit) => JSON.parse(String(init?.body));

function setup(options: { providerURL?: string; foreignEnvironment?: boolean; stoppedEnvironment?: boolean; callbackError?: boolean } = {}) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } });
  const deepSeek = { gatewayId: "personal-deepseek", configured: false, revision: 0 };
  const keys = [deepSeek, { gatewayId: "personal-openai", configured: true, revision: 2 }];
  const subscriptionStates: Record<SubscriptionProvider, SkybotSubscriptionStatus["state"]> = { openai: "signed_out", claude: "signed_out", qwen: "signed_out", agy: "signed_out" };
  const stopped = Boolean(options.stoppedEnvironment);
  const environment = { id: environmentId, ownerId: options.foreignEnvironment ? "other-user" : userId, generation: stopped ? 6 : 7, desiredState: stopped ? "stopped" : "running", status: stopped ? "stopped" : "running", ready: !stopped };
  let releaseLogin: (() => void) | undefined;
  let postponeLogin = false;
  let failCallback = Boolean(options.callbackError);
  const delayLogin = () => { postponeLogin = true; };
  const open = vi.fn();
  const writeText = vi.fn(async () => {});
  const readText = vi.fn(async () => "");
  vi.stubGlobal("open", open);
  Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText, readText } });

  const fetcher = vi.fn(async (path: RequestInfo | URL, init?: RequestInit) => {
    const url = String(path);
    if (url.includes("/personal-model-keys/")) {
      if (url.endsWith("/status")) return reply(keys);
      expect(new Headers(init?.headers).get("Idempotency-Key")).toBeTruthy();
      expect(requestBody(init).expectedRevision).toBe(deepSeek.revision);
      deepSeek.configured = url.endsWith("/set");
      deepSeek.revision++;
      return reply(deepSeek);
    }
    if (url === "/api/v1/development-environment/list") return reply([environment]);
    if (url === "/api/v1/development-environment/start") {
      expect(requestBody(init)).toEqual({ id: environmentId });
      Object.assign(environment, { generation: 7, desiredState: "running", status: "running", ready: true });
      return reply(environment);
    }
    if (url.startsWith(subscriptionRoute)) {
      const [provider, action] = url.slice(subscriptionRoute.length).split("/") as [SubscriptionProvider, string | undefined];
      if (action === "login") {
        if (postponeLogin) await new Promise<void>(resolve => { releaseLogin = resolve; });
        subscriptionStates[provider] = "pending";
      } else if (action === "callback") {
        if (failCallback) {
          return new Response(JSON.stringify({ code: "invalid_argument", message: "回调地址校验失败" }), {
            status: 400, headers: { "Content-Type": "application/json" },
          });
        }
        subscriptionStates[provider] = "connected";
      } else if (action === "cancel" && subscriptionStates[provider] === "pending" || init?.method === "DELETE") {
        subscriptionStates[provider] = "signed_out";
      }
      const state = subscriptionStates[provider];
      return reply({ provider, state, ...(state === "pending" && {
        authorizationUrl: options.providerURL ?? urls[provider], ...(provider === "qwen" && { userCode: "ABCD" }),
      }) });
    }
    throw new Error(`Unexpected request: ${url}`);
  });
  vi.stubGlobal("fetch", fetcher);
  const onOpenCodex = vi.fn();
  const onOpenClaude = vi.fn();
  const onOpenQwen = vi.fn();
  const onOpenAgy = vi.fn();
  render(<QueryClientProvider client={client}><SkybotSubscriptionDialog workspaceId={workspace} userId={userId} onClose={vi.fn()}
    onOpenCodex={onOpenCodex} onOpenClaude={onOpenClaude} onOpenQwen={onOpenQwen} onOpenAgy={onOpenAgy} fallbackFocusRef={createRef()} /></QueryClientProvider>);
  return {
    fetcher, open, writeText, readText, subscriptionStates, onOpenCodex, onOpenClaude, onOpenQwen, onOpenAgy,
    delayLogin, finishLogin: () => releaseLogin?.(),
    setCallbackError: (value: boolean) => { failCallback = value; },
  };
}

const action = (label: string) => screen.findByRole("button", { name: label }, { timeout: 3_500 });
const requestTo = (fetcher: ReturnType<typeof setup>["fetcher"], path: string) => fetcher.mock.calls.find(([url]) => String(url).endsWith(path));

it("仅为 DeepSeek 保存、更新和移除 API Key，旧 OpenAI Key 不视为订阅", async () => {
  const { fetcher } = setup();
  expect(await within(screen.getByRole("group", { name: "OpenAI" })).findByText("未授权")).toBeTruthy();
  expect(screen.queryByLabelText("API Key", { exact: true })).toBeNull();
  fireEvent.click(await action("配置 DeepSeek"));
  const key = await screen.findByLabelText("API Key", { exact: true });
  expect(key.getAttribute("type")).toBe("password");
  expect(screen.getByRole("link", { name: "获取 DeepSeek API Key" }).getAttribute("href")).toBe("https://platform.deepseek.com/api_keys");
  fireEvent.change(key, { target: { value: "sk-sample-test-key" } });
  fireEvent.click(await action("保存 API Key"));
  await screen.findByText("已配置", { exact: true });
  expect(key).toHaveProperty("value", "");
  expect(requestBody(requestTo(fetcher, "/set")?.[1])).toEqual({ gatewayId: "personal-deepseek", apiKey: "sk-sample-test-key", expectedRevision: 0 });
  fireEvent.change(key, { target: { value: "sk-sample-updated" } });
  fireEvent.click(await action("更新 API Key"));
  await waitFor(() => expect(key).toHaveProperty("value", ""));
  fireEvent.click(await action("移除 API Key"));
  fireEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "移除 API Key" }));
  await action("保存 API Key");
  expect(requestBody(requestTo(fetcher, "/delete")?.[1])).toEqual({ gatewayId: "personal-deepseek", expectedRevision: 2 });
  expect(requestTo(fetcher, "/development-environment/list")).toBeUndefined();
});

it.each(["openai", "claude", "qwen", "agy"] as const)("%s 打开外部浏览器授权、提供复制按钮，且不启动 Sandbox 浏览器", async provider => {
  const { fetcher, open, writeText } = setup();
  const name = labels[provider];
  fireEvent.click(await action(`授权 ${name}`));
  const link = await screen.findByRole("link", { name: `打开 ${name} 授权页面` });
  expect(link.getAttribute("href")).toBe(urls[provider]);
  expect(link.getAttribute("target")).toBe("_blank");
  expect(link.getAttribute("rel")).toContain("noopener");
  expect(open).toHaveBeenCalledWith(urls[provider], "_blank", "noopener,noreferrer");
  expect(document.querySelector("iframe")).toBeNull();

  const copyLink = screen.getByRole("button", { name: "复制授权链接" });
  fireEvent.click(copyLink);
  await waitFor(() => expect(writeText).toHaveBeenCalledWith(urls[provider]));
  expect(copyLink).not.toHaveProperty("disabled", true);
  if (provider === "qwen") {
    expect(screen.getByText("ABCD")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "复制授权码" }));
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("ABCD"));
  }
  fireEvent.click(await action(`取消授权 ${name}`));
  await action(`授权 ${name}`);
  expect(requestTo(fetcher, `/${provider}/cancel`)?.[1]?.method).toBe("POST");
  expect(fetcher.mock.calls.every(([url]) => !String(url).includes("/browser-authorization/") && !String(url).includes("/browser-preview/"))).toBe(true);
});

it.each(["openai", "claude", "agy"] as const)("%s 通过提交回调链接完成外部授权，并在打开会话和断开时生效", async provider => {
  const { fetcher, onOpenCodex, onOpenClaude, onOpenAgy } = setup();
  const name = labels[provider];
  fireEvent.click(await action(`授权 ${name}`));
  const input = await screen.findByLabelText("回调链接");
  fireEvent.change(input, { target: { value: validCallbacks[provider] } });
  fireEvent.click(screen.getByRole("button", { name: "完成授权" }));
  await action(`断开连接 ${name}`);
  expect(requestBody(requestTo(fetcher, `/${provider}/callback`)?.[1])).toEqual({ callbackUrl: validCallbacks[provider] });
  const openBtn = await action(provider === "openai" ? "打开 Codex" : provider === "claude" ? "打开 Claude Code" : "打开 Antigravity");
  fireEvent.click(openBtn);
  if (provider === "openai") expect(onOpenCodex).toHaveBeenCalledOnce();
  else if (provider === "claude") expect(onOpenClaude).toHaveBeenCalledOnce();
  else expect(onOpenAgy).toHaveBeenCalledOnce();
  fireEvent.click(await action(`断开连接 ${name}`));
  await action(`授权 ${name}`);
  expect(fetcher.mock.calls.some(([url, init]) => String(url).endsWith(`/${provider}`) && init?.method === "DELETE")).toBe(true);
});

it("OpenAI 粘贴完整回调链接自动提交；校验失败或服务端 400 时保留等待态并可重提", async () => {
  const { fetcher, setCallbackError } = setup({ callbackError: true });
  fireEvent.click(await action("授权 OpenAI"));
  const input = await screen.findByLabelText("回调链接");

  fireEvent.change(input, { target: { value: "https://evil.example/auth/callback?code=1&state=2" } });
  fireEvent.click(screen.getByRole("button", { name: "完成授权" }));
  expect((await screen.findByRole("alert")).textContent).toContain("请粘贴完整的本地回调链接");
  expect(requestTo(fetcher, "/openai/callback")).toBeUndefined();

  fireEvent.change(input, { target: { value: "" } });
  expect(screen.queryByRole("alert")).toBeNull();

  fireEvent.paste(input, { clipboardData: { getData: () => validCallbacks.openai } });
  expect((await screen.findByRole("alert")).textContent).toContain("输入无效，请检查后重试。");
  expect(screen.getByRole("button", { name: "取消授权 OpenAI" })).toBeTruthy();

  setCallbackError(false);
  fireEvent.click(screen.getByRole("button", { name: "完成授权" }));
  await action("断开连接 OpenAI");
});

it("Qwen 外部授权后轮询状态直至已连接", async () => {
  const { subscriptionStates, onOpenQwen } = setup();
  fireEvent.click(await action("授权 Qwen"));
  await screen.findByText("ABCD");
  subscriptionStates.qwen = "connected";
  await action("断开连接 Qwen");
  fireEvent.click(await action("打开 Qwen Code"));
  expect(onOpenQwen).toHaveBeenCalledOnce();
});

it("从已停止的 Sandbox 启动并在就绪后申请授权链接", async () => {
  const { fetcher, open } = setup({ stoppedEnvironment: true });
  fireEvent.click(await action("授权 OpenAI"));
  await screen.findByRole("link", { name: "打开 OpenAI 授权页面" }, { timeout: 5_000 });
  expect(requestTo(fetcher, "/development-environment/start")).toBeTruthy();
  expect(open).toHaveBeenCalledWith(urls.openai, "_blank", "noopener,noreferrer");
});

it("取消等待中的登录时不会打开迟到的链接，服务端已连通时不会断开", async () => {
  const { fetcher, open, subscriptionStates, delayLogin, finishLogin } = setup();
  delayLogin();
  fireEvent.click(await action("授权 Claude"));
  await waitFor(() => expect(requestTo(fetcher, "/claude/login")).toBeTruthy());
  fireEvent.click(await action("取消授权 Claude"));
  finishLogin();
  await action("授权 Claude");
  expect(open).not.toHaveBeenCalled();
  expect(requestTo(fetcher, "/claude/cancel")).toBeTruthy();

  fireEvent.click(await action("授权 Claude"));
  await waitFor(() => expect(fetcher.mock.calls.filter(([url]) => String(url).endsWith("/claude/login"))).toHaveLength(2));
  finishLogin();
  await screen.findByRole("link", { name: "打开 Claude 授权页面" });
  subscriptionStates.claude = "connected";
  fireEvent.click(await action("取消授权 Claude"));
  await action("断开连接 Claude");
  expect(fetcher.mock.calls.every(([, init]) => init?.method !== "DELETE")).toBe(true);
  expect(subscriptionStates.claude).toBe("connected");
});

it.each([
  ["假冒授权页", { providerURL: "https://auth.openai.com.example.test/api/accounts/authorize" }, /无法验证官方授权地址/],
  ["他人 Sandbox", { foreignEnvironment: true }, /请先在「我的云电脑」创建/],
] as const)("%s 不会打开外部页面，并提供重试", async (_name, options, message) => {
  const { open } = setup(options);
  fireEvent.click(await action("授权 OpenAI"));
  expect((await screen.findByRole("alert")).textContent).toMatch(message);
  await action("重试授权 OpenAI");
  expect(open).not.toHaveBeenCalled();
});
