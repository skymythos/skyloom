// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { ConsolePreferencesProvider } from "../console-preferences";
import { SessionChannelLabel } from "./session-channel-label";

afterEach(() => cleanup());

function renderChannel(channel: string) {
  return render(
    <ConsolePreferencesProvider>
      <SessionChannelLabel channel={channel} />
    </ConsolePreferencesProvider>,
  );
}

describe("SessionChannelLabel", () => {
  it.each([
    { channel: "feishu", label: "飞书" },
    { channel: "lark", label: "Lark" },
    { channel: "slack", label: "Slack" },
    { channel: "wecom", label: "企业微信" },
    { channel: "dingtalk", label: "钉钉" },
    { channel: "im:feishu", label: "飞书" },
  ])("renders brand logo and localized name for IM channel $channel", ({ channel, label }) => {
    const { container } = renderChannel(channel);
    expect(screen.getByText(label)).toBeTruthy();
    const img = container.querySelector("img");
    expect(img).toBeTruthy();
    expect(img?.getAttribute("aria-hidden")).toBe("true");
    expect(img?.closest('[aria-hidden="true"]')).toBeTruthy();
  });

  it("renders OpenAI and Claude brand SVGs for compat channels", () => {
    const { container, rerender } = renderChannel("openai_agents");
    expect(screen.getByText("OpenAI Agents")).toBeTruthy();
    const openAiIcon = container.querySelector('[data-slot="model-icon"]');
    expect(openAiIcon?.getAttribute("data-brand")).toBe("openai");
    expect(openAiIcon?.closest('[aria-hidden="true"]')).toBeTruthy();

    rerender(
      <ConsolePreferencesProvider>
        <SessionChannelLabel channel="claude_managed" />
      </ConsolePreferencesProvider>,
    );
    expect(screen.getByText("Claude Managed")).toBeTruthy();
    const claudeIcon = container.querySelector('[data-slot="model-icon"]');
    expect(claudeIcon?.getAttribute("data-brand")).toBe("claude");
    expect(claudeIcon?.closest('[aria-hidden="true"]')).toBeTruthy();
  });

  it.each([
    { channel: "openapi", label: "OpenAPI" },
    { channel: "api", label: "OpenAPI" },
    { channel: "console", label: "控制台测试" },
    { channel: "sandbox", label: "沙箱" },
    { channel: "im", label: "IM 机器人" },
    { channel: "im:telegram", label: "IM 机器人 (telegram)" },
    { channel: "custom_webhook", label: "custom_webhook" },
    { channel: "", label: "—" },
  ])("renders semantic fallback icon and label for $channel", ({ channel, label }) => {
    const { container } = renderChannel(channel);
    expect(screen.getByText(label)).toBeTruthy();
    const svg = container.querySelector("svg");
    expect(svg).toBeTruthy();
    expect(svg?.closest('[aria-hidden="true"]')).toBeTruthy();
  });
});
