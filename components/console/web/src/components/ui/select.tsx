import { useInteractionBlocked } from "./interaction-boundary";
import * as SelectPrimitive from "@radix-ui/react-select";
import { CheckIcon, ChevronDownIcon, ChevronUpIcon } from "lucide-react";
import { forwardRef, useEffect, useId, useRef, useState, type ComponentPropsWithoutRef, type ElementRef, type ReactNode } from "react";
import { cn } from "../../lib/utils";
import { useComposerToolbarDismissSignal, useOverlayLayer } from "./overlay-layer-context";

export const Select = SelectPrimitive.Root;
export const SelectValue = SelectPrimitive.Value;

export const SelectTrigger = forwardRef<
  ElementRef<typeof SelectPrimitive.Trigger>,
  ComponentPropsWithoutRef<typeof SelectPrimitive.Trigger>
>(({ className, children, ...props }, ref) => (
  <SelectPrimitive.Trigger
    ref={ref}
    data-slot="select-trigger"
    className={cn(
      "t-input group flex w-full min-w-0 items-center justify-between gap-2 rounded-md border border-border bg-surface-input px-3 text-left text-sm leading-none text-foreground shadow-none outline-none transition-[border-color,box-shadow,background-color] duration-150 data-[placeholder]:text-muted-foreground focus-visible:border-ring focus-visible:ring-3 focus-visible:ring-focus-soft disabled:cursor-not-allowed disabled:bg-surface-subtle disabled:text-muted-foreground disabled:opacity-50 [&>span]:min-w-0 [&>span]:truncate [&>svg]:shrink-0 [&>svg]:text-muted-foreground",
      className,
    )}
    {...props}
  >
    {children}
    <SelectPrimitive.Icon asChild>
      <ChevronDownIcon className="size-4 transition-transform duration-150 group-data-[state=open]:rotate-180" />
    </SelectPrimitive.Icon>
  </SelectPrimitive.Trigger>
));
SelectTrigger.displayName = SelectPrimitive.Trigger.displayName;

const SelectScrollUpButton = forwardRef<
  ElementRef<typeof SelectPrimitive.ScrollUpButton>,
  ComponentPropsWithoutRef<typeof SelectPrimitive.ScrollUpButton>
>(({ className, ...props }, ref) => (
  <SelectPrimitive.ScrollUpButton
    ref={ref}
    data-slot="select-scroll-up-button"
    className={cn("flex h-6 cursor-default items-center justify-center text-muted-foreground", className)}
    {...props}
  >
    <ChevronUpIcon className="size-4" />
  </SelectPrimitive.ScrollUpButton>
));
SelectScrollUpButton.displayName = SelectPrimitive.ScrollUpButton.displayName;

const SelectScrollDownButton = forwardRef<
  ElementRef<typeof SelectPrimitive.ScrollDownButton>,
  ComponentPropsWithoutRef<typeof SelectPrimitive.ScrollDownButton>
>(({ className, ...props }, ref) => (
  <SelectPrimitive.ScrollDownButton
    ref={ref}
    data-slot="select-scroll-down-button"
    className={cn("flex h-6 cursor-default items-center justify-center text-muted-foreground", className)}
    {...props}
  >
    <ChevronDownIcon className="size-4" />
  </SelectPrimitive.ScrollDownButton>
));
SelectScrollDownButton.displayName = SelectPrimitive.ScrollDownButton.displayName;

export const SelectContent = forwardRef<
  ElementRef<typeof SelectPrimitive.Content>,
  ComponentPropsWithoutRef<typeof SelectPrimitive.Content>
>(({ className, children, position = "popper", ...props }, ref) => {
  const layer = useOverlayLayer();

  const blocked = useInteractionBlocked();
  if (blocked) return null;
  return <SelectPrimitive.Portal>
    <SelectPrimitive.Content
      ref={ref}
      data-slot="select-content"
      collisionPadding={8}
      className={cn(
        "relative max-h-[min(300px,var(--radix-select-content-available-height))] min-w-32 overflow-x-hidden overflow-y-auto rounded-xl border border-border-overlay bg-surface-overlay text-foreground shadow-popover",
        layer === "nested" ? "z-[140]" : "z-[120]",
        position === "popper" && "max-w-[min(var(--radix-select-content-available-width),max(36rem,var(--radix-select-trigger-width)))] data-[side=bottom]:translate-y-1 data-[side=left]:-translate-x-1 data-[side=right]:translate-x-1 data-[side=top]:-translate-y-1",
        className,
      )}
      position={position}
      sideOffset={4}
      {...props}
    >
      <SelectScrollUpButton />
      <SelectPrimitive.Viewport
        data-slot="select-viewport"
        className={cn(
          "p-1",
          position === "popper" && "w-full min-w-[var(--radix-select-trigger-width)] scroll-my-1",
        )}
      >
        {children}
      </SelectPrimitive.Viewport>
      <SelectScrollDownButton />
    </SelectPrimitive.Content>
  </SelectPrimitive.Portal>;
});
SelectContent.displayName = SelectPrimitive.Content.displayName;

const SelectLabel = forwardRef<
  ElementRef<typeof SelectPrimitive.Label>,
  ComponentPropsWithoutRef<typeof SelectPrimitive.Label>
>(({ className, ...props }, ref) => (
  <SelectPrimitive.Label
    ref={ref}
    data-slot="select-label"
    className={cn("px-2 py-1.5 text-xs font-semibold text-muted-foreground", className)}
    {...props}
  />
));
SelectLabel.displayName = SelectPrimitive.Label.displayName;

type SelectDescriptionTone = "muted" | "destructive";

/** description 只在列表里显示；选中后触发器只显示 children。 */
export const SelectItem = forwardRef<
  ElementRef<typeof SelectPrimitive.Item>,
  ComponentPropsWithoutRef<typeof SelectPrimitive.Item> & { description?: ReactNode; descriptionTone?: SelectDescriptionTone; icon?: ReactNode }
>(({ className, children, description, descriptionTone = "muted", icon, ...props }, ref) => {
  const descriptionId = useId();
  const itemLabel = icon
    ? <span className="inline-flex min-w-0 max-w-full items-center gap-2 align-middle">
      <span aria-hidden="true" className="flex size-4 shrink-0 items-center justify-center">{icon}</span>
      <span className="min-w-0 truncate">{children}</span>
    </span>
    : children;
  return (
  <SelectPrimitive.Item
    ref={ref}
    data-slot="select-item"
    aria-describedby={description ? descriptionId : undefined}
    className={cn(
      "relative flex min-h-8 w-full cursor-default select-none items-center rounded-md py-1.5 pr-8 pl-8 text-sm leading-snug outline-none data-[disabled]:pointer-events-none data-[disabled]:text-muted-foreground data-[highlighted]:bg-surface-selected data-[highlighted]:text-foreground data-[state=checked]:bg-surface-selected data-[state=checked]:font-medium data-[state=checked]:text-console-action",
      descriptionTone !== "destructive" && "data-[disabled]:opacity-50",
      className,
    )}
    {...props}
  >
    <span className="absolute left-2 flex size-4 items-center justify-center">
      <SelectPrimitive.ItemIndicator>
        <CheckIcon className="size-4" />
      </SelectPrimitive.ItemIndicator>
    </span>
    {description
      ? <span className="grid min-w-0 gap-0.5 break-words [overflow-wrap:anywhere]">
        <SelectPrimitive.ItemText>{itemLabel}</SelectPrimitive.ItemText>
        <span id={descriptionId} data-slot="select-item-description" className={cn("break-words text-xs [overflow-wrap:anywhere]", descriptionTone === "destructive" ? "text-destructive" : "text-muted-foreground")}>{description}</span>
      </span>
      : <span className="min-w-0 break-words [overflow-wrap:anywhere]"><SelectPrimitive.ItemText>{itemLabel}</SelectPrimitive.ItemText></span>}
  </SelectPrimitive.Item>
  );
});
SelectItem.displayName = SelectPrimitive.Item.displayName;

const SelectSeparator = forwardRef<
  ElementRef<typeof SelectPrimitive.Separator>,
  ComponentPropsWithoutRef<typeof SelectPrimitive.Separator>
>(({ className, ...props }, ref) => (
  <SelectPrimitive.Separator
    ref={ref}
    data-slot="select-separator"
    className={cn("pointer-events-none -mx-1 my-1 h-px bg-border-soft", className)}
    {...props}
  />
));
SelectSeparator.displayName = SelectPrimitive.Separator.displayName;

export interface SelectControlOption {
  value: string;
  label: string;
  /** 图标仅作装饰，不参与选值；可访问文本仍使用 label。 */
  icon?: ReactNode;
  /** 仅在候选列表中展示的补充说明；注意事项使用 destructive。 */
  description?: string;
  descriptionTone?: SelectDescriptionTone;
  disabled?: boolean;
}

export function SelectControl({
  ariaLabel,
  value,
  placeholder,
  options,
  disabled = false,
  width = "full",
  allowTruncate = false,
  triggerClassName,
  onChange,
}: {
  ariaLabel: string;
  value: string;
  placeholder: string;
  options: SelectControlOption[];
  disabled?: boolean;
  width?: "full" | "auto";
  allowTruncate?: boolean;
  triggerClassName?: string;
  onChange: (value: string) => void;
}) {
  const dismissSignal = useComposerToolbarDismissSignal();
  const [open, setOpen] = useState(false);
  const openRef = useRef(open);
  openRef.current = open;
  const prevDismissRef = useRef(dismissSignal);
  useEffect(() => {
    if (prevDismissRef.current === dismissSignal) return;
    prevDismissRef.current = dismissSignal;
    if (!openRef.current) return;
    setOpen(false);
  }, [dismissSignal]);
  return (
    <Select open={open} onOpenChange={setOpen} disabled={disabled} value={value} onValueChange={next => {
      // Radix 的隐藏 select 在新候选尚未注册时会回传空值；候选更新不能清除受控值。
      if (next !== value && options.some(option => option.value === next && !option.disabled)) onChange(next);
    }}>
      <SelectTrigger
        aria-label={ariaLabel}
        data-allow-truncate={allowTruncate ? "" : undefined}
        className={cn(width === "auto" && "w-auto min-w-24 max-w-full shrink-0 whitespace-nowrap", triggerClassName)}
      >
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent>
        {options.map((option) => (
          <SelectItem disabled={option.disabled} key={option.value} value={option.value} description={option.description} descriptionTone={option.descriptionTone} icon={option.icon} textValue={option.label}>
            {option.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
