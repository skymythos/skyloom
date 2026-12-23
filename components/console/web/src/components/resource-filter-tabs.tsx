import type { ReactNode } from "react";
import { cn } from "../lib/utils";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";

export interface ResourceFilterOption<Value extends string> {
  value: Value;
  label: ReactNode;
}

export function ResourceFilterTabs<Value extends string>({
  ariaLabel,
  value,
  options,
  onChange,
  className,
}: {
  ariaLabel: string;
  value: Value;
  options: readonly ResourceFilterOption<Value>[];
  onChange: (value: Value) => void;
  className?: string;
}) {
  return <Tabs className="min-w-0" value={value} onValueChange={(nextValue) => onChange(nextValue as Value)}>
    <TabsList
      className={cn("h-10 max-w-full overflow-x-auto rounded-lg border border-border [scrollbar-width:none] [&::-webkit-scrollbar]:hidden", className)}
      data-slot="resource-filter-tabs"
      aria-label={ariaLabel}
    >
      {options.map((option) => <TabsTrigger className="h-8 rounded-md" value={option.value} key={option.value}>{option.label}</TabsTrigger>)}
    </TabsList>
  </Tabs>;
}
