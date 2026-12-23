import { beforeEach, expect, it, vi } from "vitest";
import { httpClient } from "../api/client";
import { employeeCultivationPropose } from "../api/generated/employee-cultivation/employee-cultivation";
import { commandOptions } from "./colleague-wire";

vi.mock("../api/client", () => ({ httpClient: vi.fn() }));
beforeEach(() => vi.resetAllMocks());

const input = {
  workspaceId: "ws1",
  employeeId: "employee1",
  expectedRevision: 3,
  expectedEmployeeRevision: 7,
  changes: [
    { target: "role" as const, title: "角色 Prompt 调整", after: "先核对来源" },
    { target: "skill" as const, skill: { kind: "skill" as const, name: "release-check", version: "1.0.0", digest: "sha256:check", assetId: "check" } },
    { target: "skill" as const, skill: { kind: "skill" as const, name: "legacy", version: "0.9.0", digest: "sha256:legacy" }, remove: true },
  ],
};

it("提案通过培养接口提交角色与 Skill 变更，并携带双版本", async () => {
  const state = {
    employeeId: "employee1",
    revision: 4,
    baseEmployeeRevision: 7,
    materials: [],
    guidance: "",
    changes: [{ id: "chg_abcdefabcdefabcdefabcdef", target: "role", title: "角色 Prompt 调整", before: "", after: "先核对来源", sources: [], selected: true, verified: false }],
  };
  vi.mocked(httpClient).mockResolvedValue({ code: "ok", info: "", data: state });
  const result = await employeeCultivationPropose(input, commandOptions("proposal-request-1"));
  const [url, init] = vi.mocked(httpClient).mock.calls[0];
  expect(url).toBe("/api/v1/cultivation/propose");
  expect(init.method).toBe("POST");
  expect(init.headers).toMatchObject({ "Idempotency-Key": "proposal-request-1" });
  expect(JSON.parse(init.body as string)).toEqual({
    employeeId: "employee1",
    workspaceId: "ws1",
    expectedRevision: 3,
    expectedEmployeeRevision: 7,
    changes: input.changes,
  });
  expect(result.data).toEqual(state);
});
