import { forwardRef, useCallback, useId, useLayoutEffect, useRef, useState, type ReactNode, type TextareaHTMLAttributes } from "react";
import { Maximize2 } from "lucide-react";
import { cn } from "../../lib/utils";
import { useI18n } from "../use-i18n";
import { Button } from "./button";
import { Textarea } from "./textarea";
import { Dialog } from "./dialog";
import { useModalOverlay } from "./overlay-layer-context";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "./tooltip";

type Props = Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "value" | "defaultValue"> & { value: string; actions?: ReactNode; label?: string };

/** 两个视图直接编辑所属表单的同一份草稿，关闭弹窗不产生第二次提交。 */
export const PromptEditor = forwardRef<HTMLTextAreaElement, Props>(function PromptEditor({ actions, className, id, rows = 8, label = "Prompt", ...props }, ref) {
  const { t } = useI18n();
  const generatedId = useId();
  const inputId = id ?? generatedId;
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const inlineRef = useRef<HTMLTextAreaElement>(null);
  const containerRef = useRef<HTMLDivElement>(null);
  const selection = useRef({ start: 0, end: 0 });
  const [expanded, setExpanded] = useState(false);
  const [inheritedDisabled, setInheritedDisabled] = useState(false);
  const parentModal = useModalOverlay();
  useLayoutEffect(() => { setInheritedDisabled(Boolean(containerRef.current?.closest("fieldset:disabled"))); });
  const setInput = useCallback((node: HTMLTextAreaElement | null) => {
    if (!node) return;
    inputRef.current = node;
    const assign = (value: HTMLTextAreaElement | null) => { if (typeof ref === "function") ref(value); else if (ref) ref.current = value; };
    assign(node);
    return () => { if (inputRef.current === node) { inputRef.current = null; assign(null); } };
  }, [ref]);
  const setInline = useCallback((node: HTMLTextAreaElement | null) => {
    inlineRef.current = node;
    if (!expanded) return setInput(node);
  }, [expanded, setInput]);
  const open = () => {
    selection.current = { start: inlineRef.current?.selectionStart ?? 0, end: inlineRef.current?.selectionEnd ?? 0 };
    setExpanded(true);
  };
  return <div ref={containerRef} className="grid min-w-0 gap-1" data-slot="prompt-editor">
    <div className="flex flex-wrap items-center justify-end gap-2">
      <TooltipProvider><Tooltip><TooltipTrigger asChild>
        <Button type="button" variant="ghost" size="xs" disabled={props.disabled} aria-label={t("authoring.expandPrompt")} aria-haspopup="dialog" aria-expanded={expanded} onClick={open}>
          <Maximize2 className="size-3" aria-hidden="true" />
        </Button>
      </TooltipTrigger><TooltipContent>{t("authoring.expandPrompt")}</TooltipContent></Tooltip></TooltipProvider>
      {!expanded && actions}
    </div>
    <Textarea {...props} id={inputId} ref={setInline} rows={rows} className={cn("h-auto min-h-44 max-h-96 resize-y field-sizing-content leading-relaxed", className)} />
    <Dialog open={expanded} title={t("authoring.editField", { field: label })} layer={parentModal ? "nested" : "default"} onClose={() => setExpanded(false)}
      className="h-[min(52rem,calc(100dvh-3rem))] w-[min(72rem,calc(100vw-3rem))]" bodyClassName="flex min-h-0 flex-col gap-2 overflow-hidden">
      <fieldset disabled={props.disabled || inheritedDisabled} className="flex min-h-0 flex-1 flex-col gap-2">
        {actions && <div className="flex shrink-0 flex-wrap items-center justify-end gap-2">{actions}</div>}
        <Textarea {...props} id={`${inputId}-expanded`} ref={setInput} aria-label={props["aria-label"] ?? label}
          onFocus={event => { event.currentTarget.setSelectionRange(selection.current.start, selection.current.end); props.onFocus?.(event); }}
          onSelect={event => { selection.current = { start: event.currentTarget.selectionStart, end: event.currentTarget.selectionEnd }; props.onSelect?.(event); }}
          className="h-full min-h-0 flex-1 resize-none field-sizing-fixed leading-relaxed" />
      </fieldset>
    </Dialog>
  </div>;
});
