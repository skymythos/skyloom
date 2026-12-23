import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  deleteEnvironmentVariable,
  listEnvironmentVariables,
  saveEnvironmentVariable,
  type EnvironmentVariable,
} from "./environment-config-api";
import { environmentVariableDrafts, newEnvironmentVariable } from "./environment-variable-draft";
import { EnvironmentVariableSaveError, saveEnvironmentVariableDrafts } from "./environment-variable-save";
vi.mock("./environment-config-api", () => ({
  deleteEnvironmentVariable: vi.fn(),
  listEnvironmentVariables: vi.fn(),
  saveEnvironmentVariable: vi.fn(),
}));
const saved = (key = "TOKEN", revision = 2): EnvironmentVariable => ({
  key,
  binding: { kind: "literal" },
  secret: true,
  configured: true,
  revision,
  resolution: { status: "resolved", secret: true, missingKeys: [] },
});
beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listEnvironmentVariables).mockResolvedValue([]);
});
describe("环境变量按版本保存", () => {
  it("原样保留已保存敏感值时不重写，也不向服务器提交空串", async () => {
    const current = [saved()];
    vi.mocked(listEnvironmentVariables).mockResolvedValue(current);
    expect(await saveEnvironmentVariableDrafts("personal:alice", environmentVariableDrafts(current), current)).toEqual(current);
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
    expect(listEnvironmentVariables).toHaveBeenCalledWith("personal:alice");
  });
  it("替换历史引用时只写实际值并保留CAS版本", async () => {
    const previous = { ...saved(), binding: { kind: "envRef" as const, key: "OLD_TOKEN" } };
    const variable = { ...environmentVariableDrafts([previous])[0], binding: { kind: "literal" as const, value: "env.NEXT" } };
    const updated = { ...previous, binding: variable.binding, revision: 3 };
    vi.mocked(saveEnvironmentVariable).mockResolvedValue(updated);
    vi.mocked(listEnvironmentVariables).mockResolvedValue([updated]);
    await saveEnvironmentVariableDrafts("workspace-env", [variable], [previous]);
    expect(saveEnvironmentVariable).toHaveBeenCalledExactlyOnceWith({
      environmentId: "workspace-env", key: "TOKEN", binding: { kind: "literal", value: "env.NEXT" }, secret: true, expectedRevision: 2,
    });
  });
  it("未修改历史引用时不发任何引用写请求", async () => {
    const previous = [{ ...saved(), binding: { kind: "envRef" as const, key: "MISSING" } }];
    await saveEnvironmentVariableDrafts("workspace-env", environmentVariableDrafts(previous), previous);
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
  });
  it.each(["新增", "修改"])("%s引用在任何删除或写入之前被拒绝", async (mode) => {
    const previous = [saved("DELETE_ME"), ...(mode === "修改" ? [{ ...saved("ALIAS"), binding: { kind: "envRef" as const, key: "OLD" } }] : [])];
    const drafts = [{ ...newEnvironmentVariable("ALIAS"), binding: { kind: "envRef" as const, key: "NEW" } }];
    await expect(saveEnvironmentVariableDrafts("workspace-env", drafts, previous)).rejects.toMatchObject({ messageKey: "environment.bindings.actualValueRequired" });
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
  });
  it("删除已保存变量使用原版本，不删其它环境", async () => {
    vi.mocked(deleteEnvironmentVariable).mockResolvedValue({ key: "TOKEN" });
    await saveEnvironmentVariableDrafts("workspace-env", [], [saved()]);
    expect(deleteEnvironmentVariable).toHaveBeenCalledExactlyOnceWith({
      environmentId: "workspace-env",
      key: "TOKEN",
      expectedRevision: 2,
    });
  });
  it("部分失败保留已完成写入的安全状态和版本，避免重试重复创建", async () => {
    const first = { ...newEnvironmentVariable("FIRST"), binding: { kind: "literal" as const, value: "one" } };
    const second = { ...newEnvironmentVariable("SECOND"), binding: { kind: "literal" as const, value: "two" } };
    vi.mocked(saveEnvironmentVariable).mockResolvedValueOnce(saved("FIRST", 1)).mockRejectedValueOnce(new Error("offline"));
    const failure = await saveEnvironmentVariableDrafts("personal:alice", [first, second], []).catch((error) => error);
    expect(failure).toBeInstanceOf(EnvironmentVariableSaveError);
    expect(failure.written).toEqual([saved("FIRST", 1)]);
    expect(JSON.stringify(failure.variables)).not.toContain("one");
    expect(listEnvironmentVariables).not.toHaveBeenCalled();
  });
});
