// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatInlineEditor, offsetPoint, pointOffset, promptDocument } from "./chat-inline-editor";

afterEach(() => cleanup());

describe("ChatInlineEditor Slate point helpers and guards", () => {
  it("computes valid offsets and points across void prompt-reference pills and out-of-bounds paths", () => {
    const doc = promptDocument("hello ", [], {
      agentAssetId: "agent-1",
      sessionId: "sess-1",
      displayName: "Reviewer",
      releaseVersion: "1.0.0",
      description: "",
      scope: "workspace",
    });
    expect(pointOffset(doc, undefined)).toBe(6);
    expect(pointOffset(doc, { path: [99, 99], offset: 120 })).toBe(6);
    expect(offsetPoint(doc, 0)).toEqual({ path: [0, 0], offset: 0 });
    expect(offsetPoint(doc, 6)).toEqual({ path: [0, 0], offset: 6 });

    const withMention = promptDocument(
      "@Reviewer check",
      [],
      { agentAssetId: "agent-1", sessionId: "sess-1", displayName: "Reviewer", releaseVersion: "1.0.0", description: "", scope: "workspace" },
    );
    expect(offsetPoint(withMention, 0)).toEqual({ path: [0, 0], offset: 0 });
    expect(offsetPoint(withMention, 2)).toEqual({ path: [0, 2], offset: 0 });
    expect(pointOffset(withMention, { path: [0, 1], offset: 4 })).toBe(0);

    const danglingVoid = [{ type: "p", children: [{ type: "prompt-reference", source: "@Reviewer", id: "agent-1", version: "", kind: "agent", label: "Reviewer", children: [{ text: "" }] }] }] as never;
    expect(offsetPoint(danglingVoid, 0)).toEqual({ path: [0, 0, 0], offset: 0 });
  });

  it("mounts inline editor cleanly with agent mention pills and handles ref operations without throwing", () => {
    const ref = { current: null as { focus: () => void; value: string; selectionStart: number; setSelectionRange: (s: number, e: number) => void } | null };
    render(
      <ChatInlineEditor
        ref={ref}
        value="@Reviewer 检查一下"
        references={[]}
        mention={{ agentAssetId: "agent-1", sessionId: "sess-1", displayName: "Reviewer", releaseVersion: "1.0.0", description: "", scope: "workspace" }}
        ariaLabel="Quick Chat Input"
        onChange={vi.fn()}
        onCaretChange={vi.fn()}
        onKeyDown={vi.fn()}
        onCompositionStart={vi.fn()}
        onCompositionEnd={vi.fn()}
      />,
    );
    expect(screen.getByRole("textbox", { name: "Quick Chat Input" })).toBeTruthy();
    expect(() => {
      ref.current?.focus();
      ref.current?.setSelectionRange(0, 99);
    }).not.toThrow();
    expect(ref.current?.value).toContain("检查一下");
  });

  it("handles mention insertion after clearing draft without stale-selection DOMException", () => {
    const ref = { current: null as { focus: () => void; value: string; selectionStart: number; setSelectionRange: (s: number, e: number) => void } | null };
    const mention = { agentAssetId: "agent-1", sessionId: "sess-1", displayName: "Reviewer", releaseVersion: "1.0.0", description: "", scope: "workspace" as const };
    const { rerender } = render(
      <ChatInlineEditor ref={ref} value="" references={[]} ariaLabel="Subdiscussion Input" onChange={vi.fn()} onCaretChange={vi.fn()} onKeyDown={vi.fn()} onCompositionStart={vi.fn()} onCompositionEnd={vi.fn()} />,
    );
    expect(() => {
      ref.current?.focus();
      ref.current?.setSelectionRange(0, 0);
      rerender(<ChatInlineEditor ref={ref} value="@Reviewer " references={[]} mention={mention} ariaLabel="Subdiscussion Input" onChange={vi.fn()} onCaretChange={vi.fn()} onKeyDown={vi.fn()} onCompositionStart={vi.fn()} onCompositionEnd={vi.fn()} />);
      rerender(<ChatInlineEditor ref={ref} value="@Reviewer hello" references={[]} mention={mention} ariaLabel="Subdiscussion Input" onChange={vi.fn()} onCaretChange={vi.fn()} onKeyDown={vi.fn()} onCompositionStart={vi.fn()} onCompositionEnd={vi.fn()} />);
    }).not.toThrow();
    expect(ref.current?.value).toBe("@Reviewer hello");
    const mentionDoc = promptDocument("@Reviewer ", [], mention);
    expect(offsetPoint(mentionDoc, "@Reviewer ".length)).toEqual({ path: [0, 2], offset: 1 });
  });

  it("remounts cleanly when external DOM clearing strips Slate elements before inserting @平台助手", () => {
    const ref = { current: null as { focus: () => void; value: string; selectionStart: number; setSelectionRange: (s: number, e: number) => void } | null };
    const onChange = vi.fn();
    const mention = { agentAssetId: "platform-assistant", employeeId: "platform-assistant", sessionId: "platform-assistant", displayName: "平台助手", releaseVersion: "", description: "", scope: "workspace" as const };
    const { rerender } = render(
      <ChatInlineEditor ref={ref} value="" references={[]} ariaLabel="Main Input" onChange={onChange} onCaretChange={vi.fn()} onKeyDown={vi.fn()} onCompositionStart={vi.fn()} onCompositionEnd={vi.fn()} />,
    );
    const textbox = screen.getByRole("textbox", { name: "Main Input" });
    textbox.innerHTML = "";
    textbox.dispatchEvent(new Event("input", { bubbles: true }));
    expect(() => {
      rerender(<ChatInlineEditor ref={ref} value="@平台助手 " references={[]} mention={mention} ariaLabel="Main Input" onChange={onChange} onCaretChange={vi.fn()} onKeyDown={vi.fn()} onCompositionStart={vi.fn()} onCompositionEnd={vi.fn()} />);
      ref.current?.focus();
    }).not.toThrow();
    const pill = screen.getByRole("textbox", { name: "Main Input" }).querySelector('[data-slot="prompt-mention"]');
    expect(pill?.textContent).toBe("@平台助手");
    expect(onChange.mock.calls.every(([val, , , mentionKey]) => val !== "" || mentionKey !== undefined)).toBe(true);
  });
});
