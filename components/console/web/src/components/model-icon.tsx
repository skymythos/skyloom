import { Cpu } from "lucide-react";
import { modelIconShapes } from "../assets/model-icons";
import { resolveModelIconBrand } from "../lib/model-brand";
import { cn } from "../lib/utils";

// 与可见模型名称一起使用；图标是装饰，避免读屏重复朗读品牌。
export function ModelIcon({ modelId, iconBrand, className }: { modelId?: string; iconBrand?: string; className?: string }) {
  const brand = resolveModelIconBrand(modelId, iconBrand);
  const iconClass = cn("size-3.5 shrink-0", className);
  if (!brand) return <Cpu aria-hidden="true" focusable="false" data-slot="model-icon" data-brand="generic" className={iconClass} />;
  return <svg aria-hidden="true" focusable="false" data-slot="model-icon" data-brand={brand} className={iconClass} viewBox="0 0 24 24" fill="currentColor" fillRule="evenodd">
    {modelIconShapes[brand]}
  </svg>;
}
