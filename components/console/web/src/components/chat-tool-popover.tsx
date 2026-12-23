import { useCallback, useLayoutEffect, useRef, useState, type ReactElement, type ReactNode, type RefObject } from "react";
import { createPortal } from "react-dom";
import { cn } from "../lib/utils";
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "./ui/popover";

type Tool<Value extends string> = { value: Value; label: string; editor?: boolean; trigger: ReactElement };

/** 工具共用常驻工作面；浮卡与右侧分栏切换时移动 DOM，保留草稿、离开保护和编辑器连接。 */
export function ChatToolPopovers<Value extends string>({ open, value, onOpenChange, tools, children, dockedTool, dockContainer, onReturnFocus, anchorRef }: {
  open: boolean;
  value: Value;
  onOpenChange: (open: boolean, value: Value) => void;
  tools: Tool<Value>[];
  children: ReactNode;
  dockedTool?: Value;
  dockContainer?: HTMLDivElement | null;
  onReturnFocus?: () => void;
  anchorRef?: RefObject<HTMLElement | null>;
}) {
  const [host] = useState(() => {
    const element = document.createElement("div");
    element.className = "flex h-full min-h-0 min-w-0 flex-col";
    return element;
  });
  const parking = useRef<HTMLDivElement>(null);
  const closedByOutside = useRef(false);
  const docked = open && value === dockedTool;
  const place = useCallback((slot: HTMLDivElement | null) => {
    const target = docked ? dockContainer : slot ?? parking.current;
    if (!target) return;
    // 已连接的 iframe 用保留浏览上下文的移动，避免收起或切换工具时重载预览。
    if (host.isConnected && target.isConnected && typeof target.moveBefore === "function") target.moveBefore(host, null);
    else target.appendChild(host);
  }, [host, docked, dockContainer]);
  useLayoutEffect(() => { if (docked || !open || !host.parentNode) place(null); }, [host, place, docked, open]);
  return <>
    <div hidden ref={parking} data-slot="chat-tool-parking" />
    {createPortal(children, host)}
    {tools.map(tool => tool.value === dockedTool ? tool.trigger : <Popover key={tool.value} open={open && value === tool.value} onOpenChange={next => onOpenChange(next, tool.value)}>
      {anchorRef && <PopoverAnchor virtualRef={anchorRef} />}
      <PopoverTrigger asChild>{tool.trigger}</PopoverTrigger>
      <PopoverContent onCloseAutoFocus={event => { if (open || closedByOutside.current) { closedByOutside.current = false; event.preventDefault(); return; } if (onReturnFocus) { event.preventDefault(); onReturnFocus(); } }} align="end" aria-label={tool.label} className={cn(
        "flex h-[min(42rem,var(--radix-popover-content-available-height))] min-h-0 min-w-0 flex-col overflow-hidden p-0",
        tool.editor ? "w-288" : "w-128",
      )} onInteractOutside={event => {
        // 常驻工作面经独立 Portal 渲染；其自身及嵌套模态仍属于当前浮卡。
        const target = event.target;
        if (target instanceof Node && host.contains(target) || target instanceof Element && target.closest('[data-slot="dialog-content"], [data-slot="dialog-overlay"], [data-slot="dialog-positioner"], [role="alertdialog"], [data-slot="dropdown-menu-content"], [data-slot="dropdown-menu-sub-content"], [data-slot="select-content"], [data-slot="combobox-content"], [data-slot="popover-content"]')) event.preventDefault();
        else closedByOutside.current = true;
      }}><div ref={place} className="flex h-full min-h-0 min-w-0 flex-col" /></PopoverContent>
    </Popover>)}
  </>;
}
