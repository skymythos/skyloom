import { useI18n } from "./use-i18n";
import { type CSSProperties, type KeyboardEvent, type PointerEvent, useRef, useState } from "react";
import { cn } from "../lib/utils";

const SHELL_SIDEBAR_DEFAULT_WIDTH = 240;
const SHELL_SIDEBAR_MIN_WIDTH = SHELL_SIDEBAR_DEFAULT_WIDTH;
const SHELL_SIDEBAR_MAX_WIDTH = 440;
const STORAGE_KEY = "fusion-shell-sidebar-width";
const KEYBOARD_STEP = 16;

type ShellSidebarStyle = CSSProperties & { "--shell-sidebar-width": string; "--shell-sidebar-min-width": string };

/** 侧栏宽度是本机偏好；实际渲染宽度仍由外层 grid 的 clamp 按视口收敛。 */
export function useShellSidebarWidth() {
  const [width, setWidth] = useState(readStoredWidth);
  const style: ShellSidebarStyle = { "--shell-sidebar-width": `${width}px`, "--shell-sidebar-min-width": `${SHELL_SIDEBAR_MIN_WIDTH}px` };
  return { width, setWidth, style };
}

export function ShellSidebarResizer({ width, onWidthChange, en }: { width: number; onWidthChange: (width: number) => void; en: boolean }) { const { t } = useI18n();
  const [dragging, setDragging] = useState(false);
  const start = useRef<{ x: number; width: number } | null>(null);
  const latest = useRef(width);
  const apply = (next: number, persist: boolean) => {
    const value = clampWidth(next);
    latest.current = value;
    onWidthChange(value);
    if (persist) writeStoredWidth(value);
  };
  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    event.preventDefault();
    const rendered = event.currentTarget.parentElement?.getBoundingClientRect().width ?? 0;
    // 视口收敛后从实际宽度起拖，避免手柄与指针脱节。
    start.current = { x: event.clientX, width: rendered > 0 ? Math.min(width, rendered) : width };
    try { event.currentTarget.setPointerCapture(event.pointerId); } catch { /* 合成事件没有活动指针。 */ }
    setDragging(true);
    document.body.classList.add("cursor-col-resize", "select-none");
  };
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    if (start.current) apply(start.current.width + event.clientX - start.current.x, false);
  };
  const stop = () => {
    if (!start.current) return;
    start.current = null;
    setDragging(false);
    document.body.classList.remove("cursor-col-resize", "select-none");
    writeStoredWidth(latest.current);
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.shiftKey ? KEYBOARD_STEP * 3 : KEYBOARD_STEP;
    const next = event.key === "ArrowLeft" ? width - step : event.key === "ArrowRight" ? width + step : event.key === "Home" ? SHELL_SIDEBAR_MIN_WIDTH : event.key === "End" ? SHELL_SIDEBAR_MAX_WIDTH : undefined;
    if (next === undefined) return;
    event.preventDefault();
    apply(next, true);
  };
  return <div
    role="separator"
    aria-orientation="vertical"
    aria-label={t("catalog.labels.resizeSidebar")}
    aria-valuemin={SHELL_SIDEBAR_MIN_WIDTH}
    aria-valuemax={SHELL_SIDEBAR_MAX_WIDTH}
    aria-valuenow={width}
    aria-valuetext={`${width}px`}
    tabIndex={0}
    title={t("catalog.labels.dragToResizeDoubleClickToReset")}
    data-state={dragging ? "dragging" : "idle"}
    className={cn("group/resizer absolute inset-y-0 right-0 z-20 w-2 cursor-col-resize touch-none outline-none",
      "after:absolute after:inset-y-0 after:right-0 after:w-px after:bg-transparent after:transition-[background-color,width] after:content-['']",
      "hover:after:w-0.5 hover:after:bg-border focus-visible:after:w-0.5 focus-visible:after:bg-ring data-[state=dragging]:after:w-0.5 data-[state=dragging]:after:bg-ring")}
    onPointerDown={onPointerDown}
    onPointerMove={onPointerMove}
    onPointerUp={stop}
    onPointerCancel={stop}
    onLostPointerCapture={stop}
    onDoubleClick={() => apply(SHELL_SIDEBAR_DEFAULT_WIDTH, true)}
    onKeyDown={onKeyDown}
  />;
}

function clampWidth(value: number) {
  return Math.round(Math.min(SHELL_SIDEBAR_MAX_WIDTH, Math.max(SHELL_SIDEBAR_MIN_WIDTH, value)));
}

function readStoredWidth() {
  try {
    const value = Number(window.localStorage.getItem(STORAGE_KEY));
    return value > 0 ? clampWidth(value) : SHELL_SIDEBAR_DEFAULT_WIDTH;
  } catch { return SHELL_SIDEBAR_DEFAULT_WIDTH; }
}

function writeStoredWidth(value: number) {
  try { window.localStorage.setItem(STORAGE_KEY, String(value)); } catch { /* 存储不可用时仅保留本次宽度。 */ }
}
