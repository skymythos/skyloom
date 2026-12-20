import { useI18n } from "./use-i18n";
import { type CSSProperties, type KeyboardEvent, type ReactNode, useEffect, useRef, useState } from "react";

import { cn } from "../lib/utils";
import { readBrowserStorage, writeBrowserStorage } from "../lib/browser-storage";

const DIVIDER_WIDTH = 9;
const KEYBOARD_STEP = 2;

type ResizableSplitPaneProps = {
  left: ReactNode;
  right: ReactNode;
  storageKey: string;
  defaultLeftPercent: number;
  minLeftPixels?: number;
  minRightPixels?: number;
  minLeftPercent?: number;
  maxLeftPercent?: number;
  label?: string;
  layout?: "workspace" | "stacked";
  presentation?: "split" | "primary" | "secondary";
};

type SplitStyle = CSSProperties & { "--split-left": string };

export function ResizableSplitPane({
  left,
  right,
  storageKey,
  defaultLeftPercent,
  minLeftPixels = 460,
  minRightPixels = 420,
  minLeftPercent = 0,
  maxLeftPercent = 100,
  label,
  layout = "workspace",
  presentation = "split",
}: ResizableSplitPaneProps) {
  const { t } = useI18n();
  label ??= t("workflow.resizableSplitPane.resizeAgentSessionAndWorknodeWorkspacePanels");
  const rootRef = useRef<HTMLDivElement>(null);
  const dividerRef = useRef<HTMLDivElement>(null);
  const draggingRef = useRef(false);
  const stopDraggingRef = useRef<() => void>(() => {});
  const [leftPercent, setLeftPercent] = useState(() => clamp(readStoredPercentage(storageKey, defaultLeftPercent), minLeftPercent, maxLeftPercent));
  const leftPercentRef = useRef(leftPercent);
  const preferredPercentRef = useRef(leftPercent);
  const [dragging, setDragging] = useState(false);

  const bounds = () => splitBounds(rootRef.current?.getBoundingClientRect().width ?? 0, minLeftPixels, minRightPixels, minLeftPercent, maxLeftPercent);
  const apply = (next: number, persist = false, updatePreference = true) => {
    const { min, max } = bounds();
    const value = clamp(next, min, max);
    if (updatePreference) preferredPercentRef.current = next;
    leftPercentRef.current = value;
    setLeftPercent(value);
    if (persist) writeStoredPercentage(storageKey, value);
  };
  const applyPointerX = (clientX: number) => {
    const rect = rootRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= DIVIDER_WIDTH) return;
    apply(((clientX - rect.left) / rect.width) * 100);
  };

  useEffect(() => {
    const root = rootRef.current;
    if (!root || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => apply(preferredPercentRef.current, false, false));
    observer.observe(root);
    return () => observer.disconnect();
  }, [minLeftPixels, minRightPixels, minLeftPercent, maxLeftPercent]);

  useEffect(() => {
    const divider = dividerRef.current;
    if (!divider) return;
    const start = (event: globalThis.PointerEvent) => {
      if (event.button !== 0 || draggingRef.current) return;
      event.preventDefault();
      draggingRef.current = true;
      setDragging(true);
      document.body.classList.add("cursor-col-resize", "select-none");
      try { divider.setPointerCapture(event.pointerId); } catch { /* Synthetic test events do not own an active pointer. */ }
      applyPointerX(event.clientX);

      const move = (moveEvent: globalThis.PointerEvent) => applyPointerX(moveEvent.clientX);
      const stop = () => {
        if (!draggingRef.current) return;
        draggingRef.current = false;
        setDragging(false);
        document.body.classList.remove("cursor-col-resize", "select-none");
        writeStoredPercentage(storageKey, leftPercentRef.current);
        window.removeEventListener("pointermove", move);
        window.removeEventListener("pointerup", stop);
        window.removeEventListener("pointercancel", stop);
      };
      stopDraggingRef.current = stop;
      window.addEventListener("pointermove", move);
      window.addEventListener("pointerup", stop);
      window.addEventListener("pointercancel", stop);
    };
    divider.addEventListener("pointerdown", start);
    return () => {
      divider.removeEventListener("pointerdown", start);
      stopDraggingRef.current();
    };
  }, [minLeftPixels, minRightPixels, minLeftPercent, maxLeftPercent, storageKey]);
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const { min, max } = bounds();
    const step = event.shiftKey ? KEYBOARD_STEP * 3 : KEYBOARD_STEP;
    let next: number | undefined;
    if (event.key === "ArrowLeft") next = leftPercent - step;
    if (event.key === "ArrowRight") next = leftPercent + step;
    if (event.key === "Home") next = min;
    if (event.key === "End") next = max;
    if (next === undefined) return;
    event.preventDefault();
    apply(next, true);
  };
  const reset = () => apply(defaultLeftPercent, true);

  return (
    <div ref={rootRef} className={cn("grid size-full min-h-0 min-w-0 grid-cols-1 bg-surface-raised", layout === "stacked" && "h-full grid-cols-[minmax(0,var(--split-left))_9px_minmax(0,1fr)] grid-rows-1", presentation !== "split" && "grid-cols-1")} data-slot="resizable-split-pane" data-state={dragging ? "dragging" : "idle"} style={{ "--split-left": `${leftPercent}%` } as SplitStyle}>
      <div hidden={presentation === "secondary"} className="flex size-full min-h-0 min-w-0 overflow-hidden [&[hidden]]:hidden [&>*]:min-w-0 [&>*]:w-full" data-slot="split-pane-left">{left}</div>
      <div
        ref={dividerRef}
        hidden={presentation !== "split"}
        data-slot="split-pane-divider"
        className={cn("group/divider [&[hidden]]:hidden relative z-5 hidden min-w-0 cursor-col-resize touch-none bg-transparent outline-none before:absolute before:inset-y-0 before:left-1 before:w-px before:bg-console-separator-soft before:transition-all before:content-[''] hover:before:left-0.5 hover:before:w-1 hover:before:bg-muted-foreground focus-visible:before:left-0.5 focus-visible:before:w-1 focus-visible:before:bg-muted-foreground", layout === "stacked" && "block")}
        role="separator"
        aria-label={label}
        aria-orientation="vertical"
        aria-valuemin={Math.round(bounds().min)}
        aria-valuemax={Math.round(bounds().max)}
        aria-valuenow={Math.round(leftPercent)}
        aria-valuetext={t("workflow.resizableSplitPane.leftPanelValue", { value1: Math.round(leftPercent) })}
        tabIndex={0}
        title={t("workflow.resizableSplitPane.dragToResizeDoubleClickToReset")}
        onDoubleClick={reset}
        onKeyDown={onKeyDown}
      ><span className="absolute top-1/2 left-0.5 h-10.5 w-1.5 -translate-y-1/2 rounded bg-border opacity-0 transition-opacity group-hover/divider:opacity-100 group-focus-visible/divider:opacity-100" /></div>
      <div hidden={presentation === "primary"} className={cn("[&[hidden]]:hidden hidden size-full min-h-0 min-w-0 overflow-hidden [&>*]:min-w-0 [&>*]:w-full", layout === "stacked" && "flex")} data-slot="split-pane-right">{right}</div>
    </div>
  );
}

export function splitBounds(width: number, minLeftPixels: number, minRightPixels: number, minLeftPercent = 0, maxLeftPercent = 100) {
  const percentageMin = clamp(minLeftPercent, 0, 100);
  const percentageMax = clamp(maxLeftPercent, percentageMin, 100);
  if (width <= DIVIDER_WIDTH) return { min: percentageMin, max: percentageMax };
  const available = width;
  const min = Math.max((minLeftPixels / available) * 100, percentageMin);
  const max = Math.min(((available - DIVIDER_WIDTH - minRightPixels) / available) * 100, percentageMax);
  if (min <= max) return { min, max };
  const balanced = clamp((minLeftPixels / Math.max(minLeftPixels + minRightPixels, 1)) * 100, percentageMin, percentageMax);
  return { min: balanced, max: balanced };
}

function clamp(value: number, min: number, max: number) { return Math.min(max, Math.max(min, value)); }

function readStoredPercentage(storageKey: string, fallback: number) {
  const value = Number(readBrowserStorage("localStorage", storageKey));
  return Number.isFinite(value) && value > 0 && value < 100 ? value : fallback;
}

function writeStoredPercentage(storageKey: string, value: number) {
  writeBrowserStorage("localStorage", storageKey, value.toFixed(2));
}
