// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { createRequestId } from "./request-id";

afterEach(() => vi.unstubAllGlobals());

it("支持原生 UUID 时直接使用浏览器实现", () => {
  const randomUUID = vi.fn(() => "5fca686d-7328-440b-9c2c-ac254e397a68");
  vi.stubGlobal("crypto", { randomUUID });
  expect(createRequestId()).toBe("5fca686d-7328-440b-9c2c-ac254e397a68");
  expect(randomUUID).toHaveBeenCalledOnce();
});

it("兼容路径保留随机字节并设置 UUID v4 版本及变体", () => {
  const getRandomValues = vi.fn((bytes: Uint8Array) => bytes.fill(255));
  vi.stubGlobal("crypto", { getRandomValues });
  expect(createRequestId()).toBe("ffffffff-ffff-4fff-bfff-ffffffffffff");
  expect(getRandomValues).toHaveBeenCalledOnce();
});
