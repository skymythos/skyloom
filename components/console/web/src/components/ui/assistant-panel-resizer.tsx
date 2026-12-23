import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { useI18n } from "../use-i18n";
import { cn } from "../../lib/utils";

const ASSISTANT_PANEL_DEFAULT_WIDTH = 448;
const MIN_WIDTH = 280;
const STORAGE_KEY = "fusion-assistant-panel-width";

/** 宽度是本机偏好；缩窗只收敛显示值，不能覆盖用户偏好。 */
export function readAssistantPanelWidth() {
  try {
    const value = Number(localStorage.getItem(STORAGE_KEY));
    return Number.isFinite(value) && value > 0 ? Math.max(MIN_WIDTH, value) : ASSISTANT_PANEL_DEFAULT_WIDTH;
  } catch { return ASSISTANT_PANEL_DEFAULT_WIDTH; }
}

export function assistantPanelBounds(preferred: number, maxWidth: number) {
  const max = Math.max(0, Math.floor(maxWidth));
  const min = Math.min(MIN_WIDTH, max);
  return { min, max, width: Math.min(max, Math.max(min, preferred)) };
}

/** 捕获失败时，窗口捕获阶段仍能接住手柄外的移动、释放和取消。 */
function listenToAssistantDrag(pointerId: number, resize: (clientX: number) => void, stop: () => void) {
  const move = (event: globalThis.PointerEvent) => {
    if (event.pointerId !== pointerId) return;
    if (event.buttons === 0) { stop(); return; }
    resize(event.clientX);
  };
  const up = (event: globalThis.PointerEvent) => {
    if (event.pointerId !== pointerId) return;
    // 快速拖动可能只有按下和释放，终点同样参与最后一次宽度结算。
    resize(event.clientX); stop();
  };
  const cancel = (event: globalThis.PointerEvent) => { if (event.pointerId === pointerId) stop(); };
  const blur = () => stop();
  window.addEventListener("pointermove", move, true);
  window.addEventListener("pointerup", up, true);
  window.addEventListener("pointercancel", cancel, true);
  window.addEventListener("blur", blur);
  return () => {
    window.removeEventListener("pointermove", move, true);
    window.removeEventListener("pointerup", up, true);
    window.removeEventListener("pointercancel", cancel, true);
    window.removeEventListener("blur", blur);
  };
}

/** 右侧停靠手柄向左增宽；所有输入都受实际工作区的 40% 上限约束。 */
export function AssistantPanelResizer({ width, maxWidth, onWidthChange }: {
  width: number; maxWidth: number; onWidthChange: (width: number) => void;
}) {
  const { t } = useI18n();
  const { min, max } = assistantPanelBounds(width, maxWidth);
  const [dragging, setDragging] = useState(false);
  const start = useRef<{ x: number; width: number } | null>(null);
  const latest = useRef(width);
  const persist = (value: number) => { try { localStorage.setItem(STORAGE_KEY, String(value)); } catch { /* 仅保留本次偏好。 */ } };
  const apply = (next: number, save: boolean) => {
    const value = assistantPanelBounds(Math.round(next), maxWidth).width;
    if (!save && value === latest.current) return;
    latest.current = value;
    onWidthChange(value);
    if (save) persist(value);
  };
  const clearDrag = () => { document.body.classList.remove("cursor-col-resize", "select-none"); };
  const cleanupListeners = useRef<() => void>(() => {});
  useEffect(() => () => { cleanupListeners.current(); if (start.current) clearDrag(); start.current = null; }, []);
  const stop = () => {
    if (!start.current) return;
    const changed = latest.current !== start.current.width;
    cleanupListeners.current();
    start.current = null; setDragging(false); clearDrag();
    if (changed) persist(latest.current);
  };
  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0 || start.current) return;
    event.preventDefault();
    const rendered = event.currentTarget.parentElement?.getBoundingClientRect().width;
    const initial = rendered && rendered > 0 ? Math.min(rendered, max) : width;
    latest.current = initial;
    start.current = { x: event.clientX, width: initial };
    cleanupListeners.current = listenToAssistantDrag(event.pointerId, clientX => {
      if (start.current) apply(start.current.width + start.current.x - clientX, false);
    }, stop);
    try { event.currentTarget.setPointerCapture(event.pointerId); } catch { /* 合成事件没有活动指针。 */ }
    setDragging(true); document.body.classList.add("cursor-col-resize", "select-none");
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.shiftKey ? 48 : 16;
    const next = event.key === "ArrowLeft" ? width + step : event.key === "ArrowRight" ? width - step : event.key === "Home" ? min : event.key === "End" ? max : undefined;
    if (next === undefined) return;
    event.preventDefault(); apply(next, true);
  };
  return <div role="separator" aria-orientation="vertical" aria-label={t("catalog.labels.resizeAssistant")}
    aria-valuemin={min} aria-valuemax={max} aria-valuenow={width} aria-valuetext={`${width}px`} tabIndex={0}
    title={t("catalog.labels.dragToResizeDoubleClickToReset")} data-state={dragging ? "dragging" : "idle"}
    className={cn("absolute inset-y-0 left-0 z-20 w-2 cursor-col-resize touch-none outline-none after:absolute after:inset-y-0 after:left-0 after:w-px after:bg-transparent after:content-['']",
      "hover:after:w-0.5 hover:after:bg-border focus-visible:after:w-0.5 focus-visible:after:bg-ring data-[state=dragging]:after:w-0.5 data-[state=dragging]:after:bg-ring")}
    onPointerDown={onPointerDown}
    onDoubleClick={() => apply(ASSISTANT_PANEL_DEFAULT_WIDTH, true)} onKeyDown={onKeyDown} />;
}
