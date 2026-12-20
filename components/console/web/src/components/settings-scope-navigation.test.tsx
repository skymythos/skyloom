// @vitest-environment jsdom
import { afterEach, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { lastSettingsDestination, SettingsScopeNavigation } from "./settings-scope-navigation";
afterEach(() => { cleanup(); sessionStorage.clear(); });
it("统一导航不再呈现管理范围切换，仍记住配置入口", () => {
  render(<MemoryRouter initialEntries={["/w/a/settings?section=platform-sandbox&runtimeTab=images"]}><SettingsScopeNavigation workspaceId="a"/></MemoryRouter>);
  expect(screen.queryByRole("tablist", { name: "管理范围" })).toBeNull();
  expect(lastSettingsDestination("a")).toBe("settings?section=platform-sandbox&runtimeTab=images");
});
it("不恢复外部地址或其他工作区保存的入口", () => {
  sessionStorage.setItem("fusion.settings.a.platform", "https://outside.example/settings");
  expect(lastSettingsDestination("a")).toBe("settings?section=platform-sandbox&runtimeTab=clusters");
  sessionStorage.setItem("fusion.settings.a.platform", "settings?section=platform-im&provider=lark");
  expect(lastSettingsDestination("a")).toBe("settings?section=platform-im&provider=lark");
  expect(lastSettingsDestination("b")).toBe("settings?section=platform-sandbox&runtimeTab=clusters");
});

it("统一入口恢复上次选中的工作区子页", () => {
  render(<MemoryRouter initialEntries={["/w/a/settings?section=platform-workspace-llm&targetWorkspace=b"]}><SettingsScopeNavigation workspaceId="a"/></MemoryRouter>);
  expect(lastSettingsDestination("a")).toBe("settings?section=platform-workspace-llm&targetWorkspace=b");
});
