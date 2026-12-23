import { Check, X } from "lucide-react";
import { QuestionField, type QuestionFieldDefinition } from "./agent-user-question-field";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

type Props = {
  questionId: string;
  primary: [string, QuestionFieldDefinition][];
  supplement: [string, QuestionFieldDefinition][];
  answers: Record<string, unknown>;
  disabled: boolean;
  compact: boolean;
  errors: Record<string, string | undefined>;
  declineLabel?: string;
  onChange: (name: string, value: unknown) => void;
  onAction: (action: "accept" | "decline" | "cancel") => void;
};

/** 兼容既有问题与 A2UI 降级路径；共享同一份答案草稿和提交处理。 */
export function QuestionInputFields({ questionId, primary, supplement, answers, disabled, compact, errors, declineLabel, onChange, onAction }: Props) {
  const { t } = useI18n();
  const field = ([name, definition]: [string, QuestionFieldDefinition], extra: { supplement?: boolean; compact?: boolean }) => (
    <QuestionField key={name} questionId={questionId} name={name} field={definition} value={answers[name]}
      disabled={disabled} error={errors[name]} onChange={value => onChange(name, value)} {...extra} />
  );
  return <>
    <div className={compact ? "grid gap-2" : "grid gap-4"}>
      {primary.map(entry => field(entry, { compact: compact && !entry[1].description }))}
    </div>
    <div className="flex min-w-0 flex-wrap items-start justify-between gap-1">
      {supplement.map(entry => field(entry, { supplement: true }))}
      <div className="ml-auto flex flex-wrap justify-end gap-1">
        <Button type="button" variant="ghost" size="sm" disabled={disabled} onClick={() => onAction("cancel")}>
          <X size={14} />{t("chat.agentUserQuestionCard.cancel")}
        </Button>
        <Button type="button" variant="ghost" size="sm" disabled={disabled} onClick={() => onAction("decline")}>
          {declineLabel ?? t("chat.agentUserQuestionCard.reject")}
        </Button>
        <Button type="button" size="sm" disabled={disabled} onClick={() => onAction("accept")}>
          <Check size={14} />{t("chat.agentUserQuestionCard.submitAnswer")}
        </Button>
      </div>
    </div>
  </>;
}
