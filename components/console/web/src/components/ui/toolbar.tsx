import { forwardRef, useImperativeHandle, useLayoutEffect, useRef, type HTMLAttributes } from "react";
import { cn } from "../../lib/utils";
import { Button, type ButtonProps } from "./button";

type ToolbarControlElement = HTMLButtonElement | HTMLAnchorElement;

function isVisible(item: ToolbarControlElement, toolbar: HTMLDivElement) {
  for (let node: HTMLElement | null = item; node && node !== toolbar; node = node.parentElement) {
    if (node.hidden || node.getAttribute("aria-hidden") === "true" || node.hasAttribute("inert")) return false;
    const style = getComputedStyle(node);
    if (style.display === "none" || style.visibility === "hidden") return false;
  }
  return true;
}

function toolbarItems(toolbar: HTMLDivElement) {
  return Array.from(toolbar.querySelectorAll<ToolbarControlElement>("button, a[href]")).filter((item) =>
    item.closest('[role="toolbar"]') === toolbar
    && !(item instanceof HTMLButtonElement && item.disabled)
    && isVisible(item, toolbar));
}

function installToolbarFallback(toolbar: HTMLDivElement) {
  const originals = new Map<ToolbarControlElement, string | null>();
  let current: ToolbarControlElement | undefined;
  const restore = (item: ToolbarControlElement) => {
    const original = originals.get(item);
    if (original === null) item.removeAttribute("tabindex");
    else if (original !== undefined) item.setAttribute("tabindex", original);
    originals.delete(item);
  };
  const sync = () => {
    const items = toolbarItems(toolbar);
    for (const item of originals.keys()) if (!items.includes(item)) restore(item);
    for (const item of items) if (!originals.has(item)) originals.set(item, item.getAttribute("tabindex"));
    if (!current || !items.includes(current)) current = items[0];
    for (const item of items) item.tabIndex = item === current ? 0 : -1;
  };
  const onFocus = (event: FocusEvent) => {
    const target = event.target;
    if ((target instanceof HTMLButtonElement || target instanceof HTMLAnchorElement) && toolbarItems(toolbar).includes(target)) {
      current = target;
      sync();
    }
  };
  const onKeyDown = (event: KeyboardEvent) => {
    const items = toolbarItems(toolbar);
    const index = items.indexOf(event.target as ToolbarControlElement);
    if (index < 0) return;
    let next: number;
    if (event.key === "Home") next = 0;
    else if (event.key === "End") next = items.length - 1;
    else if (event.key === "ArrowRight" || event.key === "ArrowLeft") {
      const rtl = getComputedStyle(toolbar).direction === "rtl";
      const step = (event.key === "ArrowRight" ? 1 : -1) * (rtl ? -1 : 1);
      next = (index + step + items.length) % items.length;
    } else return;
    event.preventDefault();
    current = items[next];
    sync();
    current.focus({ preventScroll: true });
  };
  sync();
  const observer = new MutationObserver(sync);
  observer.observe(toolbar, { subtree: true, childList: true, attributes: true, attributeFilter: ["disabled", "aria-disabled", "hidden", "aria-hidden", "inert", "class", "style", "href"] });
  toolbar.addEventListener("focusin", onFocus);
  toolbar.addEventListener("keydown", onKeyDown);
  return () => {
    observer.disconnect();
    toolbar.removeEventListener("focusin", onFocus);
    toolbar.removeEventListener("keydown", onKeyDown);
    for (const item of originals.keys()) restore(item);
  };
}

export const Toolbar = forwardRef<HTMLDivElement, HTMLAttributes<HTMLDivElement>>(({ className, ...props }, ref) => {
  const toolbarRef = useRef<HTMLDivElement>(null);
  useImperativeHandle(ref, () => toolbarRef.current!);
  useLayoutEffect(() => {
    const toolbar = toolbarRef.current;
    if (!toolbar || typeof HTMLElement === "undefined" || "focusGroup" in HTMLElement.prototype) return;
    return installToolbarFallback(toolbar);
  }, []);
  return <div {...props} ref={toolbarRef} className={cn("flex min-w-0 items-center gap-1", className)} role="toolbar" aria-orientation="horizontal" {...{ focusgroup: "toolbar wrap" }} />;
});
Toolbar.displayName = "Toolbar";

export const ToolbarButton = forwardRef<HTMLButtonElement, ButtonProps>(({ disabled, className, onClick, ...props }, ref) => (
  <Button {...props} ref={ref} className={cn(disabled && "t-is-disabled", className)} aria-disabled={disabled || undefined} onClick={(event) => {
    if (disabled) {
      event.preventDefault();
      return;
    }
    onClick?.(event);
  }} />
));
ToolbarButton.displayName = "ToolbarButton";
