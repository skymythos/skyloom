import { Plug, Sparkles } from "lucide-react";
import { forwardRef, useImperativeHandle, useLayoutEffect, useRef, useState, type KeyboardEventHandler, type CompositionEventHandler } from "react";
import { type Value, type TElement, type TText, type Point } from "platejs";
import { Plate, PlateContent, PlateElement, createPlatePlugin, usePlateEditor, type PlateElementProps } from "platejs/react";
import { parsePromptReferences, promptReferenceKey, type PromptCapabilityReference } from "../lib/prompt-capability-reference";
import { extractClipboardFiles } from "../lib/clipboard-files";
import { agentMentionKey, agentMentionToken } from "../lib/prompt-agent-mention";
import type { ChatAgentMention } from "./chat-prompt-input";

export interface PromptEditorHandle {
  focus: () => void;
  readonly value: string;
  readonly selectionStart: number;
  setSelectionRange: (start: number, end: number) => void;
}
type ReferenceNode = TElement & { type: "prompt-reference"; source: string; id: string; version: string; kind: "skill" | "mcp" | "agent"; label: string };
const isReference = (node: TElement | TText): node is ReferenceNode => node.type === "prompt-reference" && typeof node.source === "string" && typeof node.id === "string" && typeof node.version === "string" && (node.kind === "skill" || node.kind === "mcp" || node.kind === "agent");
const nodeText = (node: TElement | TText): string => isReference(node) ? node.source : "text" in node ? String(node.text) : node.children.map(nodeText).join("");
const documentReferenceKeys = (value: Value) => value.flatMap(block => block.children.filter(isReference).flatMap(node => node.kind === "agent" ? [] : [promptReferenceKey({ ...node, kind: node.kind })]));
const documentMentionKey = (value: Value) => value.flatMap(block => block.children.filter(isReference)).find(node => node.kind === "agent")?.id;
export const serializePromptDocument = (value: Value) => value.map(nodeText).join("\n");

export function promptDocument(text: string, references: PromptCapabilityReference[], mention?: ChatAgentMention): Value {
  const keys = new Set(references.map(promptReferenceKey));
  return text.split("\n").map(line => {
    const children: Array<TElement | TText> = []; let offset = 0;
    const tokens: Array<{ start: number; end: number; source: string; reference: Pick<ReferenceNode, "kind" | "id" | "version" | "label"> }> = parsePromptReferences(line).filter(token => keys.has(promptReferenceKey(token.reference)));
    const named = mention && agentMentionToken(line, mention);
    if (named && !tokens.some(token => named.start < token.end && named.end > token.start)) {
      tokens.push({ ...named, reference: { kind: "agent", id: agentMentionKey(mention), version: "", label: mention.displayName } });
    }
    for (const token of tokens.sort((a, b) => a.start - b.start)) {
      children.push({ text: line.slice(offset, token.start) }, { type: "prompt-reference", ...token.reference, source: token.source, children: [{ text: "" }] });
      offset = token.end;
    }
    children.push({ text: line.slice(offset) });
    return { type: "p", children };
  });
}

export function pointOffset(value: Value, point: Point | undefined) {
  if (!point || value.length === 0) return serializePromptDocument(value).length;
  const block = Math.min(Math.max(0, point.path[0] ?? 0), value.length - 1);
  const children = value[block]?.children ?? [];
  const child = Math.min(Math.max(0, point.path[1] ?? 0), children.length);
  const target = children[child];
  const clampedOffset = target ? Math.min(Math.max(0, point.offset), isReference(target) ? 0 : nodeText(target).length) : 0;
  return value.slice(0, block).reduce((n, node) => n + nodeText(node).length + 1, 0)
    + children.slice(0, child).reduce((n, node) => n + nodeText(node).length, 0) + clampedOffset;
}
export function offsetPoint(value: Value, offset: number): Point {
  let left = Math.max(0, offset);
  for (let b = 0; b < value.length; b++) {
    const children = value[b]?.children ?? [];
    for (let c = 0; c < children.length; c++) {
      const child = children[c];
      const length = nodeText(child).length;
      if (isReference(child) && left <= length) {
        if (c + 1 < children.length && !isReference(children[c + 1])) return { path: [b, c + 1], offset: 0 };
        if (c > 0 && !isReference(children[c - 1])) return { path: [b, c - 1], offset: nodeText(children[c - 1]).length };
        return { path: [b, c, 0], offset: 0 };
      }
      if (!isReference(child) && (left <= length || (b === value.length - 1 && c === children.length - 1))) {
        const textLen = "text" in child && typeof child.text === "string" ? child.text.length : length;
        return { path: [b, c], offset: Math.max(0, Math.min(left, textLen)) };
      }
      left -= length;
    }
    left -= 1;
  }
  return { path: [0, 0], offset: 0 };
}

function ReferenceElement(props: PlateElementProps) {
  const element = props.element;
  if (element.kind === "agent") return <PlateElement {...props} as="span"><span contentEditable={false} data-slot="prompt-mention" data-mention-key={String(element.id)} className="font-medium text-info" title={String(element.label)}>{String(element.source)}</span>{props.children}</PlateElement>;
  const Icon = element.kind === "mcp" ? Plug : Sparkles;
  return <PlateElement {...props} as="span">
    <span contentEditable={false} data-slot="prompt-capability" data-kind={String(element.kind)} data-reference-id={String(element.id)} className={`mx-0.5 inline-flex max-w-full items-baseline gap-1 align-baseline font-medium ${element.kind === "mcp" ? "text-success" : "text-warning"}`} title={`${String(element.kind)} · ${String(element.label)}`}><Icon aria-hidden="true" className="size-3.5 shrink-0 self-center" /><span className="break-words">{String(element.label)}</span></span>{props.children}
  </PlateElement>;
}
const ReferencePlugin = createPlatePlugin({ key: "prompt-reference", node: { isElement: true, isInline: true, isVoid: true, component: ReferenceElement } });



interface Props {
  id?: string;
  value: string; references: PromptCapabilityReference[]; pasteReferences?: PromptCapabilityReference[]; ariaLabel: string; placeholder?: string; disabled?: boolean;
  mention?: ChatAgentMention;
  controls?: string; activeDescendant?: string; describedBy?: string;
  onChange: (value: string, caret: number, referenceKeys: string[], mentionKey?: string) => void; onCaretChange: (caret: number) => void;
  onKeyDown: KeyboardEventHandler<HTMLDivElement>;
  onCompositionStart: CompositionEventHandler<HTMLDivElement>; onCompositionEnd: CompositionEventHandler<HTMLDivElement>;
  onPasteFiles?: (files: File[]) => void;
}

const hasIntactSlateDOM = (node: HTMLDivElement | null) => !node || node.querySelector('[data-slate-node="element"]') !== null;

/** Plate 管理原子引用、选区和撤销；正文以可恢复的 Markdown 保存，并在外部破坏 contenteditable DOM 时安全重建。 */
export const ChatInlineEditor = forwardRef<PromptEditorHandle, Props>((props, ref) => {
  const [epoch, setEpoch] = useState(0);
  const innerRef = useRef<PromptEditorHandle>(null);
  const pendingFocusRef = useRef(false);
  const remountingRef = useRef(false);
  const remount = (restoreFocus: boolean) => {
    remountingRef.current = true;
    if (restoreFocus) pendingFocusRef.current = true;
    setEpoch((n) => n + 1);
  };
  useLayoutEffect(() => {
    remountingRef.current = false;
    if (pendingFocusRef.current) {
      pendingFocusRef.current = false;
      innerRef.current?.focus();
    }
  }, [epoch]);
  useImperativeHandle(ref, () => ({
    focus: () => {
      if (remountingRef.current || !innerRef.current) pendingFocusRef.current = true;
      else innerRef.current.focus();
    },
    get value() { return innerRef.current?.value ?? props.value; },
    get selectionStart() { return innerRef.current?.selectionStart ?? props.value.length; },
    setSelectionRange: (start, end) => innerRef.current?.setSelectionRange(start, end),
  }), [props.value]);
  return <div key={epoch}><ChatInlineEditorCore {...props} ref={innerRef} onCorruptDOM={remount} /></div>;
});
ChatInlineEditor.displayName = "ChatInlineEditor";

const ChatInlineEditorCore = forwardRef<PromptEditorHandle, Props & { onCorruptDOM: (restoreFocus: boolean) => void }>((props, ref) => {
  const root = useRef<HTMLDivElement>(null);
  const editor = usePlateEditor({ plugins: [ReferencePlugin], value: promptDocument(props.value, props.references, props.mention) });
  const latest = useRef(props); latest.current = props;
  const syncing = useRef(false);
  const alive = useRef(true);
  const syncedValueRef = useRef(serializePromptDocument(editor.children));
  const pendingPropSyncRef = useRef(false);
  if (props.value !== syncedValueRef.current) {
    pendingPropSyncRef.current = true;
  }
  useLayoutEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const failOverToRemount = (restoreFocus: boolean) => {
    if (!alive.current) return;
    alive.current = false;
    syncing.current = true;
    latest.current.onCorruptDOM(restoreFocus);
  };
  const identity = props.references.map(promptReferenceKey).join("\0");
  const selectSafe = (target: Parameters<typeof editor.tf.select>[0]) => {
    try {
      if (target && typeof target === "object") {
        const candidate = target as { anchor?: Point; focus?: Point; path?: Point["path"] };
        if (candidate.anchor && candidate.focus) {
          if (!editor.api.hasPath(candidate.anchor.path) || !editor.api.hasPath(candidate.focus.path)) return;
        } else if (candidate.path) {
          if (!editor.api.hasPath(candidate.path)) return;
        }
      }
      editor.tf.select(target);
    } catch {
      // 菜单浮层切换焦点或空节点重建时忽略瞬态失效选区，避免抛出 Slate DOMException。
    }
  };
  const syncDOMSelection = () => {
    // 原生预编辑文本尚未进入 Slate；compositionend 的内部提交会维护最终选区。
    if (editor.api.isComposing()) return;
    try {
      const selection = window.getSelection();
      if (!selection?.anchorNode || !selection.focusNode || !root.current?.contains(selection.anchorNode) || !root.current.contains(selection.focusNode)) return;
      const range = editor.api.toSlateRange(selection, { exactMatch: false, suppressThrow: true });
      if (range && JSON.stringify(range) !== JSON.stringify(editor.selection)) selectSafe(range);
    } catch {
      // DOM 选区与 Slate 树短暂不同步时不中断输入与下拉交互。
    }
  };
  useLayoutEffect(() => {
    if (!alive.current) return;
    const restoreFocus = typeof document !== "undefined" && Boolean(root.current?.contains(document.activeElement));
    if (!hasIntactSlateDOM(root.current)) {
      failOverToRemount(restoreFocus);
      return;
    }
    const expected = promptDocument(props.value, props.references, props.mention);
    if (serializePromptDocument(editor.children) === props.value && documentMentionKey(editor.children) === documentMentionKey(expected) && JSON.stringify(documentReferenceKeys(editor.children)) === JSON.stringify(documentReferenceKeys(expected))) {
      syncedValueRef.current = props.value;
      pendingPropSyncRef.current = false;
      return;
    }
    const prevText = serializePromptDocument(editor.children);
    const offset = pointOffset(editor.children, editor.selection?.focus);
    const addedMentionPrefix = documentMentionKey(editor.children) !== documentMentionKey(expected) && documentMentionKey(expected)
      ? Math.max(0, props.value.length - prevText.length)
      : 0;
    const hadSelection = Boolean(editor.selection);
    syncing.current = true;
    try {
      try { editor.tf.deselect(); } catch {}
      editor.tf.withNewBatch(() => editor.tf.setValue(expected));
      if (hadSelection || restoreFocus) {
        selectSafe(offsetPoint(editor.children, Math.min(offset + addedMentionPrefix, props.value.length)));
      }
      syncedValueRef.current = serializePromptDocument(editor.children);
      pendingPropSyncRef.current = false;
    } catch {
      failOverToRemount(restoreFocus);
      return;
    }
    syncing.current = false;
  }, [editor, props.value, props.references, props.mention, identity]);
  useImperativeHandle(ref, () => ({
    focus: () => {
      if (!editor.selection || !editor.api.hasPath(editor.selection.anchor.path) || !editor.api.hasPath(editor.selection.focus.path)) {
        selectSafe(offsetPoint(editor.children, latest.current.value.length));
      }
      root.current?.focus();
      try { editor.tf.focus(); } catch {}
    },
    get value() { return serializePromptDocument(editor.children); },
    get selectionStart() { syncDOMSelection(); return pointOffset(editor.children, editor.selection?.focus); },
    setSelectionRange: (start, end) => selectSafe({ anchor: offsetPoint(editor.children, start), focus: offsetPoint(editor.children, end) }),
  }), [editor]);
  // Slate 内联 opacity=0.333 会再次淡化语义提示色；仅覆盖提示透明度，定位和选区仍由编辑器管理。
  return <Plate editor={editor} readOnly={props.disabled}
    onSelectionChange={({ selection }) => { if (alive.current && !syncing.current && !pendingPropSyncRef.current && selection) latest.current.onCaretChange(pointOffset(editor.children, selection.focus)); }}
    onValueChange={({ value }) => {
      const serialized = serializePromptDocument(value);
      if (
        alive.current &&
        !syncing.current &&
        !pendingPropSyncRef.current &&
        serialized !== syncedValueRef.current &&
        serialized !== latest.current.value &&
        serialized === serializePromptDocument(editor.children)
      ) {
        syncedValueRef.current = serialized;
        latest.current.onChange(serialized, pointOffset(value, editor.selection?.focus), documentReferenceKeys(value), documentMentionKey(value));
      }
    }}>
    <PlateContent data-interaction-draft ref={root} id={props.id} role="textbox" aria-multiline="true" aria-label={props.ariaLabel} aria-disabled={props.disabled} aria-controls={props.controls} aria-describedby={props.describedBy} aria-activedescendant={props.activeDescendant}
      placeholder={props.placeholder} className="block max-h-40 min-h-12 w-full min-w-0 overflow-y-auto whitespace-pre-wrap break-words bg-transparent px-1 text-chat leading-6 text-foreground outline-none [&_[data-slate-placeholder]]:text-muted-foreground [&_[data-slate-placeholder]]:opacity-100!"
      onInput={() => {
        if (alive.current && !syncing.current && !hasIntactSlateDOM(root.current)) {
          failOverToRemount(typeof document !== "undefined" && Boolean(root.current?.contains(document.activeElement)));
        }
      }}
      onFocus={() => { if (!editor.selection) selectSafe(offsetPoint(editor.children, props.value.length)); }}
      onKeyUp={event => { if (/^(Arrow|Home|End)/.test(event.key) || ((event.metaKey || event.ctrlKey) && event.key === "a")) syncDOMSelection(); }} onPointerUp={syncDOMSelection} onBlur={syncDOMSelection}
      onKeyDown={event => {
        if (!event.nativeEvent.isComposing && (event.key === "Backspace" || event.key === "Delete") && editor.api.isExpanded()) {
          event.preventDefault();
          editor.tf.withNewBatch(() => editor.tf.deleteFragment());
          return true;
        }
        props.onKeyDown(event);
      }} onCompositionStart={props.onCompositionStart} onCompositionEnd={props.onCompositionEnd}
      onPaste={event => {
        const files = extractClipboardFiles(event.clipboardData);
        if (files.length > 0 && props.onPasteFiles) {
          event.preventDefault();
          props.onPasteFiles(files);
          const text = event.clipboardData.getData("text/plain");
          if (text) editor.tf.withNewBatch(() => editor.tf.insertFragment(promptDocument(text, props.pasteReferences ?? props.references, props.mention)));
          return true;
        }
        event.preventDefault();
        editor.tf.withNewBatch(() => editor.tf.insertFragment(promptDocument(event.clipboardData.getData("text/plain"), props.pasteReferences ?? props.references, props.mention)));
        return true;
      }}
      onCopy={event => { if (!editor.selection) return; event.preventDefault(); event.clipboardData.setData("text/plain", serializePromptDocument(editor.api.fragment())); return true; }}
      onCut={event => { if (!editor.selection) return; event.preventDefault(); event.clipboardData.setData("text/plain", serializePromptDocument(editor.api.fragment())); editor.tf.withNewBatch(() => editor.tf.deleteFragment()); return true; }} />
  </Plate>;
});
ChatInlineEditorCore.displayName = "ChatInlineEditorCore";
