// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MemoryRouter, Route, Routes, useLocation, useNavigate, useParams } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import { StaffNavigation } from "./my-ai-navigation";
import type { ColleagueApi, Employee } from "../store/colleague-store";

afterEach(cleanup);
const worker: Employee = { id: "worker", name: "原工作区员工", kind: "specialist", responsibility: "核对工作", revision: 1, lifecycle: "active", status: "ready", reasons: [] };
it("切换工作区后旧解雇回执不会把路由带回原工作区", async () => {
  let complete!: () => void;
  const retire = vi.fn<ColleagueApi["retire"]>().mockImplementation(() => new Promise(resolve => { complete = resolve; }));
  const list = vi.fn<ColleagueApi["list"]>().mockImplementation(async ({ workspaceId }) => ({ items: [{ ...worker, name: workspaceId === "a" ? worker.name : "新工作区员工" }], page: 1, size: 50, total: 1 }));
  const api = { list, retire } as unknown as ColleagueApi;
  function Scene() {
    const { workspaceId = "" } = useParams();
    const location = useLocation();
    const navigate = useNavigate();
    return <><StaffNavigation ownerId="viewer" workspaceId={workspaceId} search={location.search} api={api} /><output aria-label="当前地址">{location.pathname}{location.search}</output><button onClick={() => navigate("/w/b/my-ai?section=skybot")}>外部切换工作区</button></>;
  }
  render(<QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}><MemoryRouter initialEntries={["/w/a/my-ai?section=employees&employee=worker"]}><Routes><Route path="/w/:workspaceId/my-ai" element={<Scene />} /></Routes></MemoryRouter></QueryClientProvider>);
  const user = userEvent.setup();
  const switchWorkspace = screen.getByRole("button", { name: "外部切换工作区" });
  await user.click(await screen.findByRole("button", { name: "解雇 原工作区员工" }));
  await user.click(screen.getByRole("button", { name: "确认解雇" }));
  fireEvent.click(switchWorkspace);
  await screen.findByRole("link", { name: /新工作区员工/ });
  await act(async () => { complete(); });
  await waitFor(() => expect(screen.getByLabelText("当前地址").textContent).toBe("/w/b/my-ai?section=skybot"));
  expect(screen.queryByRole("link", { name: /原工作区员工/ })).toBeNull();
});
