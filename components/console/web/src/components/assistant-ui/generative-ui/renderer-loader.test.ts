import { expect, it, vi } from "vitest";
import { createGenerativeRendererLoader, type GenerativeRenderer } from "./renderer-loader";

const Renderer: GenerativeRenderer = () => null;

it("并发卡片共享一次在途导入，成功组件供后续卡片同步读取", async () => {
  const importer = vi.fn(async () => ({ GenerativeUiRenderer: Renderer }));
  const loader = createGenerativeRendererLoader(importer);
  expect(loader.ready()).toBeUndefined();
  const first = loader.load();
  expect(loader.load()).toBe(first);
  await expect(first).resolves.toBe(Renderer);
  expect(loader.ready()).toBe(Renderer);
  await expect(loader.load()).resolves.toBe(Renderer);
  expect(importer).toHaveBeenCalledOnce();
});

it("失败请求不永久缓存，用户重试会重新调用相同导入器", async () => {
  const importer = vi.fn().mockRejectedValueOnce(new TypeError("network unavailable"))
    .mockResolvedValueOnce({ GenerativeUiRenderer: Renderer });
  const loader = createGenerativeRendererLoader(importer);
  await expect(loader.load()).rejects.toThrow("network unavailable");
  expect(loader.ready()).toBeUndefined();
  await expect(loader.load()).resolves.toBe(Renderer);
  expect(importer).toHaveBeenCalledTimes(2);
});
