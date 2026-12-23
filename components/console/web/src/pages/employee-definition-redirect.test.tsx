// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it } from "vitest";
import { EmployeeDefinitionRedirect } from "./employee-definition-redirect";

afterEach(cleanup);
function Destination() {
  const location = useLocation();
  return <output aria-label="员工定义位置">{location.pathname}{location.search}</output>;
}
describe("旧 AgentHub 地址迁移", () => {
  it.each([
    ["/w/ws/marketplace/agents/agent-a?version=1.0.0&employee=employee-a", "/w/ws/my-ai/agents/agent-a?version=1.0.0&employee=employee-a"],
    ["/w/ws/marketplace/agents/new?from=creations", "/w/ws/my-ai/agents/new?from=creations"],
  ])("%s 进入同一员工定义页面并保留上下文", async (source, target) => {
    render(<MemoryRouter initialEntries={[source]}><Routes>
      <Route path="/w/:workspaceId/marketplace/agents/new" element={<EmployeeDefinitionRedirect />} />
      <Route path="/w/:workspaceId/marketplace/agents/:assetId" element={<EmployeeDefinitionRedirect />} />
      <Route path="/w/:workspaceId/my-ai/agents/:assetId" element={<Destination />} />
    </Routes></MemoryRouter>);
    expect((await screen.findByLabelText("员工定义位置")).textContent).toBe(target);
  });
});
