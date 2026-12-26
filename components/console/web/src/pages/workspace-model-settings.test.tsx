// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import * as settingsApi from "../lib/workspace-settings-api";
import type { ModelProfile, WorkspaceModelPolicy } from "../lib/types";
import { WorkspaceModelSettings } from "./workspace-model-settings";

vi.mock("../lib/auth-api", () => ({
  AUTH_ME_QUERY_KEY: ["auth", "me"] as const,
  useCurrentIdentity: () => ({ data: { userId: "u-1", platformRole: "member" } }),
}));
vi.mock("../lib/http-api", () => ({
  listAvailableModels: vi.fn(),
  listWorkspaceModelPolicies: vi.fn(),
  saveWorkspaceModelPolicy: vi.fn(),
}));
vi.mock("../lib/workspace-settings-api", () => ({
  getWorkspaceModelDefault: vi.fn(),
  selectWorkspaceModelDefault: vi.fn(),
}));

let client: QueryClient;

beforeEach(() => {
  vi.resetAllMocks();
  client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
});

afterEach(() => {
  cleanup();
  client.clear();
});

describe("WorkspaceModelSettings", () => {
  it("updates cached model policy revision immediately on save before refetch settles", async () => {
    const user = userEvent.setup();
    const models: ModelProfile[] = [
      { gatewayId: "gw-1", gatewayName: "Primary", providerId: "openai", logicalName: "gpt-5", modelId: "gpt-5", protocol: "openai-responses" },
    ];
    const initialPolicy: WorkspaceModelPolicy = {
      workspaceId: "ws-1",
      modelKey: "gw-1:gpt-5",
      enabled: true,
      monthlyTokenLimit: 1000,
      monthlyCostLimitUsd: 10,
      revision: 1,
      updatedAt: "2026-12-01T00:00:00Z",
      updatedBy: "u-1",
    };
    const savedPolicy: WorkspaceModelPolicy = {
      ...initialPolicy,
      monthlyTokenLimit: 2000,
      revision: 2,
    };

    vi.mocked(api.listAvailableModels).mockResolvedValue(models);
    let policyFetchCount = 0;
    vi.mocked(api.listWorkspaceModelPolicies).mockImplementation(() => {
      policyFetchCount += 1;
      if (policyFetchCount === 1) return Promise.resolve([initialPolicy]);
      // Keep invalidation refetch pending to verify optimistic/in-place cache update works immediately.
      return new Promise<WorkspaceModelPolicy[]>(() => undefined);
    });
    vi.mocked(settingsApi.getWorkspaceModelDefault).mockResolvedValue({ workspaceId: "ws-1", modelKey: "", revision: 0 });
    vi.mocked(api.saveWorkspaceModelPolicy).mockResolvedValue(savedPolicy);

    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <WorkspaceModelSettings workspaceId="ws-1" />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await user.click(await screen.findByRole("button", { name: "配置额度" }));
    const tokenInput = await screen.findByLabelText("每月 Token 上限");
    await user.clear(tokenInput);
    await user.type(tokenInput, "2000");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "保存设置" }));

    await waitFor(() => expect(api.saveWorkspaceModelPolicy).toHaveBeenCalledWith(expect.objectContaining({
      modelKey: "gw-1:gpt-5",
      monthlyTokenLimit: 2000,
      expectedRevision: 1,
    })));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());

    const cached = client.getQueryData<WorkspaceModelPolicy[]>(["workspace-model-policies", "ws-1"]);
    expect(cached?.[0]?.revision).toBe(2);
    expect(cached?.[0]?.monthlyTokenLimit).toBe(2000);

    // Reopening immediately should send expectedRevision: 2 instead of stale 1.
    vi.mocked(api.saveWorkspaceModelPolicy).mockResolvedValueOnce({ ...savedPolicy, monthlyTokenLimit: 3000, revision: 3 });
    await user.click(screen.getByRole("button", { name: "配置额度" }));
    const tokenInputAgain = await screen.findByLabelText("每月 Token 上限");
    await user.clear(tokenInputAgain);
    await user.type(tokenInputAgain, "3000");
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "保存设置" }));

    await waitFor(() => expect(api.saveWorkspaceModelPolicy).toHaveBeenNthCalledWith(2, expect.objectContaining({
      modelKey: "gw-1:gpt-5",
      monthlyTokenLimit: 3000,
      expectedRevision: 2,
    })));
  });

  it("normalizes leading zeros when appending digits to zero quota inputs while keeping clear and decimals", async () => {
    const user = userEvent.setup();
    const models: ModelProfile[] = [
      { gatewayId: "gw-1", gatewayName: "Primary", providerId: "openai", logicalName: "gpt-5", modelId: "gpt-5", protocol: "openai-responses" },
    ];
    vi.mocked(api.listAvailableModels).mockResolvedValue(models);
    vi.mocked(api.listWorkspaceModelPolicies).mockResolvedValue([
      {
        workspaceId: "ws-1",
        modelKey: "gw-1:gpt-5",
        enabled: true,
        monthlyTokenLimit: 0,
        monthlyCostLimitUsd: 0,
        revision: 1,
        updatedAt: "2026-12-01T00:00:00Z",
        updatedBy: "u-1",
      },
    ]);
    vi.mocked(settingsApi.getWorkspaceModelDefault).mockResolvedValue({ workspaceId: "ws-1", modelKey: "", revision: 0 });

    render(
      <QueryClientProvider client={client}>
        <MemoryRouter>
          <WorkspaceModelSettings workspaceId="ws-1" />
        </MemoryRouter>
      </QueryClientProvider>,
    );

    await user.click(await screen.findByRole("button", { name: "配置额度" }));
    const tokenInput = await screen.findByLabelText("每月 Token 上限") as HTMLInputElement;
    const costInput = await screen.findByLabelText("每月费用上限（USD）") as HTMLInputElement;

    await user.type(tokenInput, "25");
    expect(tokenInput.value).toBe("25");
    await user.clear(tokenInput);
    expect(tokenInput.value).toBe("");

    await user.type(costInput, "5");
    expect(costInput.value).toBe("5");
    await user.clear(costInput);
    await user.type(costInput, "0.25");
    expect(costInput.value).toBe("0.25");
  });
});
