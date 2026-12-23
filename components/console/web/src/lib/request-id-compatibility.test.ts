// @vitest-environment jsdom
import { webcrypto } from "node:crypto";
import { readdirSync, readFileSync } from "node:fs";
import { join, relative } from "node:path";
import { afterEach, expect, it, vi } from "vitest";
import { saveLogicalEnvironment } from "./environment-config-api";
import { inviteWorkspaceMember } from "./workspace-access";
import { saveMemoryDistillation } from "./memory-distillation-api";

afterEach(() => vi.unstubAllGlobals());

it.each([
  ["环境保存", () => saveLogicalEnvironment({ environment: { name: "测试" }, expectedRevision: 0 })],
  ["成员邀请", () => inviteWorkspaceMember("workspace", "test@example.invalid", "workspace_member")],
  ["记忆蒸馏", () => saveMemoryDistillation({ enabled: false, expectedRevision: 0 })],
] as const)("%s 在 HTTP 浏览器能力下仍能发送保存请求", async (_, action) => {
  vi.stubGlobal("crypto", { getRandomValues: webcrypto.getRandomValues.bind(webcrypto) });
  const fetchMock = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ code: "ok", data: {} }) });
  vi.stubGlobal("fetch", fetchMock);
  await action();
  expect(fetchMock).toHaveBeenCalledOnce();
  const [, init] = fetchMock.mock.calls[0];
  expect(init.method).toBe("POST");
  expect(new Headers(init.headers).get("Idempotency-Key")).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
});

it("业务源码不得绕过统一 UUID 兼容入口", () => {
  const root = join(process.cwd(), "src");
  function scan(dir: string): string[] {
    return readdirSync(dir, { withFileTypes: true }).flatMap(entry => {
      const path = join(dir, entry.name);
      if (entry.isDirectory()) return scan(path);
      if (!/\.tsx?$/.test(path) || /\.test\.tsx?$/.test(path) || path === join(root, "lib/request-id.ts")) return [];
      return /\brandomUUID\b/.test(readFileSync(path, "utf8")) ? [relative(root, path)] : [];
    });
  }
  expect(scan(root)).toEqual([]);
});
