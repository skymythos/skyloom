import { forwardRef, useCallback, useEffect, useRef, type ReactNode, type TextareaHTMLAttributes } from "react";
import { Sparkles } from "lucide-react";
import { useAssistantAuthoring, type AuthoringPurpose } from "./assistant-authoring-context";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";
import { Textarea } from "./ui/textarea";
import { PromptEditor } from "./ui/prompt-editor";

type Props = Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "value" | "defaultValue" | "onChange"> & {
  value: string;
  onValueChange: (value: string) => void;
  assistanceLabel: string;
  purpose: AuthoringPurpose;
  maxCharacters?: number;
  editorActions?: ReactNode;
};

/** 仅自然语言创作字段使用；保存、发布和业务校验仍由所属表单负责。 */
export const AssistantTextarea = forwardRef<HTMLTextAreaElement, Props>(function AssistantTextarea(
  { value, onValueChange, assistanceLabel, purpose, maxCharacters, editorActions, ...props }, ref,
) {
  const authoring = useAssistantAuthoring();
  const { t } = useI18n();
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const release = authoring?.release;
  const setInput = useCallback((node: HTMLTextAreaElement | null) => {
    if (inputRef.current && inputRef.current !== node) release?.(inputRef.current);
    inputRef.current = node;
    if (typeof ref === "function") ref(node); else if (ref) ref.current = node;
  }, [ref, release]);
  const latest = useRef({ value, onValueChange, disabled: props.disabled, readOnly: props.readOnly, maxLength: props.maxLength, maxCharacters });
  latest.current = { value, onValueChange, disabled: props.disabled, readOnly: props.readOnly, maxLength: props.maxLength, maxCharacters };
  const mounted = useRef(false);
  const token = useRef<symbol | undefined>(undefined);
  useEffect(() => {
    const field = inputRef.current;
    mounted.current = true;
    return () => { mounted.current = false; token.current = undefined; if (field) release?.(field); };
  }, [release]);
  const start = () => {
    const snapshot = value;
    const request = Symbol("field-authoring");
    token.current = request;
    authoring?.start({ label: assistanceLabel, purpose, value, maxLength: props.maxLength, maxCharacters,
      container: inputRef.current?.closest<HTMLElement>('[role="dialog"]') ?? undefined,
      returnFocus: inputRef.current ?? undefined, apply: (candidate) => {
      const current = latest.current;
      if (!mounted.current || token.current !== request || current.disabled || current.readOnly || inputRef.current?.matches(":disabled")) return "unavailable";
      if (current.value !== snapshot) return "conflict";
      if (current.maxLength !== undefined && current.maxLength >= 0 && candidate.length > current.maxLength) return "too_long";
      if (current.maxCharacters !== undefined && [...candidate].length > current.maxCharacters) return "too_long";
      current.onValueChange(candidate);
      inputRef.current?.focus();
      token.current = undefined;
      return "applied";
    } });
  };
  const actions = authoring && !props.readOnly && <Button type="button" variant="ghost" size="xs" disabled={props.disabled}
      aria-label={t(value.trim() ? "authoring.polishField" : "authoring.draftField", { field: assistanceLabel })} onClick={start}>
      <Sparkles className="size-3" aria-hidden="true" />{t(value.trim() ? "authoring.polish" : "authoring.draft")}
    </Button>;
  return <div className="grid min-w-0 gap-1" data-slot="assistant-textarea">
    {purpose === "instructions" ? <PromptEditor {...props} ref={setInput} label={assistanceLabel} value={value} onChange={event => onValueChange(event.target.value)} actions={<>{editorActions}{actions}</>} /> : <>
      <Textarea {...props} ref={setInput} value={value} onChange={event => onValueChange(event.target.value)} />
      {actions && <div className="flex justify-end">{actions}</div>}
    </>}
  </div>;
});
