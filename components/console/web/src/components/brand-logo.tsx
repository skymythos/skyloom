import { cn } from "../lib/utils";
import { useConsolePreferences } from "./console-preferences";

/** 公司字标使用固定字形并保留可访问名称。 */
export function BrandLogo({ className, compact = false, decorative = false }: { className?: string; compact?: boolean; decorative?: boolean }) {
  const { resolvedTheme } = useConsolePreferences();
  const suffix = resolvedTheme === "dark" ? "-dark" : "";
  return <span className={cn("inline-flex h-7 shrink-0 items-center gap-2", compact ? "w-7 justify-center" : "w-44", className)}>
    <img className="block h-full w-auto shrink-0 object-contain" src={`/logo-mark${suffix}.svg`} alt="" />
    {!compact && <img className="block min-w-0 flex-1 object-contain" src={`/logo-wordmark${suffix}.svg`} alt="" />}
    {!decorative && <span className="sr-only">SkyMythos.ai</span>}
  </span>;
}
