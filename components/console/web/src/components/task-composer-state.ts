import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { adaptivePollInterval } from "../lib/query-feedback";
import { useRef, useState } from "react";
import { validateTaskWorkspaceReferences } from "../lib/task-workspace-references";
import { createRequestId } from "../lib/request-id";
import { HTTPClientError } from "../lib/http-error";
import { controlTaskQueue, readTaskComposer, sendTaskComposer } from "../lib/http-api";
import type { ComposerSelection, QueueControl, SessionQueue } from "../lib/composer-types";
import type { ModelRef } from "../lib/types";
import type { TaskChatComposerProps } from "./task-chat-composer";

export function isSessionComposerUnsupportedError(error: unknown): boolean {
  return error instanceof HTTPClientError && (
    error.code === "session.continuation_unavailable"
    || error.code === "session.composer_unavailable"
  );
}

export function useTaskComposerDraft(scope: string) {
  const drafts = useRef(new Map<string, string>());
  const [draft, setDraft] = useState({ scope, text: "" });
  const current = useRef(scope); current.current = scope;
  const write = (target: string, value: string) => {
    drafts.current.set(target, value);
    if (target === current.current) setDraft({ scope: target, text: value });
  };
  return { text: draft.scope === scope ? draft.text : drafts.current.get(scope) ?? "", setText: (value: string) => write(scope, value),
    restore: (target: string, value: string) => { if (!drafts.current.get(target)) write(target, value); }, current };
}

export function useTaskComposerQueue(props: TaskChatComposerProps, scope: string) {
  const client = useQueryClient();
  const target = { workspaceId: props.workspaceId!, taskId: props.taskId!, workNodeId: props.workNodeId!, sessionId: props.sessionId! };
  const configured = Boolean(props.workspaceId && props.taskId && props.workNodeId && props.sessionId);
  const readable = configured && (props.canSend || props.running);
  const key = ["task-session-queue", scope];
  const query = useQuery({ queryKey: key, queryFn: async () => await readTaskComposer({ ...target, kind: "queue" }) as SessionQueue,
    enabled: readable, refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000, when: (currentQuery) => readable && !isSessionComposerUnsupportedError(currentQuery.state.error) }), retry: false });
  const [editor, setEditor] = useState<{ scope: string; id: string; text: string }>();
  const [error, setError] = useState<string>();
  const current = useRef(scope); current.current = scope;
  const control = useMutation({ mutationFn: controlTaskQueue,
    onSuccess: (state, variables) => {
      const requestScope = JSON.stringify([variables.workspaceId, variables.taskId, variables.workNodeId, variables.expectedCurrentSessionId, variables.expectedAttempt, props.executionGeneration ?? 1, props.runtimeGeneration ?? 1]);
      client.setQueryData(["task-session-queue", requestScope], state);
      if (requestScope !== current.current) return;
      if (variables.action === "begin_edit") { const item = state.items?.find(row => row.id === variables.turnId); if (item) setEditor({ scope: requestScope, id: item.id, text: item.text }); }
      if (["edit", "end_edit", "remove"].includes(variables.action)) setEditor(undefined);
      setError(undefined);
    }, onError: (_error, request) => setError(JSON.stringify([request.workspaceId, request.taskId, request.workNodeId, request.expectedCurrentSessionId, request.expectedAttempt, props.executionGeneration ?? 1, props.runtimeGeneration ?? 1])), onSettled: () => void client.invalidateQueries({ queryKey: key }) });
  const act = async (action: QueueControl["action"] | "edit" | "remove", id?: string, text?: string) => {
    if (!query.data) return;
    const item = query.data.items?.find(row => row.id === id);
    await control.mutateAsync({ workspaceId: target.workspaceId, taskId: target.taskId, workNodeId: target.workNodeId, expectedSessionId: query.data.sessionId, expectedCurrentSessionId: props.sessionId!, expectedAttempt: props.attempt,
      action, turnId: id, text, expectedRevision: item?.revision, expectedQueueRevision: query.data.revision });
  };
  return { query, target, configured, key, act, control, error: error === scope, editor: editor?.scope === scope ? editor : undefined,
    setEditorText: (text: string) => { if (editor?.scope === scope) setEditor({ ...editor, text }); } };
}

export function useTaskComposerSend(props: TaskChatComposerProps, state: ReturnType<typeof useTaskComposerQueue>, draft: ReturnType<typeof useTaskComposerDraft>, scope: string) {
  const client = useQueryClient();
  const [error, setError] = useState<string>();
  const send = useMutation({ mutationFn: async (request: { id: string; text: string; scope: string; model?: ModelRef; composer: ComposerSelection; afterSent?: () => void }) => {
    if (!state.configured) { if (request.model && props.sessionId) await props.onSend(request.text, false, {modelRef:request.model,sessionId:props.sessionId}); else await props.onSend(request.text,false); return; }
    await validateTaskWorkspaceReferences(request.composer.workspaceReferences);
    return sendTaskComposer({ ...state.target, expectedAttempt: props.attempt, expectedExecutionGeneration: props.executionGeneration ?? 1, expectedRuntimeGeneration: props.runtimeGeneration ?? 1, messageId: request.id, message: request.text, modelRef: request.model, composer: request.composer });
  }, onSuccess: (queue, request) => { request.afterSent?.(); if (queue) client.setQueryData(["task-session-queue", request.scope], queue); },
    onError: (_reason, request) => { draft.restore(request.scope, request.text); setError(request.scope); },
    onSettled: () => void client.invalidateQueries({ queryKey: state.key }) });
  const submit = (model: ModelRef | undefined, composer: ComposerSelection, afterSent?: () => void) => {
    if (!draft.text.trim() || !props.canSend || send.isPending || props.sending) return;
    const text = draft.text.trim(); draft.setText(""); setError(undefined);
    send.mutate({ id: createRequestId(), text, scope, model, composer, afterSent });
  };
  return { send, submit, error: error === scope };
}
