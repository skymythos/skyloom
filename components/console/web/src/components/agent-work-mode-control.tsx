import { useI18n } from "./use-i18n";
import { fallbackTranslator, type Translator } from "../lib/i18n";
import { ChevronDown, ListChecks } from "lucide-react";
import type { AgentWorkMode } from "../lib/types";
import { Button } from "./ui/button";
import { SelectionPopover, SelectionPopoverContent, PopoverTrigger } from "./ui/popover";
import { RadioGroup, RadioGroupItem } from "./ui/radio-group";

const modes = (t: Translator = fallbackTranslator): Array<{ id: AgentWorkMode; label: string; description: string }> => ([
  { id: "default", label: t("chat.agentWorkModeControl.defaultMode"), description: t("chat.agentWorkModeControl.processThisTurnOfRequestsAccordingTo") },
  { id: "plan", label: t("chat.agentWorkModeControl.plan"), description: t("chat.agentWorkModeControl.analyzeAndFormulateAPlanFirstThen") },
]);

// 工作模式由运行时目录广告；它与平台操作授权独立，并在提交时随 Turn 冻结。
export function AgentWorkModeSelector({ value, planningSupported, disabled, onValueChange }: {
  value: AgentWorkMode;
  planningSupported: boolean;
  disabled?: boolean;
  onValueChange: (mode: AgentWorkMode) => void;
}) {
  const { t } = useI18n();
  if (!planningSupported) return null;
  const current = modes(t).find((mode) => mode.id === value) ?? modes(t)[0];
  return <SelectionPopover>
    <PopoverTrigger asChild>
      <Button type="button" variant="ghost" size="sm" className="h-8 min-h-8 max-w-32 gap-1.5 px-2 text-2xs text-muted-foreground" disabled={disabled} aria-label={t("chat.agentWorkModeControl.nativeWorkingMode", { value1: current.label })}>
        <ListChecks size={13} />
        <span className="truncate">{current.label}</span>
        <ChevronDown size={12} />
      </Button>
    </PopoverTrigger>
    <SelectionPopoverContent align="start" side="top" className="w-[min(22rem,calc(100vw-1.5rem))] p-2">
      <div className="px-2 pt-1 pb-2">
        <strong className="text-xs font-semibold">{t("chat.agentWorkModeControl.agentWorkMode")}</strong>
        <p className="mt-1 text-2xs leading-4 text-muted-foreground">{t("chat.agentWorkModeControl.planModeAndToolApprovalAreConfigured")}</p>
      </div>
      <RadioGroup disabled={disabled} value={value} onValueChange={(next) => { if (!disabled) onValueChange(next as AgentWorkMode); }} className="gap-1" aria-label={t("chat.agentWorkModeControl.nativeAgentWorkingMode")}>
        {modes(t).map((mode) => <label key={mode.id} className="flex cursor-pointer items-start gap-2.5 rounded-lg px-2 py-2 hover:bg-surface-subtle">
          <RadioGroupItem className="mt-0.5" value={mode.id} />
          <span><strong className="block text-xs font-medium">{mode.label}</strong><small className="mt-0.5 block text-2xs leading-4 text-muted-foreground">{mode.description}</small></span>
        </label>)}
      </RadioGroup>
    </SelectionPopoverContent>
  </SelectionPopover>;
}
