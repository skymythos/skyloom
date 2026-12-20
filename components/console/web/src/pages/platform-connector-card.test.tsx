// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { ConnectorConfigurationCard } from "./platform-connector-card";
import { ConsolePreferencesProvider } from "../components/console-preferences";

import githubIcon from "../assets/connectors/github.svg";
import gitlabIcon from "../assets/connectors/gitlab.svg";
import slackIcon from "../assets/connectors/slack.svg";
import linearIcon from "../assets/connectors/linear.svg";
import jiraIcon from "../assets/connectors/jira.svg";
import larkIcon from "../assets/connectors/lark.png";
import wecomIcon from "../assets/connectors/wecom.png";
import dingtalkIcon from "../assets/connectors/dingtalk.png";
import githubDarkIcon from "../assets/connectors/github-dark.svg";

const brandSources: Record<string, string> = { github: githubIcon, gitlab: gitlabIcon, lark: larkIcon, feishu: larkIcon, slack: slackIcon, wecom: wecomIcon, dingtalk: dingtalkIcon, linear: linearIcon, jira: jiraIcon };

afterEach(cleanup);

it.each(["github", "gitlab", "lark", "feishu", "slack", "wecom", "dingtalk", "linear", "jira"])("按提供方 %s 展示装饰性品牌图标，不依赖名称", (provider) => {
  render(<ConnectorConfigurationCard item={{ name: "内部集成", exposed: true }} summary={{ kind: "git", provider, type: "Git", fields: [] }} pending={false} />);
  const icon = screen.getByRole("listitem", { name: "内部集成" }).querySelector("header img");
  expect(icon?.getAttribute("src")).toBe(brandSources[provider]);
  expect(icon?.getAttribute("alt")).toBe("");
  expect(screen.queryByRole("img")).toBeNull();
});

it.each([undefined, "unknown", "toString", "__proto__"])("未知提供方 %s 不按展示名称猜品牌", (provider) => {
  render(<ConnectorConfigurationCard item={{ name: "GitHub", exposed: true }} summary={{ kind: "custom", provider, type: "OAuth", fields: [] }} pending={false} />);
  const header = screen.getByRole("listitem").querySelector("header");
  expect(header?.querySelector("img")).toBeNull();
  expect(header?.querySelector("svg")).toBeTruthy();
});

it("GitHub 在暗色主题使用既有白色品牌变体", () => {
  window.localStorage.setItem("fusion-theme", "dark");
  try {
    render(<ConsolePreferencesProvider><ConnectorConfigurationCard item={{ name: "内部代码库", exposed: true }} summary={{ kind: "git", provider: "github", type: "Git", fields: [] }} pending={false} /></ConsolePreferencesProvider>);
    expect(screen.getByRole("listitem").querySelector("header img")?.getAttribute("src")).toBe(githubDarkIcon);
  } finally {
    window.localStorage.removeItem("fusion-theme");
  }
});

it("Git 卡片只显示工作区可见性，通过配置入口编辑", async () => {
  const configure = vi.fn();
  render(<ConnectorConfigurationCard item={{ name: "GitHub", exposed: false }} summary={{ kind: "git", type: "Git", fields: [] }} pending={false} onConfigure={configure} />);
  expect(screen.getByText("当前工作区隐藏")).toBeTruthy();
  expect(screen.queryByRole("switch")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "配置 GitHub" }));
  expect(configure).toHaveBeenCalledTimes(1);
});

it("其他 Connector 保留原有可见性开关合同", async () => {
  const toggle = vi.fn();
  render(<ConnectorConfigurationCard item={{ name: "Custom", exposed: true }} summary={{ kind: "custom", type: "OAuth", fields: [] }} pending={false} onToggle={toggle} />);
  await userEvent.click(screen.getByRole("switch"));
  expect(toggle).toHaveBeenCalledTimes(1);
});

it.each([true, false])("Tracker 卡片表达服务启停（%s），不表达成员可见性", async (enabled) => {
  const toggle = vi.fn();
  render(<ConnectorConfigurationCard item={{ name: "Linear", enabled }} summary={{ kind: "tracker", type: "Tracker", fields: [] }} pending={false} onToggle={toggle} />);
  expect(screen.getByRole("listitem").getAttribute("data-state")).toBe(enabled ? "enabled" : "disabled");
  expect(screen.getByText(enabled ? "已启用" : "已停用")).toBeTruthy();
  expect(screen.queryByText("成员可见")).toBeNull();
  const control = screen.getByRole("switch", { name: "Linear 已启用" });
  expect(control.getAttribute("aria-checked")).toBe(String(enabled));
  await userEvent.click(control);
  expect(toggle).toHaveBeenCalledTimes(1);
});

it("Tracker 保存期间保留状态且禁止重复切换", () => {
  render(<ConnectorConfigurationCard item={{ name: "Linear", enabled: true }} summary={{ kind: "tracker", type: "Tracker", fields: [] }} pending onToggle={vi.fn()} />);
  expect(screen.getByRole("switch").hasAttribute("disabled")).toBe(true);
  expect(screen.getByRole("switch").getAttribute("aria-checked")).toBe("true");
});
