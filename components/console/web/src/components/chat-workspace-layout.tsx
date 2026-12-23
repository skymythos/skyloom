import { useI18n } from "./use-i18n";
import { LocalizedError } from "../lib/i18n-errors";
import { type CSSProperties, type KeyboardEvent, type PointerEvent, type ReactNode, createContext, useContext, useEffect, useMemo, useRef, useState } from "react";
import { Columns3, GripVertical, Rows3 } from "lucide-react";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "./ui/select";

export type WorkspaceLayout = "columns" | "stacked";

type WorkspaceDockContextValue = {
  layout: WorkspaceLayout;
  onLayoutChange: (layout: WorkspaceLayout) => void;
  beginDocking: (event: PointerEvent<HTMLButtonElement>) => void;
  docking: boolean;
  dockTarget: WorkspaceLayout | null;
};

const WorkspaceDockContext = createContext<WorkspaceDockContextValue | null>(null);

type WorkspaceSizes = { main: number; singleMain: number; stackedMain: number; sidecar: number; inspectorTop: number };
type WorkspaceStyle = CSSProperties & {
  "--workspace-main": string;
  "--workspace-sidecar": string;
  "--workspace-inspector": string;
  "--workspace-inspector-top": string;
  "--workspace-inspector-bottom": string;
};

export function ChatWorkspaceLayout({
  layout,
  onLayoutChange,
  main,
  sidecar,
  inspector,
  inspectorOpen = true,
  secondaryPresentation = "split",
  defaultMainPercent = 50,
  storageKey,
  minMainPixels = 0,
  minInspectorPixels = 0,
}: {
  layout: WorkspaceLayout;
  onLayoutChange: (layout: WorkspaceLayout) => void;
  main: ReactNode;
  sidecar?: ReactNode;
  inspector?: ReactNode;
  inspectorOpen?: boolean;
  secondaryPresentation?: "split" | "overlay";
  defaultMainPercent?: number;
  storageKey?: string;
  minMainPixels?: number;
  minInspectorPixels?: number;
}) {
  const { t } = useI18n();
  const rootRef = useRef<HTMLDivElement>(null);
  const pointerRef = useRef<{ kind: "main" | "sidecar" | "inspector" | "dock"; pointerId: number; x: number; y: number } | null>(null);
  const [sizeProfile, setSizeProfile] = useState(() => ({ storageKey, sizes: readWorkspaceSizes(storageKey, defaultMainPercent) }));
  // 切换面板只恢复其尺寸偏好，不用 key 重挂载主会话而丢失草稿、焦点与滚动。
  if (sizeProfile.storageKey !== storageKey) setSizeProfile({ storageKey, sizes: readWorkspaceSizes(storageKey, defaultMainPercent) });
  const sizes = sizeProfile.sizes;
  const setSizes = (update: (current: WorkspaceSizes) => WorkspaceSizes) => setSizeProfile(current => ({ ...current, sizes: update(current.sizes) }));
  const [width, setWidth] = useState(0);
  const [dragging, setDragging] = useState(false);
  const [dockTarget, setDockTarget] = useState<WorkspaceLayout | null>(null);
  const availableWidth = Math.max(0, width - 9);
  const mainMin = availableWidth ? Math.min(75, Math.max(35, minMainPixels / availableWidth * 100)) : 35;
  const mainMax = availableWidth ? Math.max(mainMin, Math.min(75, 100 - minInspectorPixels / availableWidth * 100)) : 75;

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const update = () => setWidth(root.getBoundingClientRect().width);
    update();
    const observer = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(update);
    observer?.observe(root);
    return () => observer?.disconnect();
  }, []);
  useEffect(() => {
    if (storageKey) try { localStorage.setItem(storageKey, JSON.stringify(sizes)); } catch { /* 浏览器不允许存储时，仍可在当前页面调整。 */ }
  }, [sizes, storageKey]);

  const updateSize = (kind: "main" | "sidecar" | "inspector", raw: number) => {
    setSizes((current) => {
      if (kind === "main") return layout === "columns" ? sidecarVisible && inspectorVisible ? { ...current, main: clamp(raw, 25, Math.max(25, 100 - current.sidecar - 25)) } : { ...current, singleMain: clamp(raw, mainMin, mainMax) } : { ...current, stackedMain: clamp(raw, mainMin, mainMax) };
      if (kind === "inspector") return { ...current, inspectorTop: clamp(raw, 25, 75) };
      return { ...current, sidecar: clamp(raw, 25, Math.max(25, 100 - current.main - 25)) };
    });
  };

  const resetSize = (kind: "main" | "sidecar" | "inspector") => {
    updateSize(kind, kind === "main" ? layout === "columns" && sidecarVisible && inspectorVisible ? 32 : defaultMainPercent : kind === "sidecar" ? 28 : 50);
  };

  const pointerPosition = (event: globalThis.PointerEvent, kind: "main" | "sidecar" | "inspector") => {
    const rect = rootRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0 || rect.height <= 0) return;
    if (kind === "inspector") updateSize(kind, ((event.clientY - rect.top) / rect.height) * 100);
    else {
      const percentage = ((event.clientX - rect.left) / rect.width) * 100;
      updateSize(kind, kind === "sidecar" ? percentage - sizes.main : percentage);
    }
  };

  const dockTargetAt = (active: NonNullable<typeof pointerRef.current>, event: globalThis.PointerEvent) => {
    const distance = Math.hypot(event.clientX - active.x, event.clientY - active.y);
    const rect = rootRef.current?.getBoundingClientRect();
    if (distance < 12 || !rect || event.clientX < rect.left || event.clientX > rect.right || event.clientY < rect.top || event.clientY > rect.bottom) return null;
    return event.clientY < rect.top + rect.height / 2 ? "columns" : "stacked" as WorkspaceLayout;
  };

  const endPointer = (event?: globalThis.PointerEvent) => {
    const active = pointerRef.current;
    if (!active) return;
    if (event && event.pointerId !== active.pointerId) return;
    pointerRef.current = null;
    setDragging(false);
    const target = active.kind === "dock" && event ? dockTargetAt(active, event) : null;
    if (target) onLayoutChange(target);
    setDockTarget(null);
  };

  useEffect(() => {
    const move = (event: globalThis.PointerEvent) => {
      const active = pointerRef.current;
      if (!active || event.pointerId !== active.pointerId) return;
      if (active.kind === "dock") {
        setDockTarget(dockTargetAt(active, event));
        return;
      }
      pointerPosition(event, active.kind);
    };
    const up = (event: globalThis.PointerEvent) => endPointer(event);
    const cancel = () => endPointer();
    const keydown = (event: globalThis.KeyboardEvent) => { if (event.key === "Escape" && pointerRef.current?.kind === "dock") { event.preventDefault(); endPointer(); } };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("keydown", keydown);
    return () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", cancel);
      window.removeEventListener("keydown", keydown);
    };
  });

  const beginResize = (kind: "main" | "sidecar" | "inspector", event: PointerEvent<HTMLDivElement>) => {
    if (event.button !== 0) return;
    event.preventDefault();
    pointerRef.current = { kind, pointerId: event.pointerId, x: event.clientX, y: event.clientY };
    setDragging(true);
    try { event.currentTarget.setPointerCapture(event.pointerId); } catch { /* JSDOM may not own this pointer. */ }
    pointerPosition(event.nativeEvent, kind);
  };
  const beginDocking = (event: PointerEvent<HTMLButtonElement>) => {
    if (event.button !== 0) return;
    event.preventDefault();
    pointerRef.current = { kind: "dock", pointerId: event.pointerId, x: event.clientX, y: event.clientY };
    setDragging(true);
    try { event.currentTarget.setPointerCapture(event.pointerId); } catch { /* JSDOM may not own this pointer. */ }
  };
  const onSeparatorKeyDown = (kind: "main" | "sidecar" | "inspector", event: KeyboardEvent<HTMLDivElement>) => {
    const step = event.shiftKey ? 6 : 2;
    let next: number | undefined;
    if (kind === "inspector") {
      if (event.key === "ArrowUp") next = sizes.inspectorTop - step;
      if (event.key === "ArrowDown") next = sizes.inspectorTop + step;
      if (event.key === "Home") next = 25;
      if (event.key === "End") next = 75;
    } else {
      const current = kind === "main" ? (layout === "columns" ? sidecarVisible && inspectorVisible ? sizes.main : singleMain : stackedMain) : sizes.sidecar;
      if (event.key === "ArrowLeft") next = current - step;
      if (event.key === "ArrowRight") next = current + step;
      if (event.key === "Home") next = kind === "main" ? (layout === "columns" && sidecarVisible && inspectorVisible ? 25 : mainMin) : 25;
      if (event.key === "End") next = kind === "main" ? (layout === "columns" && sidecarVisible && inspectorVisible ? 100 - sizes.sidecar - 25 : mainMax) : 100 - sizes.main - 25;
    }
    if (next === undefined) return;
    event.preventDefault();
    updateSize(kind, next);
  };

  const context = useMemo(() => ({ layout, onLayoutChange, beginDocking, docking: dragging && pointerRef.current?.kind === "dock", dockTarget }), [dockTarget, dragging, layout, onLayoutChange]);
  const inspectorVisible = Boolean(inspector && inspectorOpen);
  const sidecarVisible = Boolean(sidecar);
  const hasSecondaryPane = sidecarVisible || inspectorVisible;
  const overlay = secondaryPresentation === "overlay";
  const singleMain = clamp(sizes.singleMain, mainMin, mainMax);
  const stackedMain = clamp(sizes.stackedMain, mainMin, mainMax);
  const gridClassName = overlay ? "grid-cols-1 grid-rows-1" : layout === "columns"
    ? sidecarVisible && inspectorVisible
      ? "grid-cols-[minmax(0,var(--workspace-main))_9px_minmax(0,var(--workspace-sidecar))_9px_minmax(0,var(--workspace-inspector))]"
      : hasSecondaryPane ? "grid-cols-[minmax(0,var(--workspace-main))_9px_minmax(0,var(--workspace-inspector))]" : "grid-cols-1"
    : sidecarVisible && inspectorVisible
      ? "grid-cols-[minmax(0,var(--workspace-main))_9px_minmax(0,var(--workspace-inspector))] grid-rows-[minmax(0,var(--workspace-inspector-top))_9px_minmax(0,var(--workspace-inspector-bottom))]"
      : hasSecondaryPane ? "grid-cols-[minmax(0,var(--workspace-main))_9px_minmax(0,var(--workspace-inspector))]" : "grid-cols-1";
  const workspaceStyle: WorkspaceStyle = {
    "--workspace-main": `${layout === "stacked" ? (hasSecondaryPane ? stackedMain : 100) : (sidecarVisible && inspectorVisible ? sizes.main : singleMain)}fr`,
    "--workspace-sidecar": `${sidecarVisible && !inspectorVisible ? 100 - singleMain : sizes.sidecar}fr`,
    "--workspace-inspector": `${layout === "stacked" ? 100 - stackedMain : sidecarVisible && inspectorVisible ? Math.max(25, 100 - sizes.main - sizes.sidecar) : 100 - singleMain}fr`,
    "--workspace-inspector-top": `${sizes.inspectorTop}fr`,
    "--workspace-inspector-bottom": `${100 - sizes.inspectorTop}fr`,
  };

  return <WorkspaceDockContext.Provider value={context}>
    <section className="flex size-full min-h-0 min-w-0 flex-col overflow-hidden bg-surface-raised" aria-label={t("chat.chatWorkspaceLayout.conversationWorkspace")} data-slot="chat-workspace-layout" data-layout={layout} data-secondary-presentation={secondaryPresentation} data-dragging={dragging || undefined}>
      <div
        ref={rootRef}
        className={cn(
          "relative grid min-h-0 min-w-0 flex-1 grid-cols-1 grid-rows-1 overflow-hidden",
          gridClassName,
        )}
        style={workspaceStyle}
        data-slot="chat-workspace-grid"
      >
        <WorkspaceSlot name="main" className={overlay ? "col-start-1 row-start-1" : layout === "columns" ? "col-start-1 row-span-1" : "col-start-1 row-span-3"} hidden={overlay && hasSecondaryPane}>{main}</WorkspaceSlot>
        <WorkspaceSeparator kind="main" layout={layout} threeColumns={sidecarVisible && inspectorVisible} value={layout === "columns" ? sidecarVisible && inspectorVisible ? sizes.main : singleMain : stackedMain} minValue={layout === "columns" && sidecarVisible && inspectorVisible ? 25 : mainMin} maxValue={layout === "columns" && sidecarVisible && inspectorVisible ? 100 - sizes.sidecar - 25 : mainMax} onPointerDown={beginResize} onKeyDown={onSeparatorKeyDown} onReset={resetSize} hidden={overlay || !hasSecondaryPane} />
        <WorkspaceSlot name="sidecar" className={overlay ? "col-start-1 row-start-1" : layout === "columns" || !inspectorVisible ? "col-start-3 row-span-1" : "col-start-3 row-start-3"} hidden={!sidecarVisible || overlay && inspectorVisible}>{sidecar}</WorkspaceSlot>
        <WorkspaceSeparator kind="sidecar" layout={layout} threeColumns={sidecarVisible && inspectorVisible} value={sizes.sidecar} maxValue={100 - sizes.main - 25} onPointerDown={beginResize} onKeyDown={onSeparatorKeyDown} onReset={resetSize} hidden={overlay || layout === "stacked" || !sidecarVisible || !inspectorVisible} />
        <WorkspaceSlot name="inspector" className={overlay ? "col-start-1 row-start-1" : layout === "columns" ? sidecarVisible ? "col-start-5 row-span-1" : "col-start-3 row-span-1" : "col-start-3 row-start-1"} hidden={!inspectorVisible}>{inspector}</WorkspaceSlot>
        <WorkspaceSeparator kind="inspector" layout={layout} threeColumns={sidecarVisible && inspectorVisible} value={sizes.inspectorTop} maxValue={75} onPointerDown={beginResize} onKeyDown={onSeparatorKeyDown} onReset={resetSize} hidden={overlay || layout === "columns" || !sidecarVisible || !inspectorVisible} />
        {dockTarget && <div className="pointer-events-none absolute inset-0 z-10 grid grid-rows-2 bg-surface-raised/80 p-3" aria-live="polite" data-slot="workspace-dock-target">
          <div className={cn("flex items-center justify-center border-2 border-dashed text-sm font-medium", dockTarget === "columns" ? "border-foreground bg-surface-selected text-foreground" : "border-transparent text-muted-foreground")}>{t("chat.chatWorkspaceLayout.releaseForThreeColumnLayout")}</div>
          <div className={cn("flex items-center justify-center border-2 border-dashed text-sm font-medium", dockTarget === "stacked" ? "border-foreground bg-surface-selected text-foreground" : "border-transparent text-muted-foreground")}>{t("chat.chatWorkspaceLayout.releaseToStackPanelsOnTheRight")}</div>
        </div>}
      </div>
    </section>
  </WorkspaceDockContext.Provider>;
}

export function WorkspaceDockHandle({ className }: { className?: string }) {
  const { t } = useI18n();
  const context = useContext(WorkspaceDockContext);
  if (!context) throw new LocalizedError("chat.chatWorkspaceLayout.workspacedockhandleMustBeInsideAChatWorkspaceLayout");
  return <div className={cn("flex min-w-0 items-center gap-2", className)} data-slot="workspace-dock-handle">
    <Button variant="ghost" size="icon" type="button" aria-label={t("chat.chatWorkspaceLayout.dragToSwitchWorkspaceLayouts")} aria-pressed={context.docking} onPointerDown={context.beginDocking}><GripVertical size={16} /></Button>
    <Select value={context.layout} onValueChange={(value) => context.onLayoutChange(value as WorkspaceLayout)}>
      <SelectTrigger className="h-8 min-h-8 w-auto shrink-0 whitespace-nowrap" aria-label={t("chat.chatWorkspaceLayout.workspaceLayout")}><SelectValue /></SelectTrigger>
      <SelectContent>
        <SelectItem value="columns"><span className="flex items-center gap-2"><Columns3 size={14} />{t("chat.chatWorkspaceLayout.threeColumns")}</span></SelectItem>
        <SelectItem value="stacked"><span className="flex items-center gap-2"><Rows3 size={14} />{t("chat.chatWorkspaceLayout.stackedRightPanels")}</span></SelectItem>
      </SelectContent>
    </Select>
  </div>;
}

function WorkspaceSlot({ name, hidden = false, className, children }: { name: "main" | "sidecar" | "inspector"; hidden?: boolean; className: string; children?: ReactNode }) {
  return <div className={cn("min-h-0 min-w-0 overflow-hidden", hidden ? "hidden" : "flex", className)} data-slot={`chat-workspace-${name}`} aria-hidden={hidden || undefined}>{children}</div>;
}

function WorkspaceSeparator({ kind, layout, threeColumns, value, minValue, maxValue, hidden = false, onPointerDown, onKeyDown, onReset }: {
  kind: "main" | "sidecar" | "inspector";
  layout: WorkspaceLayout;
  threeColumns: boolean;
  value: number;
  minValue?: number;
  maxValue: number;
  hidden?: boolean;
  onPointerDown: (kind: "main" | "sidecar" | "inspector", event: PointerEvent<HTMLDivElement>) => void;
  onKeyDown: (kind: "main" | "sidecar" | "inspector", event: KeyboardEvent<HTMLDivElement>) => void;
  onReset: (kind: "main" | "sidecar" | "inspector") => void;
}) {
  const { t } = useI18n();
  const horizontal = kind === "inspector";
  const desktopClassName = kind === "main"
    ? layout === "columns" ? "col-start-2 row-start-1" : "col-start-2 row-span-3"
    : kind === "sidecar" ? "col-start-4 row-start-1" : "col-start-3 row-start-2";
  return <div
    className={cn("group relative touch-none outline-none", hidden ? "hidden" : "block", horizontal ? "cursor-row-resize" : "cursor-col-resize", desktopClassName, horizontal ? "before:absolute before:inset-x-0 before:top-1/2 before:h-px before:bg-border before:transition-all hover:before:h-0.5 focus-visible:before:h-0.5" : "before:absolute before:inset-y-0 before:left-1/2 before:w-px before:bg-border before:transition-all hover:before:w-0.5 focus-visible:before:w-0.5")}
    data-slot={`chat-workspace-${kind}-separator`}
    role="separator"
    hidden={hidden}
    aria-label={kind === "main" ? t("chat.chatWorkspaceLayout.adjustMainSessionWidth") : kind === "sidecar" ? t("chat.chatWorkspaceLayout.adjustTemporarySideChatWidth") : t("chat.chatWorkspaceLayout.adjustSessionDetailsHeight")}
    aria-orientation={horizontal ? "horizontal" : "vertical"}
    aria-valuemin={minValue ?? (kind === "main" && (layout !== "columns" || !threeColumns) ? 35 : 25)}
    aria-valuemax={maxValue}
    aria-valuenow={Math.round(value)}
    tabIndex={hidden ? -1 : 0}
    title={t("chat.chatWorkspaceLayout.dragToAdjustSizeDoubleClickTo")}
    onPointerDown={(event) => onPointerDown(kind, event)}
    onKeyDown={(event) => onKeyDown(kind, event)}
    onDoubleClick={() => onReset(kind)}
  />;
}

function clamp(value: number, min: number, max: number) { return Math.min(max, Math.max(min, value)); }

function readWorkspaceSizes(storageKey: string | undefined, defaultMainPercent: number): WorkspaceSizes {
  const defaults = { main: 32, singleMain: clamp(defaultMainPercent, 35, 75), stackedMain: clamp(defaultMainPercent, 35, 75), sidecar: 28, inspectorTop: 50 };
  if (!storageKey) return defaults;
  try {
    const value: unknown = JSON.parse(localStorage.getItem(storageKey) ?? "null");
    if (!value || typeof value !== "object") return defaults;
    const stored = value as WorkspaceSizes;
    if (!Object.keys(defaults).every(key => typeof stored[key as keyof WorkspaceSizes] === "number" && Number.isFinite(stored[key as keyof WorkspaceSizes]))) return defaults;
    const sidecar = clamp(stored.sidecar, 25, 50);
    return { main: clamp(stored.main, 25, 100 - sidecar - 25), singleMain: clamp(stored.singleMain, 35, 75), stackedMain: clamp(stored.stackedMain, 35, 75), sidecar, inspectorTop: clamp(stored.inspectorTop, 25, 75) };
  } catch { return defaults; }
}
