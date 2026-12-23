import { useInteractionBlocked } from "./interaction-boundary";
import * as DropdownMenuPrimitive from "@radix-ui/react-dropdown-menu";
import { Check, ChevronRight } from "lucide-react";
import { createContext, forwardRef, useContext, type ComponentPropsWithoutRef, type ElementRef } from "react";
import { cn } from "../../lib/utils";
import { useOverlayLayer } from "./overlay-layer-context";

export const DropdownMenu = DropdownMenuPrimitive.Root;
export const DropdownMenuTrigger = DropdownMenuPrimitive.Trigger;
export const DropdownMenuGroup = DropdownMenuPrimitive.Group;
export const DropdownMenuRadioGroup = DropdownMenuPrimitive.RadioGroup;
export const DropdownMenuSub = DropdownMenuPrimitive.Sub;

type DropdownMenuContentProps = ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.Content> & {
  container?: ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.Portal>["container"];
};

type DropdownMenuPortalContainer = ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.Portal>["container"];
const DropdownMenuPortalContainerContext = createContext<DropdownMenuPortalContainer>(undefined);

export const DropdownMenuContent = forwardRef<ElementRef<typeof DropdownMenuPrimitive.Content>, DropdownMenuContentProps>(({ className, sideOffset = 6, container, ...props }, ref) => {
  const layer = useOverlayLayer();
  const inheritedContainer = useContext(DropdownMenuPortalContainerContext);
  const portalContainer = container ?? inheritedContainer;
  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return <DropdownMenuPortalContainerContext.Provider value={portalContainer}>
    <DropdownMenuPrimitive.Portal container={portalContainer}>
      <DropdownMenuPrimitive.Content ref={ref} sideOffset={sideOffset} className={cn(layer === "nested" ? "z-[140]" : "z-[120]", "min-w-36 max-h-[var(--radix-dropdown-menu-content-available-height)] max-w-[calc(100vw-1.5rem)] overflow-x-hidden overflow-y-auto rounded-xl border border-border-overlay bg-surface-overlay p-1.5 text-foreground shadow-popover outline-none", className)} data-slot="dropdown-menu-content" {...props} />
    </DropdownMenuPrimitive.Portal>
  </DropdownMenuPortalContainerContext.Provider>;
});
DropdownMenuContent.displayName = DropdownMenuPrimitive.Content.displayName;

export const DropdownMenuItem = forwardRef<ElementRef<typeof DropdownMenuPrimitive.Item>, ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.Item> & { variant?: "default" | "destructive" }>(({ className, variant = "default", ...props }, ref) => <DropdownMenuPrimitive.Item ref={ref} className={cn("flex min-h-8 cursor-default items-center gap-2 rounded-md px-2.5 py-1.5 text-xs outline-none transition-colors data-[disabled]:pointer-events-none data-[disabled]:opacity-50 [&_svg]:size-3.5 [&_svg]:shrink-0", variant === "destructive" ? "text-destructive focus:bg-destructive-soft" : "text-foreground focus:bg-surface-hover [&_svg]:text-muted-foreground", className)} {...props} />);
DropdownMenuItem.displayName = DropdownMenuPrimitive.Item.displayName;

export const DropdownMenuLabel = forwardRef<ElementRef<typeof DropdownMenuPrimitive.Label>, ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.Label>>(({ className, ...props }, ref) => <DropdownMenuPrimitive.Label ref={ref} className={cn("px-2.5 py-1.5 text-2xs font-medium text-muted-foreground", className)} {...props} />);
DropdownMenuLabel.displayName = DropdownMenuPrimitive.Label.displayName;

export const DropdownMenuSeparator = forwardRef<ElementRef<typeof DropdownMenuPrimitive.Separator>, ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.Separator>>(({ className, ...props }, ref) => <DropdownMenuPrimitive.Separator ref={ref} className={cn("mx-2 my-1 h-px bg-border-soft", className)} {...props} />);
DropdownMenuSeparator.displayName = DropdownMenuPrimitive.Separator.displayName;

export const DropdownMenuRadioItem = forwardRef<ElementRef<typeof DropdownMenuPrimitive.RadioItem>, ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.RadioItem>>(({ className, children, ...props }, ref) => <DropdownMenuPrimitive.RadioItem ref={ref} className={cn("relative flex min-h-8 cursor-default items-center gap-2 rounded-md py-1.5 pl-7 pr-2.5 text-xs text-foreground outline-none focus:bg-muted data-[disabled]:pointer-events-none data-[disabled]:opacity-50", className)} {...props}><span className="absolute left-2.5 grid size-3 place-items-center"><DropdownMenuPrimitive.ItemIndicator><Check className="size-3" /></DropdownMenuPrimitive.ItemIndicator></span>{children}</DropdownMenuPrimitive.RadioItem>);
DropdownMenuRadioItem.displayName = DropdownMenuPrimitive.RadioItem.displayName;

export const DropdownMenuSubTrigger = forwardRef<ElementRef<typeof DropdownMenuPrimitive.SubTrigger>, ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.SubTrigger>>(({ className, children, ...props }, ref) => <DropdownMenuPrimitive.SubTrigger ref={ref} className={cn("flex min-h-8 cursor-default items-center gap-2 rounded-md px-2.5 py-1.5 text-xs outline-none focus:bg-muted data-[state=open]:bg-muted", className)} {...props}>{children}<ChevronRight className="ml-auto size-3" /></DropdownMenuPrimitive.SubTrigger>);
DropdownMenuSubTrigger.displayName = DropdownMenuPrimitive.SubTrigger.displayName;

type DropdownMenuSubContentProps = ComponentPropsWithoutRef<typeof DropdownMenuPrimitive.SubContent> & {
  container?: DropdownMenuPortalContainer;
};

export const DropdownMenuSubContent = forwardRef<ElementRef<typeof DropdownMenuPrimitive.SubContent>, DropdownMenuSubContentProps>(({ className, container, ...props }, ref) => {
  const layer = useOverlayLayer();
  const inheritedContainer = useContext(DropdownMenuPortalContainerContext);
  const portalContainer = container ?? inheritedContainer;
  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return <DropdownMenuPortalContainerContext.Provider value={portalContainer}>
    <DropdownMenuPrimitive.Portal container={portalContainer}>
      <DropdownMenuPrimitive.SubContent ref={ref} className={cn(layer === "nested" ? "z-[141]" : "z-[121]", "min-w-36 max-h-[var(--radix-dropdown-menu-content-available-height)] max-w-[calc(100vw-1.5rem)] overflow-x-hidden overflow-y-auto rounded-xl border border-border-overlay bg-surface-overlay p-1.5 text-foreground shadow-popover outline-none", className)} data-slot="dropdown-menu-sub-content" {...props} />
    </DropdownMenuPrimitive.Portal>
  </DropdownMenuPortalContainerContext.Provider>;
});
DropdownMenuSubContent.displayName = DropdownMenuPrimitive.SubContent.displayName;
