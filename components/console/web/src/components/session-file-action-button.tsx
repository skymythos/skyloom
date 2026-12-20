import type { ReactNode } from "react";
import { Button } from "./ui/button";
import { Tooltip, TooltipContent, TooltipTrigger } from "./ui/tooltip";

/** 文件树的图标操作共用提示；禁用项仍可聚焦以解释所需的选择。 */
export function SessionFileActionButton({ label, hint, disabledReason, onClick, children }: {
 label: string; hint?: string; disabledReason?: string; onClick: () => void; children: ReactNode;
}) {
 return <Tooltip><TooltipTrigger asChild><span className="inline-flex rounded-full" tabIndex={disabledReason ? 0 : undefined} aria-label={disabledReason ? disabledReason : undefined}>
  <Button type="button" variant="ghost" size="icon" aria-label={label} disabled={Boolean(disabledReason)} onClick={onClick}>{children}</Button>
 </span></TooltipTrigger><TooltipContent>{disabledReason ?? hint ?? label}</TooltipContent></Tooltip>;
}
