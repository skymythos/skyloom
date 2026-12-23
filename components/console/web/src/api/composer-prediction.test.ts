import { afterEach, expect, it, vi } from "vitest";
import { predictComposer } from "./composer-prediction";
afterEach(() => vi.unstubAllGlobals());
it("只发送身份定位并透传取消信号，读取响应信封", async () => {
  const fetchMock = vi.fn().mockResolvedValue(new Response(JSON.stringify({ code: "ok", info: "", data: { turnId: "t", revision: 1, text: "继续" } }), { status: 200 }));
  vi.stubGlobal("fetch", fetchMock); const signal = new AbortController().signal;
  const input = { workspaceId: "w", conversationId: "c", turnId: "t", revision: 1 };
  await expect(predictComposer(input, signal)).resolves.toEqual({ turnId: "t", revision: 1, text: "继续" });
  expect(fetchMock).toHaveBeenCalledWith("/api/v1/chat/composer-predict", expect.objectContaining({ method: "POST", body: JSON.stringify(input), signal, credentials: "same-origin" }));
});
