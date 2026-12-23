// @vitest-environment jsdom
import { webcrypto } from "node:crypto";
import { afterEach, expect, it, vi } from "vitest";
import { SessionFileCommands } from "./session-file-commands";

afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals(); sessionStorage.clear(); });

it.each(["unknown", "missing"])("真实HTTP facade在%s恢复时遵守GET与reconcile各自合同", async (mode) => {
  vi.stubGlobal("crypto", webcrypto);
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(true);
  const requests: Array<{ path: string; query: URLSearchParams; body: Record<string, unknown> }> = [];
  let requestId = "";
  const control = () => ({ resourceId: "resource", sourceFence: "source", generation: 7, fence: 0, state: "ready" });
  const receipt = (phase: string) => ({ resourceId: "resource", requestId, phase, path: "a.ts", revision: "verified", updatedAt: new Date().toISOString() });
  vi.stubGlobal("fetch", vi.fn(async (input: string, init?: RequestInit) => {
    const url = new URL(input, "http://localhost");
    const body = JSON.parse(String(init?.body ?? "{}")) as Record<string, unknown>;
    requests.push({ path: url.pathname, query: url.searchParams, body });
    const json = (data: unknown, status = 200, code = "ok") => new Response(JSON.stringify({ code, info: code, data }), { status });
    if (url.pathname.endsWith("-control")) return json(control());
    if (url.pathname.endsWith("/session-file-edit")) { requestId = String(body.requestId); throw new TypeError("lost response"); }
    if (url.pathname.endsWith("-edit-status")) return mode === "missing" ? json(null, 404, "workspace.not_found") : json(receipt("unknown"));
    if (url.pathname.endsWith("-edit-reconcile")) return json(mode === "missing" ? { ...receipt("rejected"), code: "not_started" } : { ...receipt("unknown"), reconciliation: "matched" });
    throw new Error(`unexpected route ${url.pathname}`);
  }));
  const commands = new SessionFileCommands(`http-${mode}`, "conversation");
  const intent = { workspaceId: `http-${mode}`, conversationId: "conversation", scope: "inputs" as const, action: "write" as const, path: "a.ts", revision: "before", contentBase64: "ZHJhZnQ=" };
  if (mode === "unknown") await expect(commands.execute(intent)).resolves.toMatchObject({ phase: "unknown", reconciliation: "matched", revision: "verified" });
  else await expect(commands.execute(intent)).rejects.toMatchObject({ code: "workspace.not_started" });
  const lookup = requests.find((request) => request.path.endsWith("-edit-status"))!;
  expect([...lookup.query.keys()].sort()).toEqual(["clientId", "conversationId", "requestId", "scope", "workspaceId"]);
  expect(lookup.query.get("requestId")).toBe(requestId);
  expect(requests.find((request) => request.path.endsWith("-edit-reconcile"))?.body).toMatchObject({ requestId, resourceId: "resource", sourceFence: "source", generation: 7 });
  expect(requests.filter((request) => request.path.endsWith("/session-file-edit"))).toHaveLength(1);
  expect(requests.some((request) => /control-(acquire|renew|release)$/.test(request.path))).toBe(false);
  const write = requests.find((request) => request.path.endsWith("/session-file-edit"))!;
  expect(write.body).not.toHaveProperty("grantId");
  expect(write.body).not.toHaveProperty("fence");
});

it("unknown文件回执不会成为聊天、Task继续或VS Code的前置条件", async () => {
  vi.stubGlobal("crypto", webcrypto);
  vi.spyOn(navigator, "onLine", "get").mockReturnValue(true);
  const receipt = { resourceId: "resource", requestId: "unknown-id", phase: "unknown" as const, path: "a.ts", updatedAt: new Date().toISOString() };
  const transport = {
    getControl: vi.fn().mockResolvedValue({ resourceId: "resource", sourceFence: "source", generation: 7, fence: 0, state: "ready" }),
    edit: vi.fn().mockResolvedValue(receipt), status: vi.fn().mockResolvedValue(receipt),
    reconcile: vi.fn().mockResolvedValue({ ...receipt, reconciliation: "conflict" }),
  };
  const commands = new SessionFileCommands("pending-workspace", "conversation", transport);
  await expect(commands.execute({ workspaceId: "pending-workspace", conversationId: "conversation", scope: "inputs", action: "write", path: "a.ts", revision: "v1", contentBase64: "eA==" })).rejects.toMatchObject({ receipt: { phase: "unknown" } });
  const fetchMock = vi.fn().mockImplementation(async () => new Response(JSON.stringify({ code: "ok", data: {} })));
  vi.stubGlobal("fetch", fetchMock);
  const { requestHTTP } = await import("./http-api");
  const { projectIDEApi } = await import("./project-ide-api");
  await requestHTTP("chat.send", { workspaceId: "pending-workspace", conversationId: "conversation", text: "continue" });
  await requestHTTP("worknode.resume", { workspaceId: "pending-workspace", taskId: "task", workNodeId: "stage" });
  await requestHTTP("agentIDE.acquire", { workspaceId: "pending-workspace", taskId: "task", workNodeId: "stage", attempt: 1, runtimeGeneration: 1 });
  await projectIDEApi.open({ workspaceId: "pending-workspace", conversationId: "conversation" });
  expect(fetchMock.mock.calls.map(([url]) => url)).toEqual([
    "/api/v1/chat/send", "/api/v1/worknode/resume", "/api/v1/agent-ide/acquire",
    "/api/v1/chat/project-ide/workspaces/pending-workspace/conversations/conversation/open",
  ]);
  expect(transport.status).not.toHaveBeenCalled();
  expect(transport.reconcile).not.toHaveBeenCalled();
  expect(transport.edit).toHaveBeenCalledOnce();
});
