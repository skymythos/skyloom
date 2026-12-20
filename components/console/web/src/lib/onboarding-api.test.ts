import { afterEach, expect, it, vi } from "vitest";
import { getOnboardingRequirements, getOnboardingState, saveOnboardingState } from "./onboarding-api";
import { listAllAvailableModels, getUserLLMCredentials } from "./http-api";

afterEach(() => vi.unstubAllGlobals());
it.each([true, false])("从正式只读接口取得部署要求：embeddingRequired=%s", async embeddingRequired => {
  const fetcher = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ code: "ok", info: "", data: { embeddingRequired } }) });
  vi.stubGlobal("fetch", fetcher);
  expect(await getOnboardingRequirements()).toEqual({ embeddingRequired });
  expect(fetcher.mock.calls[0][0]).toBe("/api/v1/account/onboarding-requirements");
  expect(fetcher.mock.calls[0][1].method).toBe("GET");
});
it.each([{}, { embeddingRequired: null }, { embeddingRequired: "false" }])("部署要求缺失或类型错误不能推断为禁用：%j", async data => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ code: "ok", info: "", data }) }));
  await expect(getOnboardingRequirements()).rejects.toThrow("onboarding_requirements_unavailable");
});
it("部署要求接口读取失败向上传播", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 503, headers: new Headers(), json: async () => ({ code: "identity.unavailable", info: "" }) }));
  await expect(getOnboardingRequirements()).rejects.toMatchObject({ status: 503 });
});
it("账户初始化状态使用正式 GET/POST 合同并只提交动作与 revision", async () => {
  const state = { version: 1, revision: 7, setupCompleted: true, tourCompleted: false, tourDismissed: false };
  const fetcher = vi.fn().mockResolvedValue({ ok: true, status: 200, json: async () => ({ code: "ok", info: "", data: state }) });
  vi.stubGlobal("fetch", fetcher);
  expect(await getOnboardingState()).toEqual(state);
  expect(await saveOnboardingState("complete-tour", 6)).toEqual(state);
  expect(fetcher.mock.calls[0][0]).toBe("/api/v1/account/onboarding-get");
  expect(fetcher.mock.calls[0][1].method).toBe("GET");
  expect(fetcher.mock.calls[1][0]).toBe("/api/v1/account/onboarding-save");
  expect(JSON.parse(fetcher.mock.calls[1][1].body)).toEqual({ action: "complete-tour", expectedRevision: 6 });
});
it("CAS 拒绝保留服务端分类，不能将冲突视为完成", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 409, headers: new Headers(), json: async () => ({ code: "identity.conflict", info: "revision_changed" }) }));
  await expect(saveOnboardingState("complete-setup", 0)).rejects.toMatchObject({ status: 409, code: "identity.conflict" });
});

it("全量目录和凭据读取后续页，保留第二个 Gateway", async () => {
  const fetcher = vi.fn(async (input: string) => {
    const url = new URL(input, "https://fusion.invalid");
    const page = Number(url.searchParams.get("page"));
    const size = Number(url.searchParams.get("size"));
    const data = Array.from({ length: 101 }, (_, index) => ({ gatewayId: index < 100 ? "first" : "second", configured: true }));
    return { ok: true, status: 200, json: async () => ({ code: "ok", info: "", total: data.length, data: data.slice((page - 1) * size, page * size) }) };
  });
  vi.stubGlobal("fetch", fetcher);
  expect((await listAllAvailableModels("")).at(-1)?.gatewayId).toBe("second");
  expect((await getUserLLMCredentials()).at(-1)?.gatewayId).toBe("second");
  expect(fetcher).toHaveBeenCalledTimes(4);
});
