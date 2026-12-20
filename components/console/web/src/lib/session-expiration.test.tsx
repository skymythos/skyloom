// @vitest-environment jsdom

import { useState } from "react";
import { QueryClientProvider, useMutation, useQuery } from "@tanstack/react-query";
import { act, cleanup, render, screen, waitFor } from "@testing-library/react";
import { createMemoryRouter, Route, RouterProvider, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { httpClient } from "../api/client";
import { ConsolePreferencesProvider } from "../components/console-preferences";
import { OnboardingGate } from "../components/onboarding-gate";
import { ProductShell } from "../components/product-shell";
import { SettingsDraftNavigationProvider, useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { Toaster, toast } from "../components/ui/sonner";
import { setAccountPassword } from "./account-password";
import { requestHTTP } from "./http-api";
import { createQueryClient } from "./query-feedback";
import { SessionExpirationGuard } from "./session-expiration";

const validIdentity = {
  userId: "user-1",
  displayName: "Tester",
  email: "tester@example.com",
  isAdmin: false,
  isSystemAdmin: false,
  workspaceMemberships: [{ workspaceId: "ws-1", workspaceName: "Default", role: "workspace_member" as const }],
  organizations: [],
  organizationMemberships: [],
};

function jsonEnvelope(data: unknown, status = 200, code = status === 200 ? "ok" : `http.${status}`, info = ""): Response {
  return new Response(JSON.stringify({ code, info, data }), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function LoginDestinationProbe() {
  const location = useLocation();
  return <>
    <h1>Login page</h1>
    <output data-testid="login-location">{location.pathname}{location.search}{location.hash}</output>
  </>;
}

function InviteProbe() {
  const location = useLocation();
  const trigger = useMutation({
    mutationFn: () => httpClient("/api/v1/test/invite-action", { method: "POST" }),
  });
  return <>
    <h1>Invite page</h1>
    <output data-testid="invite-location">{location.pathname}{location.search}</output>
    <button type="button" onClick={() => trigger.mutate()}>触发请求</button>
  </>;
}

function WorkspaceProbe({ dirtyDraft = false }: { dirtyDraft?: boolean }) {
  useSettingsDraftNavigation(dirtyDraft, false);
  const [statusMessage, setStatusMessage] = useState("");
  const query = useQuery({
    queryKey: ["workspace-probe", "ws-1"],
    queryFn: () => httpClient<{ code: string; data: { items: string[] } }>("/api/v1/test/probe", { method: "GET" }),
    retry: false,
  });
  const action = useMutation({
    meta: { feedback: { error: "toast" } },
    mutationFn: () => requestHTTP<{ ok: boolean }>("task.create", {
      idempotencyKey: "k-1",
      workspaceId: "ws-1",
      title: "test",
      modelSource: "subscription",
      modelRef: { model: "m" },
      runtimeId: "codex",
      requirementText: "test",
    }),
    onError: (err) => setStatusMessage(err instanceof Error ? err.message : "failed"),
  });
  const passwordAction = useMutation({
    mutationFn: () => setAccountPassword({ currentPassword: "old-password", newPassword: "new-password-123" }),
    onError: (err) => setStatusMessage(err instanceof Error ? err.message : "failed"),
  });

  return (
    <div>
      <h1>Workspace probe</h1>
      <output data-testid="probe-data">{query.data ? "loaded" : "empty"}</output>
      <output data-testid="probe-error">{statusMessage}</output>
      <button type="button" onClick={() => void query.refetch()}>刷新查询</button>
      <button type="button" onClick={() => action.mutate()}>提交变更</button>
      <button type="button" onClick={() => passwordAction.mutate()}>修改密码</button>
    </div>
  );
}

describe("session expiration redirect", () => {
  const encoder = new TextEncoder();
  let authBehavior: () => Promise<Response>;
  let endpointBehaviors: Record<string, () => Promise<Response>>;
  let stateStreams: ReadableStreamDefaultController<Uint8Array>[];
  let stateStreamBehavior: (() => Promise<Response>) | undefined;
  let authMeCalls: number;
  let fetchMock: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    window.localStorage.clear();
    stateStreams = [];
    authMeCalls = 0;
    endpointBehaviors = {};
    stateStreamBehavior = undefined;
    authBehavior = async () => jsonEnvelope(validIdentity);

    fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
      const pathname = new URL(url, "https://fusion.invalid").pathname;

      if (pathname === "/api/v1/auth/me") {
        authMeCalls += 1;
        return authBehavior();
      }
      if (pathname === "/api/v1/console/state-events") {
        if (stateStreamBehavior) return stateStreamBehavior();
        return new Response(new ReadableStream<Uint8Array>({
          start(controller) {
            stateStreams.push(controller);
            controller.enqueue(encoder.encode('id: cp-1\nevent: state.ready\ndata: {"eventId":"cp-1","type":"state.ready","resourceId":"","revision":"1","payload":{"modes":{},"versions":{}}}\n\n'));
          },
        }), { headers: { "Content-Type": "text/event-stream" } });
      }
      if (pathname in endpointBehaviors) {
        return endpointBehaviors[pathname]!();
      }
      if (pathname === "/api/v1/account/onboarding-get") {
        return jsonEnvelope({ version: 1, revision: 1, setupCompleted: true, tourCompleted: true, tourDismissed: true });
      }
      if (pathname === "/api/v1/account/profile" || pathname.includes("account/profile")) {
        return jsonEnvelope({
          userId: "user-1",
          displayName: "Tester",
          timezone: "Asia/Shanghai",
          language: "zh-CN",
          theme: "light",
          taskNotifications: true,
          approvalNotifications: true,
          revision: 1,
          userRevision: 1,
          updatedAt: "2026-08-22T00:00:00Z",
        });
      }
      if (pathname.includes("chat-project")) {
        return jsonEnvelope({ items: [], total: 0 });
      }
      return jsonEnvelope([]);
    });
    vi.stubGlobal("fetch", fetchMock);
  });

  afterEach(() => {
    toast.dismiss();
    cleanup();
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
  });

  function mountWithRouter(initialEntry: string, dirtyDraft = false) {
    const queryClient = createQueryClient();
    const router = createMemoryRouter([
      {
        path: "*",
        element: (
          <SettingsDraftNavigationProvider>
            <ConsolePreferencesProvider>
              <SessionExpirationGuard />
              <Routes>
                <Route path="/login" element={<LoginDestinationProbe />} />
                <Route path="/invite/:token" element={<InviteProbe />} />
                <Route path="/w/:workspaceId" element={<OnboardingGate><ProductShell /></OnboardingGate>}>
                  <Route path="tasks" element={<WorkspaceProbe dirtyDraft={dirtyDraft} />} />
                </Route>
              </Routes>
              <Toaster />
            </ConsolePreferencesProvider>
          </SettingsDraftNavigationProvider>
        ),
      },
    ], { initialEntries: [initialEntry] });

    const rendered = render(
      <QueryClientProvider client={queryClient}>
        <RouterProvider router={router} />
      </QueryClientProvider>,
    );
    return { ...rendered, queryClient, router };
  }

  it("工作区页面运行期 Mutation 返回 401 且 /api/v1/auth/me 确认过期时，清理缓存并 replace 跳回登录页且不残留 toast", async () => {
    endpointBehaviors["/api/v1/test/probe"] = async () => jsonEnvelope({ items: ["ok"] });
    const { queryClient, router } = mountWithRouter("/w/ws-1/tasks?status=open");

    await screen.findByRole("heading", { name: "Workspace probe" });
    await waitFor(() => expect(screen.getByTestId("probe-data").textContent).toBe("loaded"));
    const authCallsBeforeExpire = authMeCalls;

    authBehavior = async () => jsonEnvelope(null, 401, "auth.unauthenticated", "Authentication required");
    endpointBehaviors["/api/v1/task/create"] = async () => jsonEnvelope(null, 401, "auth.unauthenticated", "Authentication required");

    screen.getByRole("button", { name: "提交变更" }).click();

    expect(await screen.findByRole("heading", { name: "Login page" })).toBeTruthy();
    expect(screen.getByTestId("login-location").textContent).toBe("/login?next=%2Fw%2Fws-1%2Ftasks%3Fstatus%3Dopen");
    expect(authMeCalls).toBe(authCallsBeforeExpire + 1);
    expect(queryClient.getQueryData(["workspace-probe", "ws-1"])).toBeUndefined();
    expect(router.state.historyAction).toBe("REPLACE");
    expect(screen.queryByText("操作失败")).toBeNull();
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 20)); });
    expect(screen.queryByText("操作失败")).toBeNull();
  });

  it("空闲状态 ConsoleState SSE 收到 401 或非 workspace 的 state.access-revoked 时自动跳回登录页", async () => {
    endpointBehaviors["/api/v1/test/probe"] = async () => jsonEnvelope({ items: ["ok"] });
    const first = mountWithRouter("/w/ws-1/tasks");
    await screen.findByRole("heading", { name: "Workspace probe" });
    await waitFor(() => expect(stateStreams).toHaveLength(1));

    authBehavior = async () => jsonEnvelope(null, 401, "auth.unauthenticated");
    await act(async () => {
      stateStreams[0]!.enqueue(encoder.encode('id: cp-2\nevent: state.access-revoked\ndata: {"eventId":"cp-2","type":"state.access-revoked","resourceId":"","revision":"2","payload":{"scope":"user"}}\n\n'));
    });

    expect(await screen.findByRole("heading", { name: "Login page" })).toBeTruthy();
    expect(screen.getByTestId("login-location").textContent).toBe("/login?next=%2Fw%2Fws-1%2Ftasks");
    first.unmount();

    // 另一连接在重连握手阶段收到 HTTP 401 时同样自动跳回登录页。
    authBehavior = async () => jsonEnvelope(validIdentity);
    mountWithRouter("/w/ws-1/tasks?tab=all");
    await screen.findByRole("heading", { name: "Workspace probe" });
    await waitFor(() => expect(stateStreams).toHaveLength(2));

    authBehavior = async () => jsonEnvelope(null, 401, "auth.unauthenticated");
    stateStreamBehavior = async () => new Response("unauthorized", { status: 401 });
    await act(async () => {
      stateStreams[1]!.error(new Error("connection lost"));
    });
    expect(await screen.findByRole("heading", { name: "Login page" }, { timeout: 3000 })).toBeTruthy();
  });

  it("存在未保存设置草稿时，会话过期直接跳转登录页而不被草稿弹窗阻塞", async () => {
    endpointBehaviors["/api/v1/test/probe"] = async () => jsonEnvelope({ items: ["ok"] });
    mountWithRouter("/w/ws-1/tasks", true);

    await screen.findByRole("heading", { name: "Workspace probe" });
    authBehavior = async () => jsonEnvelope(null, 401, "auth.unauthenticated");
    endpointBehaviors["/auth/password"] = async () => new Response(JSON.stringify({ code: "unauthorized" }), { status: 401, headers: { "Content-Type": "application/json" } });

    screen.getByRole("button", { name: "修改密码" }).click();

    expect(await screen.findByRole("heading", { name: "Login page" })).toBeTruthy();
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("403、workspace 级撤权、局部 401 但会话仍有效、以及 503 复验失败时均不误跳登录页", async () => {
    endpointBehaviors["/api/v1/test/probe"] = async () => jsonEnvelope({ items: ["ok"] });
    mountWithRouter("/w/ws-1/tasks");

    await screen.findByRole("heading", { name: "Workspace probe" });
    await waitFor(() => expect(stateStreams).toHaveLength(1));
    const initialAuthCalls = authMeCalls;

    // 1. 403 仅表示权限不足，不触发登录跳转。
    endpointBehaviors["/api/v1/test/probe"] = async () => jsonEnvelope(null, 403, "forbidden");
    screen.getByRole("button", { name: "刷新查询" }).click();
    await act(async () => { await Promise.resolve(); });
    expect(authMeCalls).toBe(initialAuthCalls);
    expect(screen.getByRole("heading", { name: "Workspace probe" })).toBeTruthy();

    // 2. workspace 范围撤权不触发登录跳转。
    await act(async () => {
      stateStreams[0]!.enqueue(encoder.encode('id: cp-2\nevent: state.access-revoked\ndata: {"eventId":"cp-2","type":"state.access-revoked","resourceId":"","revision":"2","payload":{"scope":"workspace"}}\n\n'));
    });
    expect(authMeCalls).toBe(initialAuthCalls);
    expect(screen.getByRole("heading", { name: "Workspace probe" })).toBeTruthy();

    // 3. 局部接口返回 401 但 /api/v1/auth/me 仍返回 200 时不踢出，且保留原错误提示。
    endpointBehaviors["/api/v1/test/probe"] = async () => jsonEnvelope(null, 401, "upstream.unauthorized");
    endpointBehaviors["/api/v1/task/create"] = async () => jsonEnvelope(null, 401, "upstream.unauthorized");
    authBehavior = async () => jsonEnvelope(validIdentity);
    screen.getByRole("button", { name: "提交变更" }).click();
    await waitFor(() => expect(authMeCalls).toBe(initialAuthCalls + 1));
    expect(screen.getByRole("heading", { name: "Workspace probe" })).toBeTruthy();
    expect(await screen.findByText("操作失败")).toBeTruthy();

    // 4. 并发多个 401 且 /api/v1/auth/me 返回 503 时只复验一次且保留当前工作台。
    authBehavior = async () => jsonEnvelope(null, 503, "service.unavailable");
    endpointBehaviors["/api/v1/task/create"] = async () => jsonEnvelope(null, 401, "auth.unauthenticated");
    screen.getByRole("button", { name: "刷新查询" }).click();
    screen.getByRole("button", { name: "提交变更" }).click();
    await waitFor(() => expect(authMeCalls).toBe(initialAuthCalls + 2));
    expect(screen.getByRole("heading", { name: "Workspace probe" })).toBeTruthy();
    expect(screen.queryByRole("heading", { name: "Login page" })).toBeNull();
  });

  it("在免检路径 /invite 下收到 401 不触发自动跳转", async () => {
    endpointBehaviors["/api/v1/test/invite-action"] = async () => jsonEnvelope(null, 401, "auth.unauthenticated");
    const invite = mountWithRouter("/invite/tok-1");
    await screen.findByRole("heading", { name: "Invite page" });
    const callsAfterInviteMount = authMeCalls;
    screen.getByRole("button", { name: "触发请求" }).click();
    await act(async () => { await Promise.resolve(); });
    expect(authMeCalls).toBe(callsAfterInviteMount);
    expect(screen.getByTestId("invite-location").textContent).toBe("/invite/tok-1");
    invite.unmount();
  });
});
