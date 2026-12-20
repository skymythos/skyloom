// @vitest-environment jsdom

import { afterEach, expect, it, vi } from "vitest";
import { discoverEmbeddingGatewayModels, discoverLLMGatewayModels, getEmbeddingGatewayOptions, probeEmbeddingGateway, saveEmbeddingConnection } from "./http-api";

afterEach(() => vi.unstubAllGlobals());

it("Embedding 来源和原子保存走正式 HTTP 合同，Header Value 原样发送", async () => {
  const input = { gatewayId: "custom-embedding", baseUrl: "https://embedding.example.test/v1", headerKey: "X-API-Key", headerValue: " fixture-value " };
  const gateway = { id: input.gatewayId, source: "custom" as const, name: "Embedding Gateway", baseUrl: input.baseUrl, models: [{ providerId: "openai", modelId: "BAAI/bge-m3", embeddingDimension: 1024 }] };
  const fetchMock = vi.fn(async () => ({ ok: true, json: async () => ({ code: "ok", data: {} }) }));
  vi.stubGlobal("fetch", fetchMock);
  await getEmbeddingGatewayOptions();
  await discoverEmbeddingGatewayModels(input);
  await probeEmbeddingGateway({ ...input, modelId: "BAAI/bge-m3" });
  const request = { gateway, expectedRevision: 3, credential: { headerKey: input.headerKey, headerValue: input.headerValue, expectedRevision: 2 } };
  await saveEmbeddingConnection(request);
  const calls = fetchMock.mock.calls as unknown as [string, RequestInit][];
  expect(calls.map(([url]) => url)).toEqual(["/api/v1/embedding-gateway/options", "/api/v1/embedding-gateway/discover-models", "/api/v1/embedding-gateway/probe", "/api/v1/embedding-gateway/save-connection"]);
  expect(calls[0][1].method).toBe("GET");
  expect(JSON.parse(calls[1][1].body as string)).toEqual(input);
  expect(JSON.parse(calls[2][1].body as string)).toEqual({ ...input, modelId: "BAAI/bge-m3" });
  expect(JSON.parse(calls[3][1].body as string)).toEqual(request);
});

it("模型发现通过实际 HTTP 请求启用元数据并保留规范化字段", async () => {
  const data = [{ modelId: "model-a", contextWindowTokens: 128000, pricing: { inputUsdPerMillion: 1.25, outputUsdPerMillion: 5 }, supportedProtocols: ["anthropic-messages"] }];
  const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
    expect(url).toContain("/llm-gateway/discover-models");
    expect(JSON.parse(init.body as string)).toEqual({ baseUrl: "https://api.apigo.ai", gatewayId: "platform", includeMetadata: true });
    return { ok: true, json: async () => ({ code: "ok", info: "", data, total: 1 }) };
  });
  vi.stubGlobal("fetch", fetchMock);
  await expect(discoverLLMGatewayModels({ baseUrl: "https://api.apigo.ai", gatewayId: "platform" })).resolves.toEqual(data);
  expect(fetchMock).toHaveBeenCalledTimes(1);
});

it("旧字符串目录仍可读取，Embedding 请求维持原合同", async () => {
  const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
    if (url.includes("/embedding-gateway/")) expect(JSON.parse(init.body as string)).not.toHaveProperty("includeMetadata");
    return { ok: true, json: async () => ({ code: "ok", info: "", data: ["model-a"], total: 1 }) };
  });
  vi.stubGlobal("fetch", fetchMock);
  await expect(discoverLLMGatewayModels({ baseUrl: "https://gateway.example" })).resolves.toEqual([{ modelId: "model-a" }]);
  await expect(discoverEmbeddingGatewayModels({ baseUrl: "https://gateway.example" })).resolves.toEqual(["model-a"]);
});
