import {
  type ChangeEvent,
  type ClipboardEvent,
  type CompositionEvent,
  type DragEvent,
  type KeyboardEvent,
  useEffect,
  useId,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import type { PromptEditorHandle } from "../../components/chat-inline-editor";
import { extractClipboardFiles } from "../../lib/clipboard-files";
import { agentMentionKey, agentMentionToken, formatAgentMention } from "../../lib/prompt-agent-mention";
import { formatPromptReference, parsePromptReferences, promptReferenceKey, type PromptCapabilityReference } from "../../lib/prompt-capability-reference";
import {
  type ChatAgentMention,
  type ChatPromptInputProps,
  type MentionCandidate,
  type SlashCandidate,
} from "./types";
import { nextCandidateId, useChatPromptCandidates } from "./use-chat-prompt-candidates";

type SelectableCandidate = Exclude<SlashCandidate, { kind: "clean" }>;

/**
 * Coordinates editor refs, keyboard shortcuts, inline reference sync, and file drops for ChatPromptInput.
 */
export function useChatPromptController(props: ChatPromptInputProps) {
  const {
    value,
    onChange,
    onSubmit,
    skills,
    skillsDisabled = false,
    capabilityCandidates = [],
    onCatalogOpenChange,
    loading,
    failed,
    skillReferences,
    onAddSkill,
    disabled = false,
    inputRef,
    inlineReferences,
    onRemoveInlineReferences,
    onRestoreInlineReferences,
    prediction,
    onDismissPrediction,
    canClean,
    catalogSelection = true,
    openSkillPicker,
    agents = [],
    mention,
    onSelectMention,
    onRemoveMention,
    onUploadFiles,
  } = props;

  const [draggingFiles, setDraggingFiles] = useState(false);
  const richRef = useRef<PromptEditorHandle>(null);
  const anchorRef = useRef<HTMLElement | null>(null);
  const pickerAnchorRef = useMemo(
    () => ({
      get current() {
        return anchorRef.current?.closest<HTMLElement>('[data-slot="conversation-composer"]') ?? anchorRef.current;
      },
    }),
    [],
  );
  const knownInline = useRef(new Map<string, PromptCapabilityReference>());
  for (const reference of inlineReferences ?? []) knownInline.current.set(promptReferenceKey(reference), reference);
  const previousInline = useRef<PromptCapabilityReference[]>([]);
  const previousMention = useRef<ChatAgentMention | undefined>(undefined);
  const knownMentions = useRef(new Map<string, ChatAgentMention>());
  if (mention) knownMentions.current.set(agentMentionKey(mention), mention);

  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const composing = useRef(false);
  const lastCaret = useRef<number | undefined>(undefined);
  const restoringSelection = useRef(false);
  const latestDraft = useRef(value);
  latestDraft.current = value;
  const selectionPending = useRef(false);
  const pickerOutside = useRef(false);
  const externalSearchRef = useRef<HTMLInputElement | null>(null);
  const lastSkillPickerNonce = useRef(openSkillPicker);
  const primaryMenuRef = useRef<HTMLDivElement | null>(null);

  const popupId = useId();
  const predictionDescriptionId = useId();
  const [isComposing, setIsComposing] = useState(false);
  const [caret, setCaret] = useState(value.length);

  const c = useChatPromptCandidates({
    value,
    caret,
    isComposing,
    composingCurrent: composing.current,
    catalogSelection,
    disabled,
    canClean,
    loading,
    failed,
    skills,
    skillsDisabled,
    skillReferences,
    capabilityCandidates,
    agents,
    mention,
    hasSelectMention: Boolean(onSelectMention),
    hasCatalogOpenChange: Boolean(onCatalogOpenChange),
    prediction,
    onCatalogOpenChange,
    popupId,
  });

  useImperativeHandle(
    inputRef,
    () => ({
      focus: () => {
        if (richRef.current) richRef.current.focus();
        else textareaRef.current?.focus();
      },
      get value() {
        return latestDraft.current;
      },
    }),
    [],
  );

  useEffect(() => {
    if (!catalogSelection) {
      lastSkillPickerNonce.current = openSkillPicker;
      c.setSkillPickerOpen(false);
      return;
    }
    if (openSkillPicker === undefined || openSkillPicker === lastSkillPickerNonce.current) return;
    lastSkillPickerNonce.current = openSkillPicker;
    if (disabled) return;
    pickerOutside.current = false;
    c.setDismissed(true);
    c.setPickerCategory(null);
    c.setSkillQuery("");
    c.setActivePickerCandidateId("");
    c.setSkillPickerOpen(true);
  }, [catalogSelection, disabled, openSkillPicker, c.setDismissed, c.setPickerCategory, c.setSkillQuery, c.setActivePickerCandidateId, c.setSkillPickerOpen]);

  useLayoutEffect(() => {
    if (!inlineReferences || selectionPending.current) return;
    const keys = new Set(inlineReferences.map(promptReferenceKey));
    const oldKeys = new Set(previousInline.current.map(promptReferenceKey));
    previousInline.current = inlineReferences;
    let next = value;
    for (const token of parsePromptReferences(value).reverse()) {
      const key = promptReferenceKey(token.reference);
      if (oldKeys.has(key) && !keys.has(key)) next = next.slice(0, token.start) + next.slice(token.end);
    }
    const present = new Set(parsePromptReferences(next).map((token) => promptReferenceKey(token.reference)));
    for (const reference of inlineReferences) {
      if (!present.has(promptReferenceKey(reference))) next += `${next && !/\s$/.test(next) ? " " : ""}${formatPromptReference(reference)}`;
    }
    if (next !== value) onChange(next);
  }, [inlineReferences, onChange, value]);

  useLayoutEffect(() => {
    const previous = previousMention.current;
    previousMention.current = mention;
    if ((previous && agentMentionKey(previous)) === (mention && agentMentionKey(mention))) return;
    let next = value;
    const oldToken = previous && agentMentionToken(next, previous);
    if (oldToken) {
      const before = next.slice(0, oldToken.start);
      const after = next.slice(oldToken.end);
      next = before === "" ? after.replace(/^\s+/, "") : before + after;
    }
    if (mention && !agentMentionToken(next, mention)) next = `${formatAgentMention(mention)} ${next}`;
    if (next !== value) onChange(next);
  }, [mention, onChange, value]);

  const setTextareaRef = (node: HTMLTextAreaElement | null) => {
    textareaRef.current = node;
    if (!inlineReferences) anchorRef.current = node;
  };
  const syncCaretValue = (nextCaret: number) => {
    if (restoringSelection.current) {
      restoringSelection.current = false;
      lastCaret.current = nextCaret;
      setCaret(nextCaret);
      return;
    }
    if (nextCaret === lastCaret.current) return;
    lastCaret.current = nextCaret;
    setCaret(nextCaret);
    c.setActiveCandidateId("");
    c.setDismissed(false);
  };
  const syncCaret = (target: HTMLTextAreaElement) => syncCaretValue(target.selectionStart ?? target.value.length);
  const focusTextarea = (position?: number) =>
    window.requestAnimationFrame(() => {
      const target = richRef.current ?? textareaRef.current;
      target?.focus();
      if (position !== undefined) {
        restoringSelection.current = true;
        target?.setSelectionRange(position, position);
      }
    });
  const restoreEditorFocus = () => {
    const target = richRef.current ?? textareaRef.current;
    target?.focus();
  };

  const selectCandidate = async (candidate: SlashCandidate) => {
    if (!c.context || (candidate.kind !== "clean" && candidate.disabled)) return;
    if (candidate.kind === "mcp" || candidate.kind === "agent") {
      if (selectionPending.current) return;
      selectionPending.current = true;
      try {
        if (!(await candidate.onSelect(() => latestDraft.current === value)) || latestDraft.current !== value) return;
      } finally {
        selectionPending.current = false;
      }
    }
    const reference =
      candidate.kind === "skill"
        ? { kind: "skill" as const, id: candidate.reference.capabilityId, version: candidate.reference.releaseVersion, label: candidate.label }
        : candidate.kind === "mcp"
          ? candidate.reference
          : undefined;
    const replacement = candidate.kind === "clean" ? "/clean" : inlineReferences && reference ? formatPromptReference(reference) : "";
    const nextValue = `${value.slice(0, c.context.start)}${replacement}${value.slice(c.context.end)}`;
    if (candidate.kind === "skill") onAddSkill(candidate.reference);
    onChange(nextValue);
    setCaret(c.context.start + replacement.length);
    c.setActiveCandidateId("");
    c.setDismissed(true);
    focusTextarea(c.context.start + replacement.length);
  };

  const selectMention = (candidate: MentionCandidate) => {
    if (!c.mentionSearch || !onSelectMention || candidate.disabled) return;
    const replacement = `${formatAgentMention(candidate)} `;
    onChange(`${value.slice(0, c.mentionSearch.start)}${replacement}${value.slice(c.mentionSearch.end)}`);
    onSelectMention(candidate);
    const position = c.mentionSearch.start + replacement.length;
    setCaret(position);
    c.setActiveCandidateId("");
    c.setDismissed(true);
    focusTextarea(position);
  };

  const selectSkillFromPicker = async (candidate: SelectableCandidate) => {
    if (candidate.disabled || selectionPending.current) return;
    const original = value;
    const position = richRef.current?.selectionStart ?? lastCaret.current ?? caret;
    if (candidate.kind === "skill") onAddSkill(candidate.reference);
    else {
      selectionPending.current = true;
      try {
        if (!(await candidate.onSelect(() => latestDraft.current === original)) || latestDraft.current !== original) return;
      } finally {
        selectionPending.current = false;
      }
    }
    const reference =
      candidate.kind === "skill"
        ? { kind: "skill" as const, id: candidate.reference.capabilityId, version: candidate.reference.releaseVersion, label: candidate.label }
        : candidate.reference;
    const token = inlineReferences && reference ? formatPromptReference(reference) : "";
    if (token) onChange(`${value.slice(0, position)}${token}${value.slice(position)}`);
    pickerOutside.current = false;
    c.setSkillPickerOpen(false);
    c.setDismissed(true);
    focusTextarea(token ? position + token.length : undefined);
  };

  const onPickerKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.nativeEvent.isComposing || event.keyCode === 229) return;
    if ((event.key === "ArrowDown" || event.key === "ArrowUp") && c.enabledPickerCandidates.length) {
      event.preventDefault();
      c.setActivePickerCandidateId(nextCandidateId(c.enabledPickerCandidates, c.activePickerCandidate?.id, event.key === "ArrowDown" ? 1 : -1));
      return;
    }
    if (event.key === "ArrowLeft" && onCatalogOpenChange && c.pickerCategory && event.currentTarget.selectionStart === 0 && event.currentTarget.selectionEnd === 0) {
      event.preventDefault();
      primaryMenuRef.current?.querySelector<HTMLButtonElement>(`[data-picker-category="${c.pickerCategory}"]`)?.focus();
      return;
    }
    if (event.key === "Enter" && c.activePickerCandidate) {
      event.preventDefault();
      void selectSkillFromPicker(c.activePickerCandidate);
    }
  };

  const onPrimaryMenuKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const buttons = Array.from(primaryMenuRef.current?.querySelectorAll<HTMLButtonElement>("button:not(:disabled)") ?? []);
    if (!buttons.length) return;
    const current = document.activeElement as HTMLButtonElement | null;
    const currentIndex = current ? buttons.indexOf(current) : -1;
    if (event.key === "ArrowDown" || event.key === "ArrowUp") {
      event.preventDefault();
      const nextIndex = event.key === "ArrowDown" ? (currentIndex + 1) % buttons.length : (currentIndex - 1 + buttons.length) % buttons.length;
      const target = buttons[nextIndex];
      target?.focus();
      const category = target?.dataset.pickerCategory as "skill" | "mcp" | "agent" | undefined;
      if (category) {
        c.setPickerCategory(category);
        c.setSkillQuery("");
      }
      return;
    }
    if (event.key === "ArrowRight") {
      const category = current?.dataset.pickerCategory as "skill" | "mcp" | "agent" | undefined;
      if (category) {
        event.preventDefault();
        c.setPickerCategory(category);
        requestAnimationFrame(() => externalSearchRef.current?.focus());
      }
    }
  };

  const onValueChange = (event: ChangeEvent<HTMLTextAreaElement>) => {
    if (event.target.value) onDismissPrediction?.();
    onChange(event.target.value);
    if (mention && !agentMentionToken(event.target.value, mention)) onRemoveMention?.();
    const nextCaret = event.target.selectionStart ?? event.target.value.length;
    lastCaret.current = nextCaret;
    setCaret(nextCaret);
    c.setActiveCandidateId("");
    c.setDismissed(false);
  };

  const onCompositionStart = (_event: CompositionEvent<HTMLTextAreaElement | HTMLDivElement>) => {
    composing.current = true;
    setIsComposing(true);
    onDismissPrediction?.();
    c.setActiveCandidateId("");
  };
  const onCompositionEnd = (event: CompositionEvent<HTMLTextAreaElement>) => {
    composing.current = false;
    setIsComposing(false);
    syncCaret(event.currentTarget);
  };
  const onRichCompositionEnd = () => {
    composing.current = false;
    setIsComposing(false);
    syncCaretValue(richRef.current?.selectionStart ?? value.length);
  };

  const onRichChange = (next: string, position: number, referenceKeys: string[], mentionKey?: string) => {
    const restoredMention = mentionKey && knownMentions.current.get(mentionKey);
    if (mention && !mentionKey) onRemoveMention?.();
    else if (restoredMention && (!mention || agentMentionKey(mention) !== mentionKey)) onSelectMention?.(restoredMention);
    const currentKeys = new Set((inlineReferences ?? []).map(promptReferenceKey));
    const restored = referenceKeys.filter((key) => !currentKeys.has(key) && knownInline.current.has(key));
    if (restored.length) onRestoreInlineReferences?.(restored);
    const remaining = new Set(parsePromptReferences(next).map((token) => promptReferenceKey(token.reference)));
    const removed = parsePromptReferences(value).map((token) => promptReferenceKey(token.reference)).filter((key) => !remaining.has(key));
    if (removed.length) onRemoveInlineReferences?.(removed);
    if (next) onDismissPrediction?.();
    onChange(next);
    lastCaret.current = position;
    setCaret(position);
    c.setDismissed(false);
    c.setActiveCandidateId("");
  };

  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement | HTMLDivElement>) => {
    if (event.nativeEvent.isComposing || composing.current || event.keyCode === 229) return;
    if (c.visiblePrediction && event.key === "Tab" && !event.shiftKey && !event.ctrlKey && !event.metaKey && !event.altKey) {
      event.preventDefault();
      onChange(c.visiblePrediction);
      onDismissPrediction?.();
      focusTextarea(c.visiblePrediction.length);
      return;
    }
    if (c.visiblePrediction && event.key === "Escape") {
      event.preventDefault();
      onDismissPrediction?.();
      return;
    }
    const keyboardCandidates: Array<MentionCandidate | SlashCandidate> = c.mentionSearch ? c.enabledMentionCandidates : c.enabledCandidates;
    if (c.open && (event.key === "ArrowDown" || event.key === "ArrowUp") && keyboardCandidates.length) {
      event.preventDefault();
      c.setActiveCandidateId(nextCandidateId(keyboardCandidates, c.activeCandidateId, event.key === "ArrowDown" ? 1 : -1));
      return;
    }
    if (c.open && event.key === "Escape") {
      event.preventDefault();
      c.setDismissed(true);
      return;
    }
    if (event.key === "Enter" && !event.shiftKey) {
      if (c.open) {
        event.preventDefault();
        if (c.mentionSearch) {
          const candidate = c.enabledMentionCandidates.find((item) => item.id === c.activeCandidateId) ?? c.enabledMentionCandidates[0];
          if (candidate) selectMention(candidate);
        } else if (c.activeCandidate) {
          void selectCandidate(c.activeCandidate);
        }
        return;
      }
      event.preventDefault();
      onSubmit();
    }
  };

  const canDropFiles = Boolean(onUploadFiles && !disabled);
  const handleDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!canDropFiles || !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    if (!draggingFiles) setDraggingFiles(true);
  };
  const handleDragLeave = (event: DragEvent<HTMLDivElement>) => {
    if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setDraggingFiles(false);
  };
  const handleDrop = (event: DragEvent<HTMLDivElement>) => {
    if (!canDropFiles) return;
    const files = Array.from(event.dataTransfer.files ?? []);
    if (files.length === 0 && !event.dataTransfer.types.includes("Files")) return;
    event.preventDefault();
    setDraggingFiles(false);
    if (files.length > 0) onUploadFiles?.(files);
  };
  const handleTextareaPaste = (event: ClipboardEvent<HTMLTextAreaElement>) => {
    if (!onUploadFiles || disabled) return;
    const files = extractClipboardFiles(event.clipboardData);
    if (files.length > 0) {
      event.preventDefault();
      onUploadFiles(files);
    }
  };

  return {
    ...c, draggingFiles, richRef, anchorRef, pickerAnchorRef, knownInline, externalSearchRef, primaryMenuRef,
    pickerOutside, popupId, predictionDescriptionId, setTextareaRef, syncCaret, syncCaretValue,
    selectCandidate, selectMention, selectSkillFromPicker, onPickerKeyDown, onPrimaryMenuKeyDown,
    onValueChange, onCompositionStart, onCompositionEnd, onRichCompositionEnd, onRichChange, onKeyDown,
    handleDragOver, handleDragLeave, handleDrop, handleTextareaPaste, restoreEditorFocus,
  };
}
