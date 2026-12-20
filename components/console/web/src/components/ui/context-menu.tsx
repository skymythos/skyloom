import { useInteractionBlocked } from "./interaction-boundary";
import * as ContextMenuPrimitive from "@radix-ui/react-context-menu";
import { Check, ChevronRight } from "lucide-react";
import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";

export const ContextMenu = ContextMenuPrimitive.Root;
export const ContextMenuTrigger = forwardRef<ElementRef<typeof ContextMenuPrimitive.Trigger>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.Trigger>>(({ disabled, onKeyDown, ...props }, ref) => <ContextMenuPrimitive.Trigger ref={ref} disabled={disabled} {...props} onKeyDown={(event) => {
  onKeyDown?.(event);
  if (event.defaultPrevented || disabled || !(event.key === "ContextMenu" || (event.shiftKey && event.key === "F10"))) return;
  event.preventDefault();
  // 部分桌面浏览器不会为快捷键派发 contextmenu，统一交回 Radix 处理打开和焦点。
  const { left, bottom } = event.currentTarget.getBoundingClientRect();
  event.currentTarget.dispatchEvent(new MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: left, clientY: bottom }));
}} />);
ContextMenuTrigger.displayName = ContextMenuPrimitive.Trigger.displayName;
export const ContextMenuGroup = ContextMenuPrimitive.Group;
export const ContextMenuRadioGroup = ContextMenuPrimitive.RadioGroup;
export const ContextMenuSub = ContextMenuPrimitive.Sub;

export const ContextMenuContent = forwardRef<ElementRef<typeof ContextMenuPrimitive.Content>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.Content>>(({ className, ...props }, ref) => {
  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return <ContextMenuPrimitive.Portal><ContextMenuPrimitive.Content ref={ref} className={cn("z-[120] min-w-36 max-h-[var(--radix-context-menu-content-available-height)] max-w-[calc(100vw-1.5rem)] overflow-x-hidden overflow-y-auto rounded-xl border border-border bg-surface-raised p-1 text-foreground shadow-popover outline-none", className)} data-slot="context-menu-content" {...props} /></ContextMenuPrimitive.Portal>;
});
ContextMenuContent.displayName = ContextMenuPrimitive.Content.displayName;

export const ContextMenuItem = forwardRef<ElementRef<typeof ContextMenuPrimitive.Item>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.Item> & { variant?: "default" | "destructive" }>(({ className, variant = "default", ...props }, ref) => <ContextMenuPrimitive.Item ref={ref} className={cn("flex min-h-8 cursor-default items-center gap-2 rounded-md px-2.5 py-1.5 text-xs outline-none transition-colors focus:bg-muted data-[disabled]:pointer-events-none data-[disabled]:opacity-50", variant === "destructive" ? "text-destructive focus:bg-destructive/10" : "text-foreground", className)} {...props} />);
ContextMenuItem.displayName = ContextMenuPrimitive.Item.displayName;

export const ContextMenuLabel = forwardRef<ElementRef<typeof ContextMenuPrimitive.Label>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.Label>>(({ className, ...props }, ref) => <ContextMenuPrimitive.Label ref={ref} className={cn("px-2.5 py-1.5 text-2xs font-medium text-muted-foreground", className)} {...props} />);
ContextMenuLabel.displayName = ContextMenuPrimitive.Label.displayName;

export const ContextMenuSeparator = forwardRef<ElementRef<typeof ContextMenuPrimitive.Separator>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.Separator>>(({ className, ...props }, ref) => <ContextMenuPrimitive.Separator ref={ref} className={cn("my-1 h-px bg-border", className)} {...props} />);
ContextMenuSeparator.displayName = ContextMenuPrimitive.Separator.displayName;

export const ContextMenuRadioItem = forwardRef<ElementRef<typeof ContextMenuPrimitive.RadioItem>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.RadioItem>>(({ className, children, ...props }, ref) => <ContextMenuPrimitive.RadioItem ref={ref} className={cn("relative flex min-h-8 cursor-default items-center gap-2 rounded-md py-1.5 pl-7 pr-2.5 text-xs text-foreground outline-none focus:bg-muted data-[disabled]:pointer-events-none data-[disabled]:opacity-50", className)} {...props}><span className="absolute left-2.5 grid size-3 place-items-center"><ContextMenuPrimitive.ItemIndicator><Check className="size-3" /></ContextMenuPrimitive.ItemIndicator></span>{children}</ContextMenuPrimitive.RadioItem>);
ContextMenuRadioItem.displayName = ContextMenuPrimitive.RadioItem.displayName;

export const ContextMenuSubTrigger = forwardRef<ElementRef<typeof ContextMenuPrimitive.SubTrigger>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.SubTrigger>>(({ className, children, ...props }, ref) => <ContextMenuPrimitive.SubTrigger ref={ref} className={cn("flex min-h-8 cursor-default items-center gap-2 rounded-md px-2.5 py-1.5 text-xs outline-none focus:bg-muted data-[state=open]:bg-muted", className)} {...props}>{children}<ChevronRight className="ml-auto size-3" /></ContextMenuPrimitive.SubTrigger>);
ContextMenuSubTrigger.displayName = ContextMenuPrimitive.SubTrigger.displayName;

export const ContextMenuSubContent = forwardRef<ElementRef<typeof ContextMenuPrimitive.SubContent>, ComponentPropsWithoutRef<typeof ContextMenuPrimitive.SubContent>>(({ className, ...props }, ref) => {
  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return <ContextMenuPrimitive.Portal><ContextMenuPrimitive.SubContent ref={ref} className={cn("z-[121] min-w-36 max-h-[var(--radix-context-menu-content-available-height)] max-w-[calc(100vw-1.5rem)] overflow-x-hidden overflow-y-auto rounded-xl border border-border bg-surface-raised p-1 text-foreground shadow-popover outline-none", className)} data-slot="context-menu-sub-content" {...props} /></ContextMenuPrimitive.Portal>;
});
ContextMenuSubContent.displayName = ContextMenuPrimitive.SubContent.displayName;
