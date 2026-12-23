// @vitest-environment jsdom

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ConsolePreferencesProvider } from "../../components/console-preferences";
import { FusionAgentsApiProvider } from "../../lib/fusion-agents/api-context";
import type { FlowDefinition, Trigger } from "../../lib/fusion-agents/contract";
import { browserTimeZone, newSchedule } from "../../lib/fusion-agents/schedule";
import { MockFusionAgentsApi } from "../../lib/fusion-agents/test/mock-api";
import { SEED_FLOWS } from "../../lib/fusion-agents/test/mock-seed";
import { WhenSection } from "./flow-sections";

afterEach(() => {
  cleanup();
  window.localStorage.removeItem("fusion-language");
});

let latest: FlowDefinition;

function Host({ trigger, api }: { trigger: Trigger; api: MockFusionAgentsApi }) {
  const [flow, setFlow] = useState<FlowDefinition>(() => ({ ...SEED_FLOWS[0], trigger }));
  latest = flow;
  const [client] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: false } } }));
  return (
    <ConsolePreferencesProvider>
      <QueryClientProvider client={client}>
        <FusionAgentsApiProvider api={api}>
          <WhenSection flow={flow} update={(patch) => setFlow((current) => ({ ...current, ...patch }))} />
        </FusionAgentsApiProvider>
      </QueryClientProvider>
    </ConsolePreferencesProvider>
  );
}

function setup(trigger: Trigger = { ...newSchedule("UTC") }) {
  const api = new MockFusionAgentsApi({ stepMs: 0 });
  const preview = vi.spyOn(api, "previewSchedule");
  render(<Host trigger={trigger} api={api} />);
  return { user: userEvent.setup(), preview, api };
}

const cronText = () => screen.getByText((_, element) => element?.tagName === "CODE").textContent;

async function chooseFrequency(user: ReturnType<typeof userEvent.setup>, label: string) {
  await user.click(screen.getByRole("combobox", { name: "频率" }));
  await user.click(await screen.findByRole("option", { name: label }));
}

describe("schedule trigger editor", () => {
  it("switches between manual and schedule with the trigger tabs, and starts in the browser timezone", async () => {
    const { user } = setup({ kind: "manual" });
    expect(screen.getByText("保存后从页面手动运行，也可以展开下方配置，通过 API 调用。")).toBeTruthy();
    expect(screen.getByRole("tablist", { name: "触发方式" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "手动" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByText("事件类型")).toBeNull();
    await user.click(screen.getByRole("tab", { name: "定时" }));
    expect(screen.getByRole("tab", { name: "定时" }).getAttribute("aria-selected")).toBe("true");
    expect(latest.trigger).toMatchObject({ kind: "schedule", frequency: "daily", time: "09:00", timezone: browserTimeZone() });
    expect(cronText()).toBe("0 9 * * *");
    await user.click(screen.getByRole("tab", { name: "手动" }));
    expect(latest.trigger).toEqual({ kind: "manual" });
    expect(screen.queryByRole("combobox", { name: "频率" })).toBeNull();
  });

  it("keeps the stored schedule while the schedule tab is selected", async () => {
    const stored = { ...newSchedule("Pacific/Chatham"), frequency: "custom" as const, cron: "0 9-17/2 * * 1-5" };
    setup(stored);
    expect(screen.getByRole("tab", { name: "定时" }).getAttribute("aria-selected")).toBe("true");
    expect(latest.trigger).toEqual(stored);
    expect(screen.getByRole("combobox", { name: "时区" }).textContent).toContain("Pacific/Chatham");
    expect((screen.getByRole("textbox", { name: "Cron" }) as HTMLInputElement).value).toBe("0 9-17/2 * * 1-5");
  });

  it("shows the deprecation notice for a webhook flow and switches it to manual", async () => {
    const { user } = setup({ kind: "webhook" });
    expect(screen.getByText("Webhook 触发已弃用")).toBeTruthy();
    expect(screen.getByText(/选择定时或 Connector 事件也会替换 Webhook/)).toBeTruthy();
    expect(screen.getByRole("tab", { name: "手动" }).getAttribute("aria-selected")).toBe("false");
    await user.click(screen.getByRole("button", { name: "改用 API 触发" }));
    expect(latest.trigger).toEqual({ kind: "manual" });
    expect(screen.queryByText("Webhook 触发已弃用")).toBeNull();
  });

  it("replaces the webhook when the schedule tab is selected", async () => {
    const { user } = setup({ kind: "webhook" });
    await user.click(screen.getByRole("tab", { name: "定时" }));
    expect(latest.trigger.kind).toBe("schedule");
    expect(screen.queryByText("Webhook 触发已弃用")).toBeNull();
  });

  it("builds weekday, weekly and hourly crons from the presets", async () => {
    const { user } = setup();
    await chooseFrequency(user, "工作日（周一至周五）");
    expect(cronText()).toBe("0 9 * * 1-5");
    await chooseFrequency(user, "每周");
    const days = screen.getByRole("toolbar", { name: "星期" });
    expect(within(days).getAllByRole("button").map((b) => b.textContent)).toEqual(["周一", "周二", "周三", "周四", "周五", "周六", "周日"]);
    await user.click(within(days).getByRole("button", { name: "周三" }));
    expect(cronText()).toBe("0 9 * * 1,3");
    await user.click(within(days).getByRole("button", { name: "周一" }));
    await user.click(within(days).getByRole("button", { name: "周三" }));
    // 最后一天不能取消。
    expect(within(days).getByRole("button", { name: "周三" }).getAttribute("aria-pressed")).toBe("true");
    expect(cronText()).toBe("0 9 * * 3");
    await user.click(screen.getByRole("combobox", { name: "时间：时" }));
    await user.click(await screen.findByRole("option", { name: "18" }));
    expect(cronText()).toBe("0 18 * * 3");
    await chooseFrequency(user, "每小时");
    expect(screen.queryByRole("group", { name: "时间" })).toBeNull();
    await user.click(screen.getByRole("combobox", { name: "分钟" }));
    await user.click(await screen.findByRole("option", { name: "第 15 分" }));
    expect(cronText()).toBe("15 * * * *");
    await chooseFrequency(user, "每分钟");
    expect(cronText()).toBe("* * * * *");
  });

  it("edits the cron in place, moves focus to the input and checks it like the server", async () => {
    const { user, preview } = setup({ ...newSchedule("UTC"), frequency: "weekdays" });
    await user.click(screen.getByRole("button", { name: "编辑 Cron" }));
    const input = screen.getByRole("textbox", { name: "Cron" }) as HTMLInputElement;
    expect(document.activeElement).toBe(input);
    expect(input.value).toBe("0 9 * * 1-5");
    expect(screen.getByRole("combobox", { name: "频率" }).textContent).toBe("自定义 Cron");
    await user.clear(input);
    await user.type(input, "0 9 * * MON");
    expect(screen.getByRole("alert").textContent).toBe("“星期”段无效。只能用数字、*、?、a-b、*/n、a-b/n 和逗号。");
    expect(input.getAttribute("aria-invalid")).toBe("true");
    expect(input.getAttribute("aria-describedby")).toBe(screen.getByRole("alert").id);
    await user.clear(input);
    await user.type(input, "0 9 *");
    expect(screen.getByRole("alert").textContent).toContain("Cron 要有 5 段");
    await user.clear(input);
    await user.type(input, "*/10 * * * *");
    expect(screen.queryByRole("alert")).toBeNull();
    await waitFor(() => expect(preview).toHaveBeenLastCalledWith("*/10 * * * *", "UTC"));
    // 输入期间不按每次按键请求，无效的 Cron 也不请求。
    expect(preview.mock.calls.every(([cron]) => cron === "0 9 * * 1-5" || cron === "*/10 * * * *")).toBe(true);
    expect(latest.trigger).toMatchObject({ frequency: "custom", cron: "*/10 * * * *" });
  });

  it("lists the next five runs from the API in the selected timezone with an explanation", async () => {
    const { user, preview } = setup({ ...newSchedule("UTC"), frequency: "minute" });
    const list = await screen.findByRole("list", { name: "接下来 5 次" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(5);
    expect(list.querySelector("time")?.getAttribute("dateTime")).toMatch(/^\d{4}-\d{2}-\d{2}T/);
    expect(preview).toHaveBeenCalledTimes(1);
    const help = screen.getByRole("button", { name: /按所选时区计算/ });
    await user.hover(help);
    expect((await screen.findByRole("tooltip")).textContent).toContain("跳过或排队");
  });

  it("reads each cron and timezone once and reuses the result", async () => {
    const { user, preview } = setup();
    await screen.findByRole("list", { name: "接下来 5 次" });
    await chooseFrequency(user, "工作日（周一至周五）");
    await waitFor(() => expect(preview).toHaveBeenCalledWith("0 9 * * 1-5", "UTC"));
    await chooseFrequency(user, "每天");
    await new Promise((resolve) => setTimeout(resolve, 500));
    expect(preview.mock.calls).toEqual([["0 9 * * *", "UTC"], ["0 9 * * 1-5", "UTC"]]);
  });

  it("changes the timezone with the searchable list", async () => {
    const { user, preview } = setup();
    await user.click(screen.getByRole("combobox", { name: "时区" }));
    await user.type(screen.getByRole("combobox", { name: "搜索时区" }), "Chatham");
    await user.click(await screen.findByRole("option", { name: /^\(GMT\+\d{2}:45\) Pacific\/Chatham$/ }));
    expect(latest.trigger).toMatchObject({ timezone: "Pacific/Chatham" });
    await waitFor(() => expect(preview).toHaveBeenLastCalledWith("0 9 * * *", "Pacific/Chatham"));
  });

  it("explains a server refusal and offers a retry for other failures", async () => {
    const { api } = setup({ ...newSchedule("UTC"), frequency: "custom", cron: "0 9 * * 1" });
    vi.spyOn(api, "previewSchedule").mockRejectedValue(Object.assign(new Error("invalid"), { status: 400 }));
    cleanup();
    render(<Host trigger={{ ...newSchedule("Mars/Olympus") }} api={api} />);
    expect((await screen.findByRole("alert")).textContent).toBe("服务端不接受这个 Cron 或时区。");
    vi.spyOn(api, "previewSchedule").mockRejectedValue(Object.assign(new Error("down"), { status: 503 }));
    cleanup();
    render(<Host trigger={{ ...newSchedule("UTC") }} api={api} />);
    expect(await screen.findByText("没能计算接下来的触发时间")).toBeTruthy();
    expect(screen.getByRole("button", { name: "重试" })).toBeTruthy();
  });

  it("uses a 12-hour time with AM and PM in English", async () => {
    window.localStorage.setItem("fusion-language", "en");
    const { user } = setup({ ...newSchedule("UTC"), time: "21:30" });
    expect(screen.getByRole("radio", { name: "PM" }).getAttribute("aria-checked")).toBe("true");
    await user.click(screen.getByRole("radio", { name: "AM" }));
    expect(cronText()).toBe("30 9 * * *");
    expect(screen.getByRole("button", { name: "Edit cron" })).toBeTruthy();
  });
});
