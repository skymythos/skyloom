import { fallbackTranslator, type Translator } from "../lib/i18n";
import { copyTextOrThrow } from "../lib/clipboard";
import type * as Monaco from "monaco-editor";

export interface CodeSelection { text: string; startLine: number; endLine: number }
export interface SessionEditorActions {
 referencePath: string;
 onSave: () => void;
 onAsk?: (selection?: CodeSelection) => void;
 onError: (message: string) => void;
}

export function readCodeSelection(instance: Monaco.editor.IStandaloneCodeEditor): CodeSelection | undefined {
 const range = instance.getSelection();
 const model = instance.getModel();
 if (!range || !model || range.isEmpty()) return undefined;
 return {
  text: model.getValueInRange(range),
  startLine: range.startLineNumber,
  endLine: range.endColumn === 1 && range.endLineNumber > range.startLineNumber ? range.endLineNumber - 1 : range.endLineNumber,
 };
}

/** 使用 Monaco 的菜单、键盘与焦点机制，动作读取当前文档和选区。 */
export function registerSessionEditorActions(instance: Monaco.editor.IStandaloneCodeEditor, latest: () => SessionEditorActions, saveKeybinding: number, t: Translator = fallbackTranslator): Monaco.IDisposable {
 const copy = async (value: string) => {
  try { await copyTextOrThrow(value); }
  catch { latest().onError(t("chat.sessionEditorActions.copyingFailedPleaseCheckYourBrowserS")); }
 };
 const actions = [
  instance.addAction({ id: "session.save", label: t("chat.sessionEditorActions.saveFile"), keybindings: [saveKeybinding], contextMenuGroupId: "3_session", contextMenuOrder: 1, precondition: "!editorReadonly", run: () => latest().onSave() }),
  instance.addAction({ id: "session.copyPath", label: t("chat.sessionEditorActions.copyFilePath"), contextMenuGroupId: "2_session", contextMenuOrder: 2, run: () => copy(latest().referencePath) }),
  instance.addAction({ id: "session.copy", label: t("chat.sessionEditorActions.copy"), precondition: "editorHasSelection", contextMenuGroupId: "2_session", contextMenuOrder: 1, run: () => { const selected = readCodeSelection(instance); if (selected) return copy(selected.text); } }),
 ];
 if (latest().onAsk) actions.push(instance.addAction({ id: "session.referenceFile", label: t("chat.sessionEditorActions.referenceFile"), contextMenuGroupId: "1_session", contextMenuOrder: 2, run: () => latest().onAsk?.() }));
 let selectionAction: Monaco.IDisposable | undefined;
 let selectionLabel = "";
 const updateSelection = () => {
  const selected = readCodeSelection(instance);
  const label = selected && latest().onAsk ? t("chat.sessionEditorActions.referenceSelection", { value1: String(selected.startLine), value2: String(selected.endLine) }) : "";
  if (label === selectionLabel) return;
  selectionAction?.dispose(); selectionAction = undefined; selectionLabel = label;
  if (label) selectionAction = instance.addAction({ id: "session.referenceSelection", label, precondition: "editorHasSelection", contextMenuGroupId: "1_session", contextMenuOrder: 1, run: () => { const current = readCodeSelection(instance); if (current) latest().onAsk?.(current); } });
 };
 actions.push(instance.onDidChangeCursorSelection(updateSelection));
 updateSelection();
 return { dispose: () => { selectionAction?.dispose(); actions.forEach((action) => action.dispose()); } };
}
