// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as autopilotApi from "../api/generated/autopilot/autopilot";
import { getCoworkDashboard, type CoworkDashboard, type CoworkRun } from "../api/cowork";
import * as observabilityApi from "../lib/observability-api";
import { AgentCoworkDashboardPage, durationLabel } from "./agent-cowork-dashboard-page";
vi.mock("../api/cowork",()=>({getCoworkDashboard:vi.fn()}));
vi.mock("../api/generated/autopilot/autopilot", () => ({
  autopilotAgentsList: vi.fn(),
  autopilotSessionsList: vi.fn(),
}));
vi.mock("../lib/observability-api", () => ({
  getWorkspaceObservability: vi.fn(),
}));
const failure:CoworkRun={id:"run-failed",workspaceId:"w",definitionId:"daily-report",revision:2,digest:"d",status:"failed",createdAt:"2026-09-09T01:00:00Z",updatedAt:"2026-09-09T01:01:00Z",createdBy:"u",inputs:{},nodes:[],failure:"上游服务超时"};
const data:CoworkDashboard={definitions:4,publishedDefinitions:2,activeRuns:5,total:300,succeeded:200,failed:50,canceled:48,running:1,queued:0,canceling:1,averageDurationMs:90000,generatedAt:"2026-09-09T12:00:00Z",since:"2026-09-02T12:00:00Z",trend:[{start:"2026-09-02T12:00:00Z",total:300,succeeded:200,failed:50}],recentRuns:[failure],recentFailures:[failure]};
function Location(){return <output aria-label="当前地址">{useLocation().search}</output>;}
function renderPage(url="/w/w/cowork/dashboard"){
 const client=new QueryClient({defaultOptions:{queries:{retry:false,gcTime:0}}});
 render(<QueryClientProvider client={client}><MemoryRouter initialEntries={[url]}><Routes><Route path="/w/:workspaceId/cowork/dashboard" element={<><AgentCoworkDashboardPage/><Location/></>}/></Routes></MemoryRouter></QueryClientProvider>);
}
beforeEach(() => {
  vi.mocked(getCoworkDashboard).mockResolvedValue(data);
  vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
  vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({ code: "ok", info: "", data: [], total: 0 });
  vi.mocked(observabilityApi.getWorkspaceObservability).mockRejectedValue(new Error("unused"));
});
afterEach(()=>{cleanup();vi.clearAllMocks();});
describe("Cowork dashboard",()=>{
 it("shows server aggregates, excludes cancellation from success rate and links failures",async()=>{
  renderPage();await screen.findByText("80.0%");
  expect(getCoworkDashboard).toHaveBeenCalledWith("w","7d");
  expect(screen.getByText("1.5 分钟")).toBeTruthy();
  expect(screen.getByRole("img",{name:/共 300 次/})).toBeTruthy();
  const failures=screen.getByRole("region",{name:/最近失败/});
  expect(within(failures).getByRole("link").getAttribute("href")).toBe("/w/w/agents/runs/run-failed");
  expect(within(failures).getByText("上游服务超时")).toBeTruthy();
  expect(screen.queryByText("尚未接入")).toBeNull();
 });
 it("persists period in URL, supports keyboard selection, disclosure and refresh",async()=>{
  const user=userEvent.setup();renderPage("/w/w/cowork/dashboard?period=24h");await screen.findByText("80.0%");
  expect(getCoworkDashboard).toHaveBeenLastCalledWith("w","24h");
  const select=screen.getByRole("combobox",{name:"统计时间范围"});select.focus();await user.keyboard("{Enter}");
  await user.click(screen.getByRole("option",{name:"最近 30 天"}));
  await screen.findByText("?period=30d");expect(getCoworkDashboard).toHaveBeenLastCalledWith("w","30d");
  await user.click(screen.getByRole("button",{name:"查看趋势数据"}));expect(screen.getByRole("table",{name:"运行趋势明细"})).toBeTruthy();
  const calls=vi.mocked(getCoworkDashboard).mock.calls.length;
  await user.click(screen.getByRole("button",{name:"刷新"}));expect(vi.mocked(getCoworkDashboard).mock.calls.length).toBeGreaterThan(calls);
 });
 it("shows no invented percentage or duration for empty data",async()=>{
  vi.mocked(getCoworkDashboard).mockResolvedValue({...data,total:0,succeeded:0,failed:0,canceled:0,queued:0,running:0,canceling:0,averageDurationMs:null,recentRuns:[],recentFailures:[],trend:[]});
  renderPage();await screen.findByText("这个时间范围还没有运行");expect(screen.queryByText("0.0%")).toBeNull();expect(screen.getAllByText("—")).toHaveLength(2);
 });
 it("does not report unavailable data as zeros and recovers on refresh",async()=>{
  vi.mocked(getCoworkDashboard).mockRejectedValueOnce(new Error("offline"));
  const user=userEvent.setup();renderPage();await screen.findByRole("alert");expect(screen.queryByText("期间运行")).toBeNull();
  await user.click(screen.getByRole("button",{name:"刷新"}));await screen.findByText("80.0%");expect(screen.queryByRole("alert")).toBeNull();
 });
 it("handles subsecond and absent duration",()=>{expect(durationLabel(null)).toBe("—");expect(durationLabel(0)).toBe("0 毫秒");expect(durationLabel(1200)).toBe("1.2 秒");});
 it("unifies Managed Agents usage with focus banner and links sessions back to usage", async () => {
  vi.mocked(autopilotApi.autopilotAgentsList).mockResolvedValue({
    code: "ok",
    info: "",
    data: [{
      id: "ma-1",
      workspaceId: "w",
      slug: "ma-1",
      name: "智能对话助手",
      sourceMode: "direct",
      revision: 1,
      publishedVersion: 1,
      hasDraftChanges: false,
      memory: {},
      channels: { openApiEnabled: true },
      createdAt: "2026-12-06T09:00:00Z",
      updatedAt: "2026-12-06T10:00:00Z",
    }],
    total: 1,
  });
  vi.mocked(autopilotApi.autopilotSessionsList).mockResolvedValue({
    code: "ok",
    info: "",
    data: [{
      id: "sess-u1",
      workspaceId: "w",
      agentId: "ma-1",
      agentSlug: "ma-1",
      agentName: "智能对话助手",
      agentVersion: 1,
      managedRunId: "mr-u1",
      summary: "诊断生产数据库慢查询",
      channel: "im",
      status: "waiting_approval",
      turnCount: 5,
      inputTokens: 4000,
      outputTokens: 1500,
      createdAt: new Date().toISOString(),
      updatedAt: new Date().toISOString(),
    }],
    total: 1,
  });

  renderPage("/w/w/cowork/dashboard?workload=managed_agent&targetId=ma-1");
  expect(await screen.findByText("当前聚焦 Managed Agent：智能对话助手")).toBeTruthy();
  expect(screen.getByRole("link", { name: /查看该 Agent Sessions/ }).getAttribute("href")).toBe("/w/w/agents/sessions?agentId=ma-1");
  expect(screen.getByRole("link", { name: "详情" }).getAttribute("href")).toBe("/w/w/agents/sessions/sess-u1?from=usage");
  expect(screen.getByRole("link", { name: "Trace" }).getAttribute("href")).toBe("/w/w/agents/sessions/sess-u1?from=usage&tab=trace");
 });
});
