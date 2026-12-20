// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import type { ChatMessageReference } from "../lib/types";
import { ChatMessageReferenceCard } from "./chat-message-reference";
import { ChatReferencedMessageBody } from "./chat-message-reference-actions";

afterEach(cleanup);
const reference: ChatMessageReference = { conversationId: "c1", messageId: "m1", role: "assistant", text: "**纯文本** <script>内容</script>", createdAt: "2026-09-10T00:00:00Z", truncated: true };

it("按消息方向排列正文和操作", () => {
  const { container, rerender } = render(<ChatReferencedMessageBody role="user" actions={<span>操作</span>}><span>正文</span></ChatReferencedMessageBody>);
  const wrapper = container.querySelector('[data-slot="message-body-with-actions"]');
  const surface = container.querySelector('[data-slot="message-surface"]');
  expect(wrapper?.textContent).toBe("操作正文");
  expect(wrapper?.className).toContain("items-end");
  expect(wrapper?.className).toContain("justify-end");
  expect(wrapper?.className).toContain("gap-2");
  expect(wrapper?.className).not.toContain("items-center");
  expect(surface?.textContent).toBe("正文");
  expect(surface?.className).not.toContain("flex-1");
  rerender(<ChatReferencedMessageBody role="assistant" actions={<span>操作</span>}><span>正文</span></ChatReferencedMessageBody>);
  expect(wrapper?.textContent).toBe("正文操作");
  expect(wrapper?.className).toContain("w-full");
  expect(wrapper?.className).toContain("flex-col");
  expect(wrapper?.className).toContain("items-start");
  expect(wrapper?.className).toContain("gap-1.5");
  expect(wrapper?.className).not.toContain("items-center");
  expect(surface?.textContent).toBe("正文");
  expect(surface?.className).toContain("w-full");
  expect(surface?.className).not.toContain("flex-1");
  expect(surface?.nextElementSibling?.textContent).toBe("操作");
});

it("显示纯文本快照、作者、时间和截断标记，并支持定位与取消", () => {
  const locate = vi.fn(), cancel = vi.fn();
  const { container } = render(<ChatMessageReferenceCard reference={reference} onLocate={locate} onCancel={cancel} />);
  expect(container.querySelector('[data-slot="pending-message-reference"]')).not.toBeNull();
  expect(screen.getByText(reference.text)).toBeTruthy();
  expect(container.querySelector("script")).toBeNull();
  expect(screen.getByText("助手")).toBeTruthy();
  expect(container.querySelector("time")?.dateTime).toBe(reference.createdAt);
  expect(screen.getByText("内容已截断")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "定位来源消息" }));
  fireEvent.click(screen.getByRole("button", { name: "取消引用" }));
  expect(locate).toHaveBeenCalledOnce();
  expect(cancel).toHaveBeenCalledOnce();
});

it("来源不可用时保留快照、禁用定位且仍可取消", () => {
  const cancel = vi.fn();
  const { container, rerender } = render(<ChatMessageReferenceCard reference={{ ...reference, role: "user", truncated: false }} onLocate={vi.fn()} onCancel={cancel} unavailable />);
  expect(screen.getByText("你")).toBeTruthy();
  expect(screen.getByText("来源消息不可用，保留引用快照")).toBeTruthy();
  expect((screen.getByRole("button", { name: "定位来源消息" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByText("内容已截断")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "取消引用" }));
  expect(cancel).toHaveBeenCalledOnce();
  rerender(<ChatMessageReferenceCard reference={reference} onLocate={vi.fn()} unavailable />);
  expect(container.querySelector('[data-slot="sent-message-reference"]')).not.toBeNull();
  expect(screen.queryByRole("button", { name: "取消引用" })).toBeNull();
  rerender(<ChatMessageReferenceCard reference={reference} assistantLabel="SkyBot" onLocate={vi.fn()} />);
  expect(screen.getByText("SkyBot")).toBeTruthy();
});
