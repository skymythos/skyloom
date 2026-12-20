import { CancelledError } from "@tanstack/react-query";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { deleteEnvironmentVariable, saveEnvironmentVariable, type EnvironmentVariable } from "./environment-config-api";
import { environmentVariableDrafts, newEnvironmentVariable } from "./environment-variable-draft";
import { EnvironmentVariableSaveError } from "./environment-variable-save";
import { savePersonalEnvironmentVariables } from "./personal-environment-save";
vi.mock("./environment-config-api", () => ({ saveEnvironmentVariable: vi.fn(), deleteEnvironmentVariable: vi.fn() }));
const saved = (key: string, revision = 1): EnvironmentVariable => ({ key, secret: true, binding: { kind: "literal" }, configured: true, revision, resolution: { status: "resolved", secret: true, missingKeys: [] } });
const draft = (key: string, value = "private-value") => ({ ...newEnvironmentVariable(key), binding: { kind: "literal" as const, value } });
beforeEach(() => vi.resetAllMocks());
describe("个人环境按选择范围保存", () => {
  it("只写当前 MCP 的提交项，保留其他变量、传递原 CAS 版本", async () => {
    const current = [saved("WEATHER_TOKEN", 4), saved("OTHER_TOKEN", 7)];
    const updated = saved("WEATHER_TOKEN", 5);
    vi.mocked(saveEnvironmentVariable).mockResolvedValue(updated);
    const input = { ...environmentVariableDrafts(current)[0], binding: { kind: "literal" as const, value: "replacement" } };
    expect(await savePersonalEnvironmentVariables("personal-alice", [input], current)).toEqual([current[1], updated]);
    expect(saveEnvironmentVariable).toHaveBeenCalledExactlyOnceWith({ environmentId: "personal-alice", key: "WEATHER_TOKEN", binding: { kind: "literal", value: "replacement" }, secret: true, expectedRevision: 4 });
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
  });
  it("保留已保存敏感值和未修改的历史引用，不重写或复制凭据", async () => {
    const current = [saved("TOKEN"), { ...saved("ALIAS"), binding: { kind: "envRef" as const, key: "TOKEN" } }];
    expect(await savePersonalEnvironmentVariables("personal-alice", environmentVariableDrafts(current), current)).toEqual(current);
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
    expect(deleteEnvironmentVariable).not.toHaveBeenCalled();
  });
  it.each(["", "   "])("半填项在所有写入前被拒绝：%s", async value => {
    await expect(savePersonalEnvironmentVariables("personal-alice", [draft("FIRST"), draft("MISSING", value)], [])).rejects.toMatchObject({ messageKey: "personalEnvironment.valueRequired", values: { key: "MISSING" } });
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
  });
  it("非法或重复键在所有写入之前被拒绝", async () => {
    await expect(savePersonalEnvironmentVariables("personal-alice", [draft("FIRST"), draft("9BAD")], [])).rejects.toMatchObject({ messageKey: "environment.bindings.keyInvalid" });
    await expect(savePersonalEnvironmentVariables("personal-alice", [draft("FIRST"), draft("FIRST")], [])).rejects.toMatchObject({ messageKey: "environment.bindings.duplicate" });
    expect(saveEnvironmentVariable).not.toHaveBeenCalled();
  });
  it("失败携带已完成项的安全投影，重试只发送剩余项", async () => {
    const first = saved("FIRST"), second = saved("SECOND");
    vi.mocked(saveEnvironmentVariable).mockResolvedValueOnce(first).mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce(second);
    const written = vi.fn();
    const failure = await savePersonalEnvironmentVariables("personal-alice", [draft("FIRST", "first-secret"), draft("SECOND", "second-secret")], [], undefined, written).catch(error => error);
    expect(failure).toBeInstanceOf(EnvironmentVariableSaveError);
    expect(failure.written).toEqual([first]);
    expect(failure.variables).toEqual([first]);
    expect(JSON.stringify(failure.variables)).not.toContain("first-secret");
    expect(JSON.stringify(failure.variables)).not.toContain("second-secret");
    expect(written).toHaveBeenCalledExactlyOnceWith(first);
    expect(await savePersonalEnvironmentVariables("personal-alice", [draft("SECOND")], failure.variables)).toEqual([first, second]);
    expect(vi.mocked(saveEnvironmentVariable).mock.calls.map(([input]) => input.key)).toEqual(["FIRST", "SECOND", "SECOND"]);
  });
  it("撤权后的迟到写入不修改缓存，也不继续发送下一项", async () => {
    let active = true;
    vi.mocked(saveEnvironmentVariable).mockImplementation(async () => { active = false; return saved("FIRST"); });
    const onWritten = vi.fn();
    await expect(savePersonalEnvironmentVariables("personal-alice", [draft("FIRST"), draft("SECOND")], [], () => { if (!active) throw new CancelledError({ silent: true }); }, onWritten)).rejects.toBeInstanceOf(CancelledError);
    expect(saveEnvironmentVariable).toHaveBeenCalledTimes(1);
    expect(onWritten).not.toHaveBeenCalled();
  });
});
