import { AgentActionModeSelector } from "./agent-action-mode-control";
import { TaskComposerCapabilities, TaskComposerReferences } from "./task-composer-capabilities";
import { useQuery } from "@tanstack/react-query";
import { useRef, useState, useEffect } from "react";
import type { ChatAvailableModels, ModelRef, SessionMessageModel, TaskSnapshot } from "../lib/types";
import type { ComposerSelection, NativeConfiguration, QueueControl, SessionQueue } from "../lib/composer-types";
import { listChatModels, readTaskComposer } from "../lib/http-api";
import { isSessionComposerUnsupportedError, useTaskComposerDraft, useTaskComposerQueue, useTaskComposerSend } from "./task-composer-state";
import { NativeModelPicker, useNativeThinking } from "./native-model-picker";
import { chatModelKey } from "./chat-model-picker";
import { ChatContextIndicator, type ChatContextUsage } from "./chat-context-indicator";
import { ChatMessageQueue } from "./chat-message-queue";
import { ComposerSendControls } from "./composer-send-controls";
import { ConversationComposer, ConversationComposerToolbar } from "./ui/conversation-composer";
import { Button } from "./ui/button";
import { SelectControl } from "./ui/select";
import { Checkbox } from "./ui/checkbox";
import { Textarea } from "./ui/textarea";
import { useTaskWorkspaceReferences } from "../lib/task-workspace-references";
import { useI18n } from "./use-i18n";

export interface TaskChatComposerProps {
  workspaceId?: string; taskId?: string; workNodeId?: string; sessionId?: string; attempt: number;
  executionGeneration?: number; runtimeGeneration?: number;
  runtimeId?: string; runtimeName?: string; currentModel?: TaskSnapshot["model"];
  offeredModels: string[]; modelSwitchSupported: boolean; usage?: ChatContextUsage;
  canSend: boolean; running: boolean; sending: boolean; placeholder: string;
  onSend: (message: string, force: boolean, selection?: SessionMessageModel) => Promise<void>;
  onResume?: (message: string) => Promise<void> | void;
}

export function TaskChatComposer(props: TaskChatComposerProps) {
  const { t } = useI18n();
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const scope = JSON.stringify([props.workspaceId, props.taskId, props.workNodeId, props.sessionId, props.attempt, props.executionGeneration ?? 1, props.runtimeGeneration ?? 1]);
  const draft = useTaskComposerDraft(scope);
  const referenceTarget = props.workspaceId && props.taskId && props.workNodeId && props.sessionId ? {
    workspaceId: props.workspaceId, taskId: props.taskId, workNodeId: props.workNodeId, sessionId: props.sessionId,
    attempt: props.attempt, executionGeneration: props.executionGeneration ?? 1, runtimeGeneration: props.runtimeGeneration ?? 1,
  } : undefined;
  const workspaceReferences = useTaskWorkspaceReferences(referenceTarget);

  const state = useTaskComposerQueue(props, scope);
  const [selection, setSelection] = useState<{ scope: string; model: ModelRef }>();
  const model = selection?.scope === scope ? selection.model : props.currentModel?.gatewayId ? { gatewayId: props.currentModel.gatewayId, model: props.currentModel.profile } : undefined;
  const catalog = useQuery({ queryKey: ["task-composer-models", props.workspaceId, props.runtimeId], queryFn: () => listChatModels(props.workspaceId!, "agent_session", props.runtimeId), enabled: Boolean(props.workspaceId && props.runtimeId && model), retry: false });
  const compatible: ChatAvailableModels | undefined = catalog.data && { ...catalog.data, models: catalog.data.models.filter(item => item.modelRef.gatewayId === props.currentModel?.gatewayId && props.offeredModels.includes(item.modelId ?? "")) };
  const thinking = useNativeThinking({ workspaceId: props.workspaceId ?? "", conversationId: "", runtimeId: props.runtimeId, model, enabled: state.configured && (props.canSend || props.running), extraScope: scope, eager: true,
    reader: async () => {
      try {
        return await readTaskComposer({ ...state.target, kind: "configuration", gatewayId: model?.gatewayId, model: model?.model }) as NativeConfiguration;
      } catch (error) {
        if (isSessionComposerUnsupportedError(error)) {
          return { workModes: [{ id: "default", name: t("chat.composer.defaultMode") }], currentWorkMode: "default" };
        }
        throw error;
      }
    } });
  const [preferences, setPreferences] = useState<{ scope: string; value: ComposerSelection }>({ scope, value: {} });
  const options = preferences.scope === scope ? preferences.value : {};
  const updateOptions = (change: Partial<ComposerSelection>) => setPreferences({ scope, value: { ...options, ...change } });
  const delivery = useTaskComposerSend(props, state, draft, scope);
  const send = delivery.send;
  const queue = state.query;
  const editing = state.editor;
  const previousEditor = useRef<{scope:string;id?:string}>({scope});
  useEffect(() => {
    if (previousEditor.current.scope === scope && previousEditor.current.id && !editing) inputRef.current?.focus();
    previousEditor.current = {scope,id:editing?.id};
  },[scope,editing?.id]);
  const act = state.act;
  const control = state.control;
  const text = draft.text;
  const setText = draft.setText;
  const submit = () => delivery.submit(model, { actionMode: "smart_approval", workMode: "default", ...options, thinking: thinking.selected, workspaceReferences: workspaceReferences.references }, () => workspaceReferences.clearSent(workspaceReferences.references));
  const queueItems = queue.data?.items ?? [];
  const running = props.running && (!queue.data?.paused || queueItems.some(item=>item.status==="running"));
  const pending = queueItems.filter(item => item.status === "queued");
  const changeModel = (next: ModelRef) => setSelection({ scope, model: next });
  return <div className="min-w-0">
    {props.onResume && <div className="mb-2 flex justify-start"><Button type="button" variant="ghost" size="sm" disabled={send.isPending || props.sending} onClick={() => void props.onResume?.(text.trim())}>{t("chat.sessionTimeline.fusionResume")}</Button></div>}
    <ConversationComposer data-slot="session-composer" assistant={{ scope, value: text, onSend: submit, disabled: !props.canSend, isSendDisabled: send.isPending || props.sending }} shortcuts={t(props.running || pending.length ? "chat.composer.enterQueue" : "chat.composer.enterSend")}
      queue={<ChatMessageQueue items={pending.map(item => ({ id: item.id, text: item.text }))} disabled={control.isPending} saving={control.isPending}
        editing={editing ? { id: editing.id, text: editing.text, onChange: state.setEditorText } : undefined}
        onEdit={id => void act("begin_edit", id).catch(() => {})}
        onSave={id => void act("edit", id, editing?.text).catch(() => {})} onCancelEdit={() => void act("end_edit", editing?.id).catch(() => {})}
        onRemove={id => void act("remove", id).catch(() => {})} onInsert={id => void act("insert", id).catch(() => {})} />}>
      {queue.data?.paused && <div role="status" className="mb-2 flex items-center justify-between gap-2 text-xs text-muted-foreground"><span>{t("chat.composer.queuePaused")}</span><Button type="button" variant="ghost" size="sm" disabled={control.isPending || Boolean(editing)} onClick={() => void act("resume").catch(() => {})}>{t("chat.composer.resumeQueue")}</Button></div>}
      {(state.error || delivery.error) && <p role="alert" className="mb-2 text-xs text-destructive">{t("chat.composer.queueControlFailed")}</p>}
      <TaskComposerReferences workspaceId={props.workspaceId} value={options} onChange={updateOptions} />
      {workspaceReferences.references.length > 0 && <ul aria-label={t("taskWorkspace.referenceLabel")} className="mb-2 flex flex-wrap gap-1">{workspaceReferences.references.map((reference, index) => <li key={`${index}/${reference.sha256}`} className="flex min-w-0 max-w-full items-center gap-1 rounded border border-border px-2 py-1 text-xs"><span className="truncate" title={reference.path}>{reference.area}/{reference.path}{reference.startLine ? `:${reference.startLine}-${reference.endLine}` : ""}{reference.unsaved ? t("taskWorkspace.unsavedSelection") : ""} · {reference.revision.slice(0, 8)}</span><label className="flex shrink-0 items-center gap-1"><Checkbox checked={Boolean(reference.useSnapshot)} onCheckedChange={value => workspaceReferences.useSnapshot(index, value === true)} />{t("taskWorkspace.useSelectedVersion")}</label><Button variant="ghost" size="sm" aria-label={t("taskWorkspace.removeReference", { path: reference.path })} onClick={() => workspaceReferences.remove(index)}>×</Button></li>)}</ul>}

      <Textarea variant="composer" ref={inputRef} aria-label={t("chat.sessionTimeline.sendAgentSessionMessage")} disabled={!props.canSend} placeholder={props.placeholder} maxLength={4000} rows={1} value={text} onChange={event => setText(event.target.value)} onKeyDown={event => { if (event.key === "Enter" && !event.shiftKey && !event.nativeEvent.isComposing && event.keyCode !== 229) { event.preventDefault(); event.currentTarget.form?.requestSubmit(); } }} />
      <ConversationComposerToolbar leading={<>
        {props.workspaceId && <TaskComposerCapabilities key={scope} workspaceId={props.workspaceId} value={options} onChange={updateOptions} />}
        {props.workspaceId && <AgentActionModeSelector workspaceId={props.workspaceId} queryScope={scope} value={options.actionMode ?? "smart_approval"} onValueChange={actionMode => updateOptions({ actionMode })} />}
        <SelectControl ariaLabel={t("chat.composer.workMode")} placeholder={t("chat.composer.workMode")} triggerClassName="w-auto border-0 bg-transparent px-2 text-xs" value={options.workMode ?? "default"} options={(thinking.query.data?.workModes ?? [{ id: "default", name: t("chat.composer.defaultMode") }]).map(item => ({ value: item.id, label: item.name }))} onChange={value => updateOptions({ workMode: value as ComposerSelection["workMode"] })} />
      </>} trailing={<>
        {(props.currentModel || props.runtimeId) && (
          <NativeModelPicker
            catalog={compatible}
            model={model}
            thinking={thinking}
            loading={Boolean(props.currentModel) && catalog.isPending}
            failed={Boolean(props.currentModel) && catalog.isError}
            readOnly={!props.modelSwitchSupported || !props.currentModel}
            label={props.currentModel?.profile}
            runtime={props.runtimeId ? {
              runtimes: [{ runtimeId: props.runtimeId, displayName: props.runtimeName ?? props.runtimeId }],
              runtimeId: props.runtimeId,
              frozen: true,
            } : undefined}
            onChange={changeModel}
            onRetry={() => void catalog.refetch()}
          />
        )}
        <ChatContextIndicator usage={props.usage} />
        <ComposerSendControls stopLabel={t("chat.workspaceChatPage.stop")} stopTitle={t("chat.workspaceChatPage.stop")} running={running} canSend={props.canSend && Boolean(text.trim())} sending={send.isPending || props.sending} stopping={control.isPending} sendLabel={t(props.running ? "chat.composer.queueSend" : "chat.sessionTimeline.sendMessage")} onStop={state.configured ? () => void act("pause").catch(() => {}) : undefined} />
      </>} />
    </ConversationComposer>
  </div>;
}
