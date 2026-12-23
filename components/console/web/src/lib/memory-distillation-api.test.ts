import { afterEach, describe, expect, it, vi } from "vitest";
import { getMemoryDistillation, saveMemoryDistillation } from "./memory-distillation-api";
import { memoryDistillationGet, memoryDistillationSave } from "../api/generated/platform-config/platform-config";

vi.mock("../api/generated/platform-config/platform-config", () => ({
  memoryDistillationGet: vi.fn(),
  memoryDistillationSave: vi.fn(),
}));

afterEach(() => {
  vi.mocked(memoryDistillationGet).mockReset();
  vi.mocked(memoryDistillationSave).mockReset();
});

describe("memory distillation API", () => {
  it("通过生成合同读取标准 envelope", async () => {
    const overview = {
      enabled: false,
      revision: 0,
      source: "native",
      status: "disabled",
    };
    vi.mocked(memoryDistillationGet).mockResolvedValue({ code: "ok", info: "", data: overview } as never);
    await expect(getMemoryDistillation()).resolves.toEqual(overview);
    expect(memoryDistillationGet).toHaveBeenCalledWith();
  });

  it("通过生成合同保存，并附带幂等键", async () => {
    const overview = {
      enabled: true,
      revision: 2,
      source: "native",
      status: "ready",
    };
    vi.mocked(memoryDistillationSave).mockResolvedValue({ code: "ok", info: "", data: overview } as never);
    await expect(saveMemoryDistillation({ enabled: true, expectedRevision: 1 })).resolves.toEqual(overview);
    expect(memoryDistillationSave).toHaveBeenCalledWith({ enabled: true, expectedRevision: 1 }, { headers: { "Idempotency-Key": expect.any(String) } });
  });
});
