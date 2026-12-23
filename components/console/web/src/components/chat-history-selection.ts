import { useLayoutEffect, useState, type RefObject } from "react";
import type { Range } from "@tanstack/react-virtual";

type Pins = { focus?: string; anchor?: string; selection?: readonly [string, string]; all?: boolean };
const editable = "input, textarea, [contenteditable=true]";

function rowId(node: Node | null, root: HTMLElement): string | undefined {
  const element = node instanceof Element ? node : node?.parentElement;
  const row = element?.closest<HTMLElement>("[data-chat-window-index]");
  return row && root.contains(row) ? row.dataset.chatWindowId : undefined;
}

function selectionPins(root: HTMLElement): Pins["selection"] {
  const selection = document.getSelection();
  if (!selection || selection.isCollapsed) return undefined;
  const anchor = rowId(selection.anchorNode, root);
  const focus = rowId(selection.focusNode, root);
  return anchor === undefined || focus === undefined ? undefined : [anchor, focus];
}

/** 原生选区涉及的行留在 DOM 中；全选/浏览器查找是显式展开全文的操作。 */
export function useChatHistorySelection(root: RefObject<HTMLDivElement | null>) {
  const [pins, setPins] = useState<Pins>({});
  useLayoutEffect(() => {
    const element = root.current;
    if (!element) return;
    const selection = () => setPins(previous => {
      const next = selectionPins(element);
      if (previous.selection?.[0] === next?.[0] && previous.selection?.[1] === next?.[1]) return previous;
      return { ...previous, selection: next, all: next ? previous.all : false };
    });
    const focus = () => setPins(previous => ({ ...previous, focus: rowId(document.activeElement, element) }));
    const down = (event: PointerEvent) => {
      if (event.button !== 0 || (event.target instanceof Element && event.target.closest("button, a, " + editable))) return;
      setPins(previous => ({ ...previous, all: false, anchor: rowId(event.target as Node, element) }));
    };
    const up = () => setPins(previous => ({ ...previous, anchor: undefined, selection: selectionPins(element) }));
    const key = (event: KeyboardEvent) => {
      if (!(event.metaKey || event.ctrlKey) || event.target instanceof Element && event.target.closest(editable)) return;
      const ownsSelection = Boolean(document.getSelection()?.anchorNode && element.contains(document.getSelection()!.anchorNode));
      if (!element.contains(document.activeElement) && !ownsSelection) return;
      if (event.key.toLowerCase() === "f") setPins(previous => ({ ...previous, all: true }));
      if (event.key.toLowerCase() !== "a") return;
      event.preventDefault();
      setPins(previous => ({ ...previous, all: true }));
      queueMicrotask(() => element.dispatchEvent(new Event("chat-select-all")));
    };
    document.addEventListener("selectionchange", selection);
    document.addEventListener("pointerup", up);
    document.addEventListener("keydown", key);
    element.addEventListener("pointerdown", down);
    element.addEventListener("focusin", focus);
    element.addEventListener("focusout", focus);
    return () => {
      document.removeEventListener("selectionchange", selection);
      document.removeEventListener("pointerup", up);
      document.removeEventListener("keydown", key);
      element.removeEventListener("pointerdown", down);
      element.removeEventListener("focusin", focus);
      element.removeEventListener("focusout", focus);
    };
  }, [root]);
  return pins;
}

export function pinnedHistoryRange(range: Range, pins: Pins, indices: ReadonlyMap<string, number>, target?: string) {
  if (pins.all) return Array.from({ length: range.count }, (_, index) => index);
  let start = Math.max(0, range.startIndex - range.overscan);
  let end = Math.min(range.count - 1, range.endIndex + range.overscan);
  const anchor = pins.anchor === undefined ? undefined : indices.get(pins.anchor);
  if (anchor !== undefined) { start = Math.min(start, anchor); end = Math.max(end, anchor); }
  const result = new Set(Array.from({ length: end - start + 1 }, (_, index) => start + index));
  const selection = pins.selection?.map(id => indices.get(id));
  if (selection?.[0] !== undefined && selection[1] !== undefined) {
    for (let index = Math.min(selection[0], selection[1]); index <= Math.max(selection[0], selection[1]); index++) result.add(index);
  }
  for (const id of [pins.focus, target]) {
    const index = id === undefined ? undefined : indices.get(id);
    if (index !== undefined && index >= 0 && index < range.count) result.add(index);
  }
  return [...result].sort((left, right) => left - right);
}
