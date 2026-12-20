import { beforeEach, expect, it, vi } from "vitest";
import { personalInstructionsGet, personalInstructionsSave } from "../api/generated/identity/identity";
import { getPersonalInstructions, savePersonalInstructions } from "./personal-instructions";

vi.mock("../api/generated/identity/identity", () => ({ personalInstructionsGet: vi.fn(), personalInstructionsSave: vi.fn() }));
const data = { userId: "alice", text: "  文本\n", enabled: true, revision: 2, updatedAt: "now" };
beforeEach(() => vi.resetAllMocks());
it("验证本人响应并只提交授权字段", async () => {
  vi.mocked(personalInstructionsGet).mockResolvedValue({ code: "ok", info: "", data });
  vi.mocked(personalInstructionsSave).mockResolvedValue({ code: "ok", info: "", data });
  expect(await getPersonalInstructions("alice")).toEqual(data);
  const input = { text: data.text, enabled: true, expectedRevision: 1, userId: "other" };
  expect(await savePersonalInstructions("alice", input)).toEqual(data);
  expect(personalInstructionsSave).toHaveBeenCalledWith({ text: data.text, enabled: true, expectedRevision: 1 }, { signal: undefined });
});
it.each([undefined, null, [], { ...data, userId: undefined }, { ...data, userId: "" }, { ...data, revision: -1 }, { ...data, revision: Number.MAX_SAFE_INTEGER + 1 }, { ...data, enabled: "true" }, { ...data, userId: "bob", enabled: "true" }])("畸形响应归类为可重试错误", async value => {
  vi.mocked(personalInstructionsGet).mockResolvedValue({ code: "ok", info: "", data: value as typeof data });
  await expect(getPersonalInstructions("alice")).rejects.toMatchObject({ status: 502, code: "personal_instructions.invalid_response" });
});
it("完整响应的身份不匹配触发访问失效", async () => {
  vi.mocked(personalInstructionsGet).mockResolvedValue({ code: "ok", info: "", data: { ...data, userId: "bob" } });
  await expect(getPersonalInstructions("alice")).rejects.toMatchObject({ status: 403, code: "personal_instructions.identity_mismatch" });
});
it("传递网络错误而不伪装成空正文", async () => {
  vi.mocked(personalInstructionsGet).mockRejectedValue(new Error("offline"));
  await expect(getPersonalInstructions("alice")).rejects.toThrow("offline");
});
