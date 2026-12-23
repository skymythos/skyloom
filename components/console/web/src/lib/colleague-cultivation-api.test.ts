import { beforeEach, describe, expect, it, vi } from "vitest";
import { httpClient } from "../api/client";
import { colleagueApi } from "./colleague-api";

vi.mock("../api/client", () => ({ httpClient: vi.fn() }));
vi.mock("./http-api", () => ({ getMarketplaceAsset: vi.fn() }));
const target = { ownerId: "owner", workspaceId: "ws", employeeId: "employee" };
const command = { ...target, expectedRevision: 4, idempotencyKey: "cultivation-4" };
const state = { employeeId: "employee", revision: 5, baseEmployeeRevision: 8, materials: [], guidance: "", changes: [] };
beforeEach(() => { vi.resetAllMocks(); vi.mocked(httpClient).mockResolvedValue({ code: "ok", info: "", data: state }); });

describe("培养 OpenAPI 适配", () => {
  it("读取使用工作区与取消信号，不把客户端owner作为权限", async () => {
    const signal = new AbortController().signal;
    expect(await colleagueApi.cultivation!(target, signal)).toEqual(state);
    const [url, options] = vi.mocked(httpClient).mock.calls[0];
    const parsed = new URL(url, "https://fixture.local");
    expect(parsed.pathname).toBe("/api/v1/cultivation/get");
    expect(Object.fromEntries(parsed.searchParams)).toEqual({ employeeId: "employee", workspaceId: "ws" });
    expect(options.signal).toBe(signal);
  });

  it.each(["save", "prepare", "edit", "verify", "apply"] as const)("%s保留CAS与幂等头，只提交可编辑协议字段", async kind => {
    let expected: Record<string, unknown> = { workspaceId: "ws", employeeId: "employee", expectedRevision: 4 };
    if (kind === "save") {
      expected = { ...expected, materials: [], guidance: "先核对来源" };
      await colleagueApi.saveCultivation!({ ...command, materials: [], guidance: "先核对来源" });
    } else if (kind === "prepare" || kind === "apply") {
      expected = { ...expected, expectedEmployeeRevision: 8 };
      await (kind === "prepare" ? colleagueApi.prepareCultivation! : colleagueApi.applyCultivation!)({ ...command, expectedEmployeeRevision: 8 });
    } else if (kind === "edit") {
      expected = { ...expected, changes: [{ id: "change", title: "检查来源", after: "标明出处", selected: true }] };
      await colleagueApi.editCultivation!({ ...command, changes: [{ id: "change", target: "role", title: "检查来源", before: "旧正文", after: "标明出处", skill: { kind: "skill", name: "private-skill", version: "1.0.0", digest: "sha256:original" }, remove: true, sources: ["private-material"], selected: true, verified: true }] });
    } else await colleagueApi.verifyCultivation!(command);
    const [url, options] = vi.mocked(httpClient).mock.calls[0];
    expect(url).toBe(`/api/v1/cultivation/${kind}`);
    expect(options.method).toBe("POST");
    expect(options.headers).toMatchObject({ "Idempotency-Key": command.idempotencyKey });
    expect(JSON.parse(options.body as string)).toEqual(expected);
  });

  it("服务端拒绝原样返回调用方，不伪造成功状态", async () => {
    const conflict = new Error("revision_conflict");
    vi.mocked(httpClient).mockRejectedValueOnce(conflict);
    await expect(colleagueApi.applyCultivation!({ ...command, expectedEmployeeRevision: 8 })).rejects.toBe(conflict);
  });
});
