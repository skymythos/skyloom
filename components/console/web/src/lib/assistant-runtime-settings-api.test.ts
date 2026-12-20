import { afterEach, describe, expect, it, vi } from "vitest";
import { getAssistantRuntimeSettings, saveAssistantRuntimeSettings } from "./assistant-runtime-settings-api";
import { assistantRuntimeSettingsGet, assistantRuntimeSettingsSave } from "../api/generated/platform-config/platform-config";

vi.mock("../api/generated/platform-config/platform-config", () => ({
  assistantRuntimeSettingsGet: vi.fn(),
  assistantRuntimeSettingsSave: vi.fn(),
}));

afterEach(() => {
  vi.mocked(assistantRuntimeSettingsGet).mockReset();
  vi.mocked(assistantRuntimeSettingsSave).mockReset();
});

describe("assistant runtime settings API", () => {
  it("通过生成合同读取平台超时配置", async () => {
    const settings = {
      turnTimeoutMinutes: 15,
      defaultMinutes: 15,
      minMinutes: 1,
      maxMinutes: 60,
      revision: 0,
    };
    vi.mocked(assistantRuntimeSettingsGet).mockResolvedValue({ code: "ok", info: "", data: settings } as never);
    await expect(getAssistantRuntimeSettings()).resolves.toEqual(settings);
    expect(assistantRuntimeSettingsGet).toHaveBeenCalledWith();
  });

  it("通过生成合同保存并附带幂等键", async () => {
    const saved = {
      turnTimeoutMinutes: 25,
      defaultMinutes: 15,
      minMinutes: 1,
      maxMinutes: 60,
      revision: 1,
    };
    vi.mocked(assistantRuntimeSettingsSave).mockResolvedValue({ code: "ok", info: "", data: saved } as never);
    await expect(saveAssistantRuntimeSettings({ turnTimeoutMinutes: 25, expectedRevision: 0 })).resolves.toEqual(saved);
    expect(assistantRuntimeSettingsSave).toHaveBeenCalledWith(
      { turnTimeoutMinutes: 25, expectedRevision: 0 },
      { headers: { "Idempotency-Key": expect.any(String) } },
    );
  });
});
