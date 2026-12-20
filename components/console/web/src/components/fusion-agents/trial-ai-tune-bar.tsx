import { useState, type RefObject } from "react";
import { Sparkles } from "lucide-react";
import { useAssistantAuthoring } from "../assistant-authoring-context";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { Input } from "../ui/input";

interface Props {
  taskLabel: string;
  currentTask: string;
  inputs: Record<string, unknown>;
  output: string;
  runStatus: string;
  expanded: boolean;
  onExpandedChange: (next: boolean) => void;
  disabled: boolean;
  containerRef?: RefObject<HTMLDivElement | null>;
  onApplyTask: (nextTask: string) => void;
}

/** 试运行结果下方的 AI 调优引导条：默认折叠为单行提示，展开后结合本次输入与输出把改写意图交给 Platform Assistant。 */
export function TrialAiTuneBar({
  taskLabel,
  currentTask,
  inputs,
  output,
  runStatus,
  expanded,
  onExpandedChange,
  disabled,
  containerRef,
  onApplyTask,
}: Props) {
  const { t } = useI18n();
  const authoring = useAssistantAuthoring();
  const [feedback, setFeedback] = useState("");

  if (!authoring) return null;

  const sendToAssistant = (intentText: string) => {
    const container = containerRef?.current?.closest<HTMLElement>('[role="dialog"]') ?? undefined;
    authoring.start({
      label: taskLabel,
      purpose: "instructions",
      value: currentTask,
      container,
      trialContext: {
        inputs,
        output,
        status: runStatus,
        ...(intentText.trim() ? { feedback: intentText.trim() } : {}),
      },
      apply: (candidate) => {
        onApplyTask(candidate);
        onExpandedChange(false);
        setFeedback("");
        return "applied";
      },
    });
  };

  if (!expanded) {
    return (
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-dashed border-border bg-surface-subtle px-3 py-2">
        <span className="text-xs text-muted-foreground">{t("automation.trial.aiCollapsedHint")}</span>
        <Button
          type="button"
          variant="outline"
          size="xs"
          disabled={disabled}
          onClick={() => onExpandedChange(true)}
        >
          <Sparkles className="size-3" aria-hidden="true" />
          {t("automation.trial.aiExpandAction")}
        </Button>
      </div>
    );
  }

  const quickIntents = [t("automation.trial.aiQuickTable"), t("automation.trial.aiQuickConcise")];

  return (
    <div className="grid gap-2.5 rounded-2xl border border-border bg-surface-card p-3" data-slot="trial-ai-tune-panel">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs font-semibold text-foreground">{t("automation.trial.aiTitle")}</span>
        <Button type="button" variant="ghost" size="xs" onClick={() => onExpandedChange(false)}>
          {t("automation.trial.collapse")}
        </Button>
      </div>
      <div className="flex flex-wrap gap-1.5">
        {quickIntents.map((intent) => (
          <Button
            key={intent}
            type="button"
            variant="outline"
            size="xs"
            disabled={disabled}
            onClick={() => {
              setFeedback(intent);
              sendToAssistant(intent);
            }}
          >
            {intent}
          </Button>
        ))}
      </div>
      <div className="flex items-center gap-2">
        <Input
          aria-label={t("automation.trial.aiInputLabel")}
          placeholder={t("automation.trial.aiInputPlaceholder")}
          value={feedback}
          disabled={disabled}
          onChange={(event) => setFeedback(event.target.value)}
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={disabled}
          onClick={() => sendToAssistant(feedback)}
        >
          <Sparkles className="size-3.5" aria-hidden="true" />
          {t("automation.trial.aiSendToAssistant")}
        </Button>
      </div>
    </div>
  );
}
