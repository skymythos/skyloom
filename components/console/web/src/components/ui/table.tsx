"use client";

import * as React from "react";
import { cva, type VariantProps } from "class-variance-authority";
import { MoreHorizontal } from "lucide-react";
import { cn } from "../../lib/utils";
import { Button, type ButtonProps } from "./button";

const stickyFirstColumnClasses = [
  "[&_tr:has(>:nth-child(3))>:first-child]:sticky",
  "[&_tr:has(>:nth-child(3))>:first-child]:left-0",
  "[&_tr:has(>:nth-child(3))>:first-child]:after:pointer-events-none",
  "[&_tr:has(>:nth-child(3))>:first-child]:after:absolute",
  "[&_tr:has(>:nth-child(3))>:first-child]:after:inset-y-0",
  "[&_tr:has(>:nth-child(3))>:first-child]:after:right-0",
  "[&_tr:has(>:nth-child(3))>:first-child]:after:w-px",
  "[&_tr:has(>:nth-child(3))>:first-child]:after:bg-border-soft",
  "[&_thead_tr:has(>:nth-child(3))>:first-child]:z-20",
  "[&_thead_tr:has(>:nth-child(3))>:first-child]:bg-surface-subtle",
  "[&_tbody_tr:has(>:nth-child(3))>:first-child]:z-10",
  "[&_tbody_tr:has(>:nth-child(3))>:first-child]:bg-background",
  "[&_tbody_tr:hover:has(>:nth-child(3))>:first-child]:bg-surface-hover",
  "[&_tbody_tr:has([aria-expanded=true]):has(>:nth-child(3))>:first-child]:bg-muted",
  "[&_tbody_tr[data-state=selected]:has(>:nth-child(3))>:first-child]:bg-muted",
  "[&_tbody_tr[aria-selected=true]:has(>:nth-child(3))>:first-child]:bg-muted",
].join(" ");

const stickyLastColumnBothClasses = [
  "[&_tr:has(>:nth-child(3))>:last-child]:sticky",
  "[&_tr:has(>:nth-child(3))>:last-child]:right-0",
  "[&_tr:has(>:nth-child(3))>:last-child]:before:pointer-events-none",
  "[&_tr:has(>:nth-child(3))>:last-child]:before:absolute",
  "[&_tr:has(>:nth-child(3))>:last-child]:before:inset-y-0",
  "[&_tr:has(>:nth-child(3))>:last-child]:before:left-0",
  "[&_tr:has(>:nth-child(3))>:last-child]:before:w-px",
  "[&_tr:has(>:nth-child(3))>:last-child]:before:bg-border-soft",
  "[&_thead_tr:has(>:nth-child(3))>:last-child]:z-20",
  "[&_thead_tr:has(>:nth-child(3))>:last-child]:bg-surface-subtle",
  "[&_tbody_tr:has(>:nth-child(3))>:last-child]:z-10",
  "[&_tbody_tr:has(>:nth-child(3))>:last-child]:bg-background",
  "[&_tbody_tr:hover:has(>:nth-child(3))>:last-child]:bg-surface-hover",
  "[&_tbody_tr:has([aria-expanded=true]):has(>:nth-child(3))>:last-child]:bg-muted",
  "[&_tbody_tr[data-state=selected]:has(>:nth-child(3))>:last-child]:bg-muted",
  "[&_tbody_tr[aria-selected=true]:has(>:nth-child(3))>:last-child]:bg-muted",
].join(" ");

const stickyEndColumnClasses = [
  "[&_tr>:last-child]:sticky",
  "[&_tr>:last-child]:right-0",
  "[&_tr>:last-child]:before:pointer-events-none",
  "[&_tr>:last-child]:before:absolute",
  "[&_tr>:last-child]:before:inset-y-0",
  "[&_tr>:last-child]:before:left-0",
  "[&_tr>:last-child]:before:w-px",
  "[&_tr>:last-child]:before:bg-border-soft",
  "[&_thead_tr>:last-child]:z-20",
  "[&_thead_tr>:last-child]:bg-surface-subtle",
  "[&_tbody_tr>:last-child]:z-10",
  "[&_tbody_tr>:last-child]:bg-background",
  "[&_tbody_tr:hover>:last-child]:bg-surface-hover",
  "[&_tbody_tr:has([aria-expanded=true])>:last-child]:bg-muted",
  "[&_tbody_tr[data-state=selected]>:last-child]:bg-muted",
  "[&_tbody_tr[aria-selected=true]>:last-child]:bg-muted",
].join(" ");

const tableVariants = cva("w-full border-separate border-spacing-0 caption-bottom text-sm outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-foreground/60 [&_thead_tr>th]:border-b [&_thead_tr>th]:border-border [&_tbody_tr>td]:border-b [&_tbody_tr>td]:border-border [&_tbody_tr:last-child>td]:border-b-0 [&_tbody_tr>th]:border-b [&_tbody_tr>th]:border-border [&_tbody_tr:last-child>th]:border-b-0", {
  variants: {
    stickyColumns: {
      both: `${stickyFirstColumnClasses} ${stickyLastColumnBothClasses}`,
      end: stickyEndColumnClasses,
      none: "",
    },
  },
  defaultVariants: {
    stickyColumns: "both",
  },
});

function Table({ className, containerClassName, stickyActions, stickyColumns, ...props }: React.ComponentProps<"table"> & VariantProps<typeof tableVariants> & { stickyActions?: boolean; containerClassName?: string }) {
  const resolvedSticky = stickyColumns ?? "both";
  void stickyActions;
  return (
    <div
      data-slot="table-container"
      className={cn("relative w-full overflow-x-auto", containerClassName)}
    >
      <table
        data-slot="table"
        data-sticky-columns={resolvedSticky}
        className={cn(tableVariants({ stickyColumns: resolvedSticky }), className)}
        {...props}
      />
    </div>
  );
}

function TableHeader({ className, ...props }: React.ComponentProps<"thead">) {
  return (
    <thead
      data-slot="table-header"
      className={cn("bg-muted/40 [&_tr]:border-b", className)}
      {...props}
    />
  );
}

function TableBody({ className, ...props }: React.ComponentProps<"tbody">) {
  return (
    <tbody
      data-slot="table-body"
      className={cn("[&_tr:last-child]:border-0", className)}
      {...props}
    />
  );
}

function TableRow({ className, ...props }: React.ComponentProps<"tr">) {
  return (
    <tr
      data-slot="table-row"
      className={cn(
        "border-b border-border transition-colors hover:bg-surface-hover has-aria-expanded:bg-surface-hover data-[state=selected]:bg-muted aria-selected:bg-muted",
        className,
      )}
      {...props}
    />
  );
}

function TableHead({ className, ...props }: React.ComponentProps<"th">) {
  return (
    <th
      data-slot="table-head"
      className={cn(
        "h-10 bg-surface-subtle px-2 text-left align-middle font-medium whitespace-nowrap text-foreground [&:has([role=checkbox])]:pr-0 [&>[role=checkbox]]:translate-y-0.5",
        className,
      )}
      {...props}
    />
  );
}

function TableCell({ className, ...props }: React.ComponentProps<"td">) {
  return (
    <td
      data-slot="table-cell"
      className={cn(
        "p-2 align-middle whitespace-nowrap [&:has([role=checkbox])]:pr-0 [&>[role=checkbox]]:translate-y-0.5",
        className,
      )}
      {...props}
    />
  );
}

function TableActions({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="table-actions"
      className={cn("flex items-center justify-end gap-1 whitespace-nowrap", className)}
      {...props}
    />
  );
}

const TableActionButton = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant = "ghost", size = "xs", asChild = false, type, ...props }, ref) => (
    <Button
      ref={ref}
      type={asChild ? type : (type ?? "button")}
      variant={variant}
      size={size}
      asChild={asChild}
      data-table-action=""
      className={cn("h-7 min-h-7 gap-1 px-2 text-xs [&>svg]:size-3.5 [&>svg]:shrink-0", className)}
      {...props}
    />
  ),
);
TableActionButton.displayName = "TableActionButton";

const TableMoreButton = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, type = "button", children, ...props }, ref) => (
    <Button
      ref={ref}
      type={type}
      variant="ghost"
      size="icon"
      data-table-more=""
      className={cn("t-size-s size-7 min-h-7", className)}
      {...props}
    >
      {children ?? <MoreHorizontal className="size-4" aria-hidden="true" />}
    </Button>
  ),
);
TableMoreButton.displayName = "TableMoreButton";

export {
  Table,
  TableHeader,
  TableBody,
  TableHead,
  TableRow,
  TableCell,
  TableActions,
  TableActionButton,
  TableMoreButton,
};
