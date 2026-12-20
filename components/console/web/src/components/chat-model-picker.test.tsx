// @vitest-environment jsdom
import { cleanup, render } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { allowChatModel, ChatRuntimeIcon } from "./chat-model-picker";

afterEach(cleanup);

it("Pi 运行时显示终端图标", () => {
  const { container } = render(<ChatRuntimeIcon runtimeId="pi" />);
  expect(container.querySelector('svg[data-slot="runtime-icon"]')).toBeTruthy();
  expect(container.querySelector('[data-slot="model-icon"]')).toBeNull();
});

it.each([
  ["codex", "openai"],
  ["claude", "claude"],
  ["gemini", "gemini"],
  ["deepseek", "deepseek"],
  ["qwen", "qwen"],
  ["unknown-runtime", "generic"],
  [undefined, "generic"],
])("运行时 %s 显示 %s 品牌图标", (runtimeId, brand) => {
  const { container } = render(<ChatRuntimeIcon runtimeId={runtimeId} />);
  expect(container.querySelector('svg[data-slot="model-icon"]')?.getAttribute("data-brand")).toBe(brand);
});

it("项目 Main 保留个人 API Key，Sandbox 订阅仅独立个人对话可选", () => {
  expect(allowChatModel("personal-openai", "personal_skybot", false)).toBe(true);
  expect(allowChatModel("sandbox-subscription:qwen", "personal_skybot", false)).toBe(false);
  expect(allowChatModel("sandbox-subscription:qwen", "personal_skybot", true)).toBe(true);
  expect(allowChatModel("sandbox-subscription:openai", "personal_skybot", false)).toBe(false);
  expect(allowChatModel("sandbox-subscription:openai", "personal_skybot", true)).toBe(true);
  expect(allowChatModel("personal-openai", undefined, false)).toBe(false);
});
