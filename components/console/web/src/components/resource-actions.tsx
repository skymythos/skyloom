import type { ButtonHTMLAttributes, ReactNode } from "react";
import { Link, type LinkProps } from "react-router-dom";
import { cn } from "../lib/utils";
import { Button } from "./ui/button";

export type ResourceActionTone = "default" | "primary" | "danger";

const actionTone: Record<ResourceActionTone, string> = {
  default: "border-transparent bg-transparent text-muted-foreground hover:bg-surface-hover hover:text-foreground",
  primary: "border-transparent bg-surface-selected text-foreground hover:bg-surface-hover",
  danger: "border-transparent bg-transparent text-destructive hover:bg-destructive-soft",
};

const actionBase = "inline-flex h-8 min-w-0 items-center justify-center gap-1.5 rounded-full border px-3 text-xs font-semibold transition-[background-color,border-color,color,transform] focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-console-focus active:scale-[.985] disabled:pointer-events-none disabled:opacity-50";

export function ResourceActions({ children, className, compact = false }: { children: ReactNode; className?: string; compact?: boolean }) {
  return <div className={cn("flex flex-wrap items-center justify-end gap-1.5", compact && "w-full flex-nowrap gap-1 [&>a]:shrink-0 [&>a]:px-1 [&>button]:px-1 [&_svg]:hidden", className)} data-slot="resource-actions">{children}</div>;
}

export function ResourceActionLink({ tone = "default", className, ...props }: LinkProps & { tone?: ResourceActionTone }) {
  return <Link className={cn(actionBase, actionTone[tone], className)} data-slot="resource-action" data-tone={tone} {...props} />;
}

export function ResourceActionButton({ tone = "default", className, type = "button", ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { tone?: ResourceActionTone }) {
  return <Button type={type} variant="ghost" size="sm" className={cn(actionBase, actionTone[tone], className)} data-slot="resource-action" data-tone={tone} {...props} />;
}
