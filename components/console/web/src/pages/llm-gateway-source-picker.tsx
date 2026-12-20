import { Server } from "lucide-react";
import type { ReactNode } from "react";
import openRouterLight from "../assets/gateway-openrouter-light.svg";
import openRouterDark from "../assets/gateway-openrouter-dark.svg";
import llmGatewayLight from "../assets/gateway-llmgateway-light.svg";
import llmGatewayDark from "../assets/gateway-llmgateway-dark.svg";
import newAPILogo from "../assets/gateway-new-api.png";
import oneAPILogo from "../assets/gateway-one-api.png";
import { ApiGoLogo } from "../components/apigo-logo";
import { BuiltinMaaSLogo } from "../components/builtin-maas-logo";
import { useConsolePreferences } from "../components/console-preferences";
import { RadioGroup, RadioGroupChoice } from "../components/ui/radio-group";
import { useI18n } from "../components/use-i18n";
import type { GatewayCatalogType } from "../lib/types";
import { cn } from "../lib/utils";

export type ExternalGatewaySource = Exclude<GatewayCatalogType, "auto">;
export type GatewaySource = ExternalGatewaySource | "builtin";

export const gatewaySourceNames: Record<ExternalGatewaySource, string> = {
  apigo: "ApiGo",
  openrouter: "OpenRouter",
  llmgateway: "LLMGateway",
  "new-api": "New API",
  "one-api": "One API",
  custom: "Custom",
};

export const gatewayCatalogSources = Object.keys(gatewaySourceNames) as ExternalGatewaySource[];

/** 将旧目录类型映射到可见来源，持久化类型由页面原样保留。 */
export function gatewayCatalogChoice(catalogType: GatewayCatalogType | undefined): ExternalGatewaySource | undefined {
  return catalogType === "auto" ? "custom" : catalogType;
}

const markClass = "size-6 shrink-0 object-contain";

type GatewaySourcePickerProps<Kind extends GatewaySource> = {
  label: string;
  sources: readonly Kind[];
  value: Kind;
  onValueChange: (value: Kind) => void;
  customLabel: string;
  apigoLabel?: string;
  disabled?: boolean;
  className?: string;
};

export function GatewaySourcePicker<Kind extends GatewaySource>({
  label, sources, value, onValueChange, customLabel, apigoLabel = gatewaySourceNames.apigo, disabled, className,
}: GatewaySourcePickerProps<Kind>) {
  const { t } = useI18n();
  const { resolvedTheme } = useConsolePreferences();
  const isDark = resolvedTheme === "dark";
  const sourceMarks: Record<Exclude<GatewaySource, "apigo">, ReactNode> = {
    builtin: <BuiltinMaaSLogo alt="" />,
    openrouter: <img src={isDark ? openRouterDark : openRouterLight} alt="" className={markClass} />,
    llmgateway: <img src={isDark ? llmGatewayDark : llmGatewayLight} alt="" className={markClass} />,
    "new-api": <img src={newAPILogo} alt="" className={markClass} />,
    "one-api": <img src={oneAPILogo} alt="" className={cn(markClass, isDark && "invert")} />,
    custom: <Server aria-hidden="true" className="size-6 shrink-0 p-0.5" />,
  };
  return (
    <RadioGroup
      aria-label={label}
      orientation="horizontal"
      value={value}
      disabled={disabled}
      className={cn("flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1", className)}
      onValueChange={(next) => {
        const source = sources.find((candidate) => candidate === next);
        if (source !== undefined) onValueChange(source);
      }}
    >
      {sources.map((source: GatewaySource) => (
        <RadioGroupChoice
          key={source}
          value={source}
          aria-label={source === "apigo" ? apigoLabel : undefined}
          reserveIndicatorSpace
          className="shrink-0 gap-1.5 data-[state=checked]:font-normal"
        >
          <span className="flex items-center gap-2 whitespace-nowrap">
            {source === "apigo" ? <ApiGoLogo alt="" /> : <>
              {sourceMarks[source]}
              {source === "builtin" ? t("maas.builtin.title") : source === "custom" ? customLabel : gatewaySourceNames[source]}
            </>}
          </span>
        </RadioGroupChoice>
      ))}
    </RadioGroup>
  );
}
