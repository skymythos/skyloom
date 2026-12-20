// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactElement } from "react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { LoginPage } from "./login-page";
import { ConsolePreferencesProvider } from "../components/console-preferences";

vi.mock("../lib/auth-api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/auth-api")>();
  return { ...actual, getCurrentIdentity: vi.fn() };
});
const rpc = await import("../lib/auth-api");
const adminIdentity = { userId: "admin-1", displayName: "Admin", email: "admin@example.com", isAdmin: true, platformRole: "admin" as const, workspaceMemberships: [{ workspaceId: "platform-engineering", role: "workspace_admin" as const }] };

beforeEach(() => {
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue(adminIdentity);
});

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.unstubAllGlobals();
  window.localStorage.removeItem("fusion-language");
});

function renderLogin(ui: ReactElement) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return { ...render(<QueryClientProvider client={queryClient}>{ui}</QueryClientProvider>), queryClient };
}

function enableEnterpriseLogin() {
  const fetchMock = vi.fn(async (input: string) => {
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme" }] }) };
    if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ id: "lark", name: "飞书 / Lark", active: true, enabled: true, loginEnabled: true }] }) };
    return { ok: true, json: async () => ({ available: false }) };
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const enterpriseLoginFailures = [
  { code: "login_expired", zh: "登录请求已过期或已使用，请重新点击企业登录。", en: "This sign-in request has expired or was already used. Click enterprise sign-in again." },
  { code: "authorization_denied", zh: "企业账号授权未完成。请重新点击企业登录，并在授权页面确认。", en: "Enterprise account authorization did not complete. Click enterprise sign-in again and confirm on the authorization page." },
  { code: "profile_incomplete", zh: "未能获取登录所需的企业账号资料（常见原因：企业/飞书账号未绑定有效邮箱，或自建应用未开通读取用户邮箱权限）。请先在企业端绑定邮箱并联系管理员核对应用邮箱权限后重试。", en: "The enterprise account details required for sign-in could not be retrieved (common causes: no valid email bound to your enterprise/Feishu account, or the app lacks user email read permission). Bind a valid email in your enterprise account or ask an administrator to verify email read scopes, then try again." },
  { code: "identity_link_required", zh: "此企业身份需要关联已有账号。请先使用原账号登录，在「个人设置 → 登录方式」中完成绑定。", en: "This enterprise identity needs to be linked to an existing account. Sign in with your original account and bind it under Profile → Sign-in methods." },
  { code: "identity_not_bound", zh: "当前策略仅允许已绑定的企业身份登录。已有账号请先使用邮箱密码登录，在「个人设置 → 登录方式」中完成绑定；若尚未拥有账号，请联系管理员。", en: "This organization only allows sign-in with linked enterprise identities. If you already have an account, sign in with email and password and bind it under Profile → Sign-in methods; otherwise contact an administrator." },
  { code: "provider_unavailable", zh: "企业登录服务暂不可用。请稍后重试，或使用邮箱密码登录；若仍失败，请联系管理员。", en: "The enterprise sign-in service is temporarily unavailable. Try again later or sign in with email and password. Contact an administrator if this continues." },
  { code: "login_failed", zh: "暂时无法完成企业登录。请重新点击企业登录，或使用邮箱密码登录；若仍失败，请联系管理员。", en: "Enterprise sign-in could not be completed. Click enterprise sign-in again or sign in with email and password. Contact an administrator if this continues." },
];

it.each(enterpriseLoginFailures.flatMap(({ code, zh, en }) => [
  { code, language: "zh-CN", message: zh, title: "企业登录未完成", browserLogin: "使用 飞书 / Lark 快捷登录", passwordMethod: "邮箱密码" },
  { code, language: "en", message: en, title: "Enterprise sign-in did not complete", browserLogin: "Continue with 飞书 / Lark", passwordMethod: "Email and password" },
]))("explains $code in $language above the available sign-in methods without restarting authorization", async ({ code, language, message, title, browserLogin, passwordMethod }) => {
  const fetchMock = enableEnterpriseLogin();
  window.localStorage.setItem("fusion-language", language);
  renderLogin(<ConsolePreferencesProvider><MemoryRouter initialEntries={[`/login?error=${code}`]}><LoginPage /></MemoryRouter></ConsolePreferencesProvider>);
  const notice = await screen.findByRole("alert");
  expect(within(notice).getByText(title)).toBeTruthy();
  expect(within(notice).getByText(message)).toBeTruthy();
  expect(notice.dataset.slot).toBe("alert");
  const link = await screen.findByRole("link", { name: browserLogin });
  const methods = screen.getByRole("tablist");
  expect(notice.compareDocumentPosition(methods) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  expect(link.getAttribute("href")).toContain("/auth/enterprise/lark?");
  expect(screen.getByRole("tab", { name: passwordMethod }).hasAttribute("disabled")).toBe(false);
  expect(fetchMock.mock.calls.some(([input]) => input === "/auth/login" || input.startsWith("/auth/enterprise/lark") || input.startsWith("/auth/enterprise/login-challenges"))).toBe(false);
});

it.each(["unknown_provider_diagnostic", "__proto__", "<img src=x onerror=alert('secret-provider-detail')>"])("uses a generic recovery message for untrusted error %s", async (error) => {
  enableEnterpriseLogin();
  renderLogin(<MemoryRouter initialEntries={[`/login?error=${encodeURIComponent(error)}`]}><LoginPage /></MemoryRouter>);
  const notice = await screen.findByRole("alert");
  expect(within(notice).getByText("暂时无法完成企业登录。请重新点击企业登录，或使用邮箱密码登录；若仍失败，请联系管理员。")).toBeTruthy();
  expect(document.body.textContent).not.toContain(error);
  expect(document.querySelector("img[onerror]")).toBeNull();
  expect(await screen.findByRole("link", { name: "使用 飞书 / Lark 快捷登录" })).toBeTruthy();
});

it.each(["/login", "/login?error="])("does not show an OAuth failure without a nonempty error at %s", async (entry) => {
  enableEnterpriseLogin();
  renderLogin(<MemoryRouter initialEntries={[entry]}><LoginPage /></MemoryRouter>);
  await screen.findByRole("link", { name: "使用 飞书 / Lark 快捷登录" });
  expect(screen.queryByRole("alert")).toBeNull();
});

it("keeps enterprise retry clickable and completes password sign-in from an OAuth failure", async () => {
  const fetchMock = enableEnterpriseLogin();
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login?error=identity_link_required&next=%2Faccount%2Flogin-methods"]}><Routes>
    <Route path="/login" element={<LoginPage />} />
    <Route path="/account/login-methods" element={<h1>登录方式设置</h1>} />
  </Routes></MemoryRouter>);
  const link = await screen.findByRole("link", { name: "使用 飞书 / Lark 快捷登录" });
  expect(link.getAttribute("href")).toBe("/auth/enterprise/lark?organizationId=org-1&returnTo=%2Faccount%2Flogin-methods");
  const restart = vi.fn((event: Event) => event.preventDefault());
  link.addEventListener("click", restart);
  await user.click(link);
  expect(restart).toHaveBeenCalledOnce();
  await user.click(screen.getByRole("tab", { name: "邮箱密码" }));
  await user.type(screen.getByLabelText("邮箱"), "member@example.com");
  await user.type(screen.getByLabelText("密码"), "test-password");
  const submit = screen.getByRole("button", { name: "登录" });
  expect(submit.hasAttribute("disabled")).toBe(false);
  await user.click(submit);
  expect(fetchMock).toHaveBeenCalledWith("/auth/login", expect.objectContaining({ method: "POST", credentials: "same-origin" }));
  expect(await screen.findByRole("heading", { name: "登录方式设置" })).toBeTruthy();
  expect(screen.queryByRole("alert")).toBeNull();
});

it("does not advertise or request the retired ApiGo account sign-in", async () => {
  const fetchMock = vi.fn(async (input: string) => {
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme" }] }) };
    if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ id: "apigo", name: "ApiGo", active: true, enabled: true, loginEnabled: true }] }) };
    return { ok: true, json: async () => ({ available: false }) };
  });
  vi.stubGlobal("fetch", fetchMock);
  renderLogin(<MemoryRouter><LoginPage /></MemoryRouter>);
  expect(await screen.findByLabelText("密码")).toBeTruthy();
  await waitFor(() => expect(fetchMock).toHaveBeenCalledWith("/auth/enterprise/providers?organizationId=org-1", { credentials: "same-origin" }));
  expect(screen.queryByRole("button", { name: /ApiGo/ })).toBeNull();
  expect(screen.queryByRole("tab", { name: /ApiGo/ })).toBeNull();
  expect(document.querySelector('a[href^="/auth/enterprise/apigo"]')).toBeNull();
  expect(fetchMock.mock.calls.some(([input]) => input.startsWith("/auth/apigo/"))).toBe(false);
});

it("shows one login method at a time and preserves password drafts across keyboard tab changes", async () => {
  enableEnterpriseLogin();
  const user = userEvent.setup();
  renderLogin(<MemoryRouter><LoginPage /></MemoryRouter>);
  const enterpriseTab = await screen.findByRole("tab", { name: "飞书 / Lark" });
  expect(enterpriseTab.getAttribute("aria-selected")).toBe("true");
  expect(screen.queryByLabelText("密码")).toBeNull();
  await user.click(enterpriseTab);
  await user.keyboard("{ArrowRight}");
  const passwordTab = screen.getByRole("tab", { name: "邮箱密码" });
  await waitFor(() => expect(passwordTab.getAttribute("aria-selected")).toBe("true"));
  expect(document.activeElement).toBe(passwordTab);
  expect(screen.queryByRole("link", { name: "使用 飞书 / Lark 快捷登录" })).toBeNull();
  await user.type(screen.getByLabelText("邮箱"), "member@example.com");
  await user.type(screen.getByLabelText("密码"), "draft-password");
  await user.click(enterpriseTab);
  await user.click(passwordTab);
  expect((screen.getByLabelText("邮箱") as HTMLInputElement).value).toBe("member@example.com");
  expect((screen.getByLabelText("密码") as HTMLInputElement).value).toBe("draft-password");
});

it("首次建管理员忽略资源深链，从入口解析新工作区", async () => {
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    if (input === "/auth/setup" && init?.method === "GET") return { ok: true, json: async () => ({ available: true }) };
    return { ok: true, status: 204 };
  }));
  const user = userEvent.setup();
  const next = "/w/platform-engineering/chat?mode=agent&conversation=chat-prepared-missing";
  renderLogin(<MemoryRouter initialEntries={[`/login?next=${encodeURIComponent(next)}`]}><Routes>
    <Route path="/login" element={<LoginPage />} />
    <Route path="/" element={<h1>新工作区入口</h1>} />
    <Route path="/w/:workspaceId/chat" element={<h1>失效会话</h1>} />
  </Routes></MemoryRouter>);
  await user.type(await screen.findByLabelText("初始化 Token"), "setup-secret");
  await user.type(screen.getByLabelText("组织名称"), "Acme Engineering");
  await user.type(screen.getByLabelText("组织标识"), "acme-engineering");
  await user.type(screen.getByLabelText("显示名称"), "Admin");
  await user.type(screen.getByLabelText("邮箱"), "admin@example.com");
  await user.type(screen.getByLabelText("密码"), "correct horse battery staple");
  await user.click(screen.getByRole("button", { name: "创建管理员并登录" }));
  expect(await screen.findByRole("heading", { name: "新工作区入口" })).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "失效会话" })).toBeNull();
});

it("logs in with an HttpOnly server session and returns to a protected deep link", async () => {
  const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 204 });
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  const { queryClient } = renderLogin(<MemoryRouter initialEntries={["/login?next=%2Fw%2Fplatform-engineering%2Ftasks%2Ftask-1"]}><Routes><Route path="/login" element={<LoginPage />} /><Route path="/w/platform-engineering/tasks/task-1" element={<h1>Task detail</h1>} /></Routes></MemoryRouter>);
  queryClient.setQueryData(["auth", "me"], { ...adminIdentity, userId: "stale-user", platformRole: "member" });
  queryClient.setQueryData(["knowledge-document", "base-a", "doc-a"], { content: "前一用户的私有草稿" });
  queryClient.setQueryData(["knowledge-unsaved-draft", "platform-engineering", "base-a", "doc-a"], { content: "前一用户未保存的内容" });

  expect(screen.getByText("SkyMythos", { selector: "p" })).toBeTruthy();

  await user.type(await screen.findByLabelText("邮箱"), "admin@example.com");
  await user.type(screen.getByLabelText("密码"), "correct horse battery staple");
  await user.keyboard("{Enter}");

  expect(fetchMock).toHaveBeenCalledWith("/auth/login", expect.objectContaining({ method: "POST", credentials: "same-origin" }));
  expect(rpc.getCurrentIdentity).toHaveBeenCalledOnce();
  expect(queryClient.getQueryData(["auth", "me"])).toEqual(adminIdentity);
  expect(queryClient.getQueryData(["knowledge-document", "base-a", "doc-a"])).toBeUndefined();
  expect(queryClient.getQueryData(["knowledge-unsaved-draft", "platform-engineering", "base-a", "doc-a"])).toBeUndefined();
  expect(await screen.findByRole("heading", { name: "Task detail" })).toBeTruthy();
});

it("keeps credentials out of the URL and reports an authentication failure", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 401 }));
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  await user.type(await screen.findByLabelText("邮箱"), "admin@example.com");
  await user.type(screen.getByLabelText("密码"), "wrong password value");
  await user.click(screen.getAllByRole("button", { name: "登录" }).at(-1)!);

  expect(await screen.findByText("邮箱或密码错误，或者账户当前不可用。")).toBeTruthy();
  expect(window.location.search).not.toContain("admin@example.com");
});

it("hides first-time setup after the deployment has been initialized", async () => {
  const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ available: false }) });
  vi.stubGlobal("fetch", fetchMock);
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  await waitFor(() => expect(fetchMock).toHaveBeenCalledWith("/auth/setup", expect.objectContaining({ method: "GET", credentials: "same-origin" })));
  expect(await screen.findByRole("heading", { name: "登录工程工作台" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "首次初始化" })).toBeNull();
  expect(screen.queryByRole("tablist")).toBeNull();
});

it("enters first-time setup directly without exposing a login entry", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ available: true }) }));
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  expect(await screen.findByRole("heading", { name: "初始化私有部署" })).toBeTruthy();
  expect(screen.getByLabelText("初始化 Token")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "登录" })).toBeNull();
  expect(screen.queryByRole("tablist")).toBeNull();
});

it("does not flash the login form while setup availability is loading", () => {
  vi.stubGlobal("fetch", vi.fn().mockImplementation(() => new Promise(() => undefined)));
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  expect(screen.queryByRole("heading", { name: "登录工程工作台" })).toBeNull();
  expect(screen.queryByLabelText("邮箱")).toBeNull();
  expect(screen.getByText("正在检查部署状态…")).toBeTruthy();
});

it("requires Organization information during first-time setup and submits it atomically", async () => {
  const fetchMock = vi.fn().mockImplementation(async (input: string, init?: RequestInit) => {
    if (input === "/auth/setup" && init?.method === "GET") return { ok: true, status: 200, json: async () => ({ available: true }) };
    return { ok: true, status: input === "/auth/login" ? 204 : 200, json: async () => ({}) };
  });
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  await user.type(await screen.findByLabelText("初始化 Token"), "setup-secret");
  await user.type(screen.getByLabelText("组织名称"), "Acme Engineering");
  await user.type(screen.getByLabelText("组织标识"), "acme-engineering");
  await user.type(screen.getByLabelText("显示名称"), "Admin");
  await user.type(screen.getByLabelText("邮箱"), "admin@example.com");
  await user.type(screen.getByLabelText("密码"), "correct horse battery staple");
  await user.click(screen.getByRole("button", { name: "创建管理员并登录" }));

  const setupCall = fetchMock.mock.calls.find(([input, init]) => input === "/auth/setup" && init?.method === "POST");
  expect(JSON.parse(String(setupCall?.[1]?.body))).toMatchObject({ organizationName: "Acme Engineering", organizationSlug: "acme-engineering" });
});

it("accepts dots in an Organization slug and explains unsupported characters", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ available: true }) }));
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  await user.type(await screen.findByLabelText("初始化 Token"), "setup-secret");
  await user.type(screen.getByLabelText("组织名称"), "apigo.ai");
  await user.type(screen.getByLabelText("组织标识"), "apigo.ai");
  await user.type(screen.getByLabelText("显示名称"), "alex.chen");
  await user.type(screen.getByLabelText("邮箱"), "alex.chen@example.com");
  await user.type(screen.getByLabelText("密码"), "correct horse battery staple");

  const slugInput = screen.getByLabelText("组织标识");
  const submit = screen.getByRole("button", { name: "创建管理员并登录" });
  const pattern = slugInput.getAttribute("pattern") ?? "";
  expect(() => new RegExp(pattern, "v")).not.toThrow();
  expect(new RegExp(`^(?:${pattern})$`, "v").test("apigo-ai")).toBe(true);
  expect(new RegExp(`^(?:${pattern})$`, "v").test("apigo.ai")).toBe(true);
  expect(new RegExp(`^(?:${pattern})$`, "v").test("-bad")).toBe(false);
  expect(new RegExp(`^(?:${pattern})$`, "v").test("ab")).toBe(false);
  expect(slugInput.getAttribute("aria-invalid")).toBe("false");
  expect(slugInput.getAttribute("aria-describedby")).toBe("organization-slug-hint");
  expect(screen.queryByText(/使用 3–64 位/)).toBeNull();
  expect(submit.hasAttribute("disabled")).toBe(false);

  await user.clear(slugInput);
  await user.type(slugInput, "apigo_ai");

  expect(slugInput.getAttribute("aria-invalid")).toBe("true");
  expect(slugInput.getAttribute("aria-describedby")).toBe("organization-slug-error organization-slug-hint");
  expect(screen.getByText("使用 3–64 位小写字母、数字、连字符或点号，首尾必须是字母或数字，例如 apigo.ai。")).toBeTruthy();
  expect(submit.hasAttribute("disabled")).toBe(true);
});

it("explains organization name vs slug and offers a one-click slug suggestion during bootstrap", async () => {
  const fetchMock = vi.fn().mockImplementation(async (input: string, init?: RequestInit) => {
    if (input === "/auth/setup" && init?.method === "GET") return { ok: true, status: 200, json: async () => ({ available: true }) };
    return { ok: true, status: input === "/auth/login" ? 204 : 200, json: async () => ({}) };
  });
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  await user.type(await screen.findByLabelText("初始化 Token"), "setup-secret");
  await user.type(screen.getByLabelText("组织名称"), "示例科技有限公司");
  await user.type(screen.getByLabelText("显示名称"), "李明");
  await user.type(screen.getByLabelText("邮箱"), "liming@acme.cn");
  await user.type(screen.getByLabelText("密码"), "correct horse battery staple");

  expect(screen.getByText(/用于界面展示的公司或团队名称/)).toBeTruthy();
  expect(screen.getByText(/用于系统地址与内部标识的小写英文短名/)).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "acme" }));
  expect((screen.getByLabelText("组织标识") as HTMLInputElement).value).toBe("acme");

  await user.click(screen.getByRole("button", { name: "创建管理员并登录" }));
  const setupCall = fetchMock.mock.calls.find(([input, init]) => input === "/auth/setup" && init?.method === "POST");
  expect(JSON.parse(String(setupCall?.[1]?.body))).toMatchObject({
    organizationName: "示例科技有限公司",
    organizationSlug: "acme",
  });
});

it("falls back to login when another administrator completes setup first", async () => {
  vi.stubGlobal("fetch", vi.fn().mockImplementation(async (input: string, init?: RequestInit) => {
    if (input === "/auth/setup" && init?.method === "GET") return { ok: true, status: 200, json: async () => ({ available: true }) };
    if (input === "/auth/setup" && init?.method === "POST") return { ok: false, status: 409 };
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [] }) };
    return { ok: false, status: 401 };
  }));
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  await user.type(await screen.findByLabelText("初始化 Token"), "setup-secret");
  await user.type(screen.getByLabelText("组织名称"), "Acme Engineering");
  await user.type(screen.getByLabelText("组织标识"), "acme-engineering");
  await user.type(screen.getByLabelText("显示名称"), "Admin");
  await user.type(screen.getByLabelText("邮箱"), "admin@example.com");
  await user.type(screen.getByLabelText("密码"), "correct horse battery staple");
  await user.click(screen.getByRole("button", { name: "创建管理员并登录" }));

  expect(await screen.findByRole("heading", { name: "登录工程工作台" })).toBeTruthy();
  expect(screen.getByText("系统已经完成初始化，请登录。")).toBeTruthy();
  expect(screen.queryByLabelText("初始化 Token")).toBeNull();
});

it("hides Organization selection and uses the single Organization for enterprise login", async () => {
	const fetchMock = vi.fn().mockImplementation(async (input: string) => input === "/auth/enterprise/organizations"
		? { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme", status: "active", revision: 1 }] }) }
		: input.startsWith("/auth/enterprise/providers?")
			? { ok: true, json: async () => ({ providers: [{ organizationId: "org-1", id: "lark", name: "飞书 / Lark", enabled: true, active: true }] }) }
			: { ok: true, json: async () => ({ available: false }) });
  vi.stubGlobal("fetch", fetchMock);
  renderLogin(<MemoryRouter initialEntries={["/login?next=%2Fw%2Fplatform-engineering%2Fknowledge"]}><LoginPage /></MemoryRouter>);

	await userEvent.click(await screen.findByRole("tab", { name: "飞书 / Lark" }));
	const link = await screen.findByRole("link", { name: "使用 飞书 / Lark 快捷登录" });
	expect(screen.queryByLabelText("登录 Organization")).toBeNull();
	expect(fetchMock).toHaveBeenCalledWith("/auth/enterprise/providers?organizationId=org-1", { credentials: "same-origin" });
	expect(link.getAttribute("href")).toContain("organizationId=org-1");
  expect(link.getAttribute("href")).toContain("returnTo=%2Fw%2Fplatform-engineering%2Fknowledge");
	expect(screen.getByText(/使用企业账号，连接团队工作空间/)).toBeTruthy();
});

it("creates a nonce-bound Lark challenge in place and cancels it when returning to quick login", async () => {
	const fetchMock = vi.fn().mockImplementation(async (input: string, init?: RequestInit) => {
		if (input === "/auth/setup") return { ok: true, json: async () => ({ available: false }) };
		if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme", status: "active", revision: 1 }] }) };
		if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ organizationId: "org-1", id: "lark", name: "飞书 / Lark", enabled: true, active: true, loginEnabled: true }] }) };
		if (input === "/auth/enterprise/login-challenges" && init?.method === "POST") return { ok: true, json: async () => ({ id: "challenge-1", authorizationUrl: "https://open.feishu.cn/authorize?state=opaque", expiresAt: "2026-09-04T13:00:00+08:00" }) };
		if (input.endsWith("/cancel")) return { ok: true, json: async () => ({ state: "canceled", expiresAt: "2026-09-04T13:00:00+08:00" }) };
		return { ok: true, json: async () => ({ state: "pending", expiresAt: "2026-09-04T13:00:00+08:00" }) };
	});
	vi.stubGlobal("fetch", fetchMock);
	const user = userEvent.setup();
	renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

	await user.click(await screen.findByRole("tab", { name: "飞书 / Lark" }));
	await user.click(await screen.findByRole("button", { name: "扫码登录" }));
	const qrHeading = await screen.findByRole("heading", { name: "使用 飞书 / Lark 扫码登录" });
	expect(qrHeading).toBeTruthy();
	expect(document.activeElement).toBe(qrHeading);
	expect(screen.queryByRole("dialog")).toBeNull();
	const challengeCall = fetchMock.mock.calls.find(([input, init]) => input === "/auth/enterprise/login-challenges" && init?.method === "POST");
	const body = JSON.parse(String(challengeCall?.[1]?.body));
	expect(body.organizationId).toBe("org-1");
	expect(body.browserNonce).toMatch(/^[a-f0-9]{64}$/);
	await user.click(screen.getByRole("button", { name: "返回 飞书 / Lark 快捷登录" }));
	expect(await screen.findByRole("link", { name: "使用 飞书 / Lark 快捷登录" })).toBeTruthy();
	expect(fetchMock.mock.calls.some(([input]) => String(input).endsWith("/cancel"))).toBe(true);
});

it("clears the previous account cache after QR login completes", async () => {
  const fetchMock = vi.fn().mockImplementation(async (input: string) => {
    if (input === "/auth/setup") return { ok: true, json: async () => ({ available: false }) };
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme", status: "active", revision: 1 }] }) };
    if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ organizationId: "org-1", id: "lark", name: "飞书 / Lark", enabled: true, active: true, loginEnabled: true }] }) };
    if (input === "/auth/enterprise/login-challenges") return { ok: true, json: async () => ({ id: "challenge-1", authorizationUrl: "https://open.feishu.cn/authorize?state=opaque", expiresAt: "2026-09-25T13:00:00+08:00" }) };
    if (input.endsWith("/status")) return { ok: true, json: async () => ({ state: "authorized", expiresAt: "2026-09-25T13:00:00+08:00" }) };
    if (input.endsWith("/complete")) return { ok: true, json: async () => ({ returnTo: "/w/platform-engineering/knowledge" }) };
    throw new Error(`Unexpected request: ${input}`);
  });
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  const { queryClient } = renderLogin(<MemoryRouter initialEntries={["/login"]}><Routes><Route path="/login" element={<LoginPage />} /><Route path="/w/platform-engineering/knowledge" element={<h1>Knowledge catalog</h1>} /></Routes></MemoryRouter>);
  queryClient.setQueryData(["auth", "me"], { ...adminIdentity, userId: "previous-user" });
  queryClient.setQueryData(["knowledge-unsaved-draft", "platform-engineering", "base-a", "doc-a"], { content: "前一用户未保存的内容" });
  await user.click(await screen.findByRole("tab", { name: "飞书 / Lark" }));
  await user.click(await screen.findByRole("button", { name: "扫码登录" }));
  expect(await screen.findByRole("heading", { name: "Knowledge catalog" }, { timeout: 3500 })).toBeTruthy();
  expect(queryClient.getQueryData(["auth", "me"])).toEqual(adminIdentity);
  expect(queryClient.getQueryData(["knowledge-unsaved-draft", "platform-engineering", "base-a", "doc-a"])).toBeUndefined();
  expect(fetchMock.mock.calls.some(([input]) => String(input).endsWith("/complete"))).toBe(true);
});

it("keeps login hidden when only Lark content authorization is enabled", async () => {
	vi.stubGlobal("fetch", vi.fn().mockImplementation(async (input: string) => input === "/auth/enterprise/organizations"
		? { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme", status: "active", revision: 1 }] }) }
		: input.startsWith("/auth/enterprise/providers?")
			? { ok: true, json: async () => ({ providers: [{ id: "lark", name: "飞书 / Lark", enabled: true, active: true, loginEnabled: false, contentGrantEnabled: true }] }) }
			: { ok: true, json: async () => ({ available: false }) }));
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);
	await waitFor(() => expect(screen.getByText(/登录遇到问题/)).toBeTruthy());
	expect(screen.queryByLabelText("登录 Organization")).toBeNull();
  expect(screen.queryByRole("link", { name: /快捷登录/ })).toBeNull();
});

it("登录后返回个人 AI 工作偏好页，不要求 Workspace 成员关系", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, status: 204 }));
  vi.mocked(rpc.getCurrentIdentity).mockResolvedValue({ ...adminIdentity, isAdmin: false, workspaceMemberships: [] });
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login?next=%2Faccount%2Fai-work-preferences"]}><Routes><Route path="/login" element={<LoginPage />} /><Route path="/account/ai-work-preferences" element={<h1>AI 工作偏好</h1>} /></Routes></MemoryRouter>);
  await user.type(await screen.findByLabelText("邮箱"), "member@example.com");
  await user.type(screen.getByLabelText("密码"), "test-password");
  await user.click(screen.getAllByRole("button", { name: "登录" }).at(-1)!);
  expect(await screen.findByRole("heading", { name: "AI 工作偏好" })).toBeTruthy();
});

it("returns local sign-in to the account settings page", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, status: 204 }));
  renderLogin(<MemoryRouter initialEntries={["/login?next=%2Faccount%2Flogin-methods"]}><Routes><Route path="/login" element={<LoginPage />} /><Route path="/account/login-methods" element={<h1>Login methods</h1>} /></Routes></MemoryRouter>);
  await userEvent.type(await screen.findByLabelText("邮箱"), "member@example.com");
  await userEvent.type(screen.getByLabelText("密码"), "test-password");
  await userEvent.click(screen.getAllByRole("button", { name: "登录" }).at(-1)!);
  expect(await screen.findByRole("heading", { name: "Login methods" })).toBeTruthy();
});

it("keeps Feishu and Lark endpoints, copy, and QR views strictly separated", async () => {
  const user = userEvent.setup();
  const mockForProvider = (provider: { id: "feishu" | "lark"; name: string }) => vi.fn(async (input: string, init?: RequestInit) => {
    if (input === "/auth/setup") return { ok: true, json: async () => ({ available: false }) };
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme" }] }) };
    if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ ...provider, active: true, enabled: true, loginEnabled: true }] }) };
    if (input === "/auth/enterprise/login-challenges" && init?.method === "POST") return { ok: true, json: async () => ({ id: "challenge-1", authorizationUrl: `https://example.com/${provider.id}`, expiresAt: "2026-09-04T13:00:00+08:00" }) };
    return { ok: true, json: async () => ({ state: "pending", expiresAt: "2026-09-04T13:00:00+08:00" }) };
  });

  vi.stubGlobal("fetch", mockForProvider({ id: "feishu", name: "飞书" }));
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);
  expect(await screen.findByRole("tab", { name: "飞书" })).toBeTruthy();
  const feishuLink = await screen.findByRole("link", { name: "使用 飞书 快捷登录" });
  expect(feishuLink.getAttribute("href")).toContain("/auth/enterprise/feishu?");
  expect(screen.getByText("使用 飞书 企业账号授权后，返回当前工作台。")).toBeTruthy();
  expect(document.body.textContent).not.toContain("飞书 / Lark");
  await user.click(screen.getByRole("button", { name: "扫码登录" }));
  expect(await screen.findByRole("heading", { name: "使用 飞书 扫码登录" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "返回 飞书 快捷登录" })).toBeTruthy();
  cleanup();

  vi.stubGlobal("fetch", mockForProvider({ id: "lark", name: "Lark" }));
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);
  expect(await screen.findByRole("tab", { name: "Lark" })).toBeTruthy();
  const larkLink = await screen.findByRole("link", { name: "使用 Lark 快捷登录" });
  expect(larkLink.getAttribute("href")).toContain("/auth/enterprise/lark?");
  expect(screen.getByText("使用 Lark 企业账号授权后，返回当前工作台。")).toBeTruthy();
  expect(document.body.textContent).not.toContain("飞书");
  await user.click(screen.getByRole("button", { name: "扫码登录" }));
  expect(await screen.findByRole("heading", { name: "使用 Lark 扫码登录" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "返回 Lark 快捷登录" })).toBeTruthy();
});

it("shows an in-place expired overlay and regenerates a fresh QR challenge", async () => {
  let challengeCount = 0;
  const fetchMock = vi.fn().mockImplementation(async (input: string, init?: RequestInit) => {
    if (input === "/auth/setup") return { ok: true, json: async () => ({ available: false }) };
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme" }] }) };
    if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ id: "feishu", name: "飞书", enabled: true, active: true, loginEnabled: true }] }) };
    if (input === "/auth/enterprise/login-challenges" && init?.method === "POST") {
      challengeCount += 1;
      return { ok: true, json: async () => ({ id: `challenge-${challengeCount}`, authorizationUrl: `https://open.feishu.cn/authorize?n=${challengeCount}`, expiresAt: "2026-09-04T13:00:00+08:00" }) };
    }
    if (input.includes("/challenge-1/status")) return { ok: true, json: async () => ({ state: "expired", expiresAt: "2026-09-04T13:00:00+08:00" }) };
    return { ok: true, json: async () => ({ state: "pending", expiresAt: "2026-09-04T13:05:00+08:00" }) };
  });
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  await user.click(await screen.findByRole("button", { name: "扫码登录" }));
  expect(await screen.findByText("二维码已过期", {}, { timeout: 3500 })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "重新生成" }));
  await waitFor(() => expect(challengeCount).toBe(2));
  expect(screen.queryByText("二维码已过期")).toBeNull();
});

it("toggles password visibility and renders the showcase without carousel controls", async () => {
  vi.stubGlobal("fetch", vi.fn().mockImplementation(async (input: string) => {
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [] }) };
    return { ok: true, json: async () => ({ available: false }) };
  }));
  const user = userEvent.setup();
  renderLogin(<MemoryRouter initialEntries={["/login"]}><LoginPage /></MemoryRouter>);

  const passwordInput = await screen.findByLabelText("密码") as HTMLInputElement;
  expect(passwordInput.type).toBe("password");
  await user.click(screen.getByRole("button", { name: "显示密码" }));
  expect(passwordInput.type).toBe("text");
  await user.click(screen.getByRole("button", { name: "隐藏密码" }));
  expect(passwordInput.type).toBe("password");

  const showcase = screen.getByRole("region", { name: "多员工默契接力，直达可靠交付" });
  expect(within(showcase).getByRole("heading", { level: 2 })).toBeTruthy();
  expect(within(showcase).queryAllByRole("button")).toHaveLength(0);
});


it("cancels a late QR challenge after switching to password login", async () => {
  let resolveChallenge!: (response: { ok: boolean; json: () => Promise<unknown> }) => void;
  const challengeResponse = new Promise<{ ok: boolean; json: () => Promise<unknown> }>((resolve) => { resolveChallenge = resolve; });
  const fetchMock = vi.fn(async (input: string, init?: RequestInit) => {
    if (input === "/auth/enterprise/organizations") return { ok: true, json: async () => ({ organizations: [{ id: "org-1", slug: "acme", name: "Acme" }] }) };
    if (input.startsWith("/auth/enterprise/providers")) return { ok: true, json: async () => ({ providers: [{ id: "feishu", name: "飞书", enabled: true, active: true, loginEnabled: true }] }) };
    if (input === "/auth/enterprise/login-challenges" && init?.method === "POST") return challengeResponse;
    return { ok: true, json: async () => ({ available: false, state: "canceled" }) };
  });
  vi.stubGlobal("fetch", fetchMock);
  const user = userEvent.setup();
  renderLogin(<MemoryRouter><LoginPage /></MemoryRouter>);
  await user.click(await screen.findByRole("button", { name: "扫码登录" }));
  await user.click(screen.getByRole("tab", { name: "邮箱密码" }));
  resolveChallenge({ ok: true, json: async () => ({ id: "late-challenge", authorizationUrl: "https://example.com/qr", expiresAt: "2026-09-04T13:00:00+08:00" }) });
  await waitFor(() => expect(fetchMock.mock.calls.some(([input]) => input.endsWith("/late-challenge/cancel"))).toBe(true));
  expect(screen.getByLabelText("密码")).toBeTruthy();
  await user.click(screen.getByRole("tab", { name: "飞书" }));
  expect(screen.getByRole("link", { name: "使用 飞书 快捷登录" })).toBeTruthy();
  expect(screen.queryByRole("heading", { name: "使用 飞书 扫码登录" })).toBeNull();
});

it.each([
  { next: "/account/profile#login-methods", expected: "/account/profile#login-methods" },
  { next: "/account/preferences", expected: "/account/preferences" },
  { next: "/account-evil", expected: "/" },
  { next: "//evil.example/account", expected: "/" },
])("登录回跳校验 %s -> %s", async ({ next, expected }) => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, status: 204 }));
  function RouterProbe() {
    const loc = useLocation();
    return <output data-testid="router-dest">{`${loc.pathname}${loc.search}${loc.hash}`}</output>;
  }
  renderLogin(
    <MemoryRouter initialEntries={[`/login?next=${encodeURIComponent(next)}`]}>
      <Routes>
        <Route path="/login" element={<LoginPage />} />
        <Route path="*" element={<RouterProbe />} />
      </Routes>
    </MemoryRouter>,
  );
  await userEvent.type(await screen.findByLabelText("邮箱"), "member@example.com");
  await userEvent.type(screen.getByLabelText("密码"), "test-password");
  await userEvent.click(screen.getAllByRole("button", { name: "登录" }).at(-1)!);
  expect((await screen.findByTestId("router-dest")).textContent).toBe(expected);
});
