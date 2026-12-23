// @vitest-environment jsdom

import { afterEach, expect, it, vi } from "vitest";
import { getDevelopmentEnvironmentResourceUpgradePlan, upgradeDevelopmentEnvironmentResources } from "./http-api";

afterEach(() => vi.unstubAllGlobals());

it("个人开发机升配走正式 HTTP 合同，并提交用户确认的目录版本", async () => {
  const fetchMock = vi.fn(async (_url: string, _init: RequestInit) => ({ ok: true, json: async () => ({ code: "ok", info: "", data: { environmentId: "env-1" } }) }));
  vi.stubGlobal("fetch", fetchMock);
  await getDevelopmentEnvironmentResourceUpgradePlan();
  await upgradeDevelopmentEnvironmentResources("env-1", "enhanced", 7);
  expect(fetchMock.mock.calls.map(([url]) => url)).toEqual(["/api/v1/development-environment/resource-upgrade-plan", "/api/v1/development-environment/resource-upgrade"]);
  expect(fetchMock.mock.calls[0][1].method).toBe("GET");
  const command = fetchMock.mock.calls[1][1];
  expect(command.method).toBe("POST");
  expect(JSON.parse(command.body as string)).toEqual({ id: "env-1", size: "enhanced", expectedRevision: 7 });
  expect(new Headers(command.headers).has("Idempotency-Key")).toBe(true);
});
