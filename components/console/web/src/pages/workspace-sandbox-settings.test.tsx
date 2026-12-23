// @vitest-environment jsdom
import { render, screen, cleanup } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, expect, it, vi } from "vitest";
import * as api from "../lib/http-api";
import { WorkspaceSandboxSettings } from "./workspace-sandbox-settings";
vi.mock("../lib/http-api", () => ({ getSandboxRuntime: vi.fn(), saveSandboxRuntime: vi.fn() }));
afterEach(() => { cleanup(); vi.clearAllMocks(); });
it("旧工作区运行配置深链只有平台入口，没有读写覆盖的副作用", () => {
  render(<MemoryRouter><WorkspaceSandboxSettings workspaceId="workspace-a" /></MemoryRouter>);
  expect(screen.getByRole("link", { name: "查看平台运行环境" }).getAttribute("href")).toContain("section=platform-sandbox");
  expect(screen.queryByRole("button", { name: /覆盖/ })).toBeNull();
  expect(api.getSandboxRuntime).not.toHaveBeenCalled();
  expect(api.saveSandboxRuntime).not.toHaveBeenCalled();
});
