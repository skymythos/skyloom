import { useRef, useState } from "react";
import { hashKey, useQuery } from "@tanstack/react-query";
import { LoaderCircle, Play, Square } from "lucide-react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { useAgentsHref } from "../../components/fusion-agents/primitives";
import { PageColumn, PageFrame, PageHeader } from "../../components/product/page";
import { QueryState } from "../../components/query-state";
import { TraceIdButton } from "../../components/trace-id-button";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { useAgentsScope, useFlow } from "../../lib/fusion-agents/api-context";
import type { FlowDefinition } from "../../lib/fusion-agents/contract";
import { flowInputs } from "../../lib/fusion-agents/flow-rules";
import { useCancelRun, useRequestRun } from "../../lib/fusion-agents/mutations";
import { isRunFinished } from "../../lib/fusion-agents/query-keys";
import { agentsQuery } from "../../lib/fusion-agents/queries";
import { AgentsError } from "../../lib/fusion-agents/http-environments";
import { inputRows, rejectedRunRequest, validInputs, type InputValidation } from "../../lib/fusion-agents/run-inputs";
import { createRequestId } from "../../lib/request-id";
import { FlowRunResult } from "./flow-run-result";
import { RunInputFields, validateDraft, type RunInputDraft } from "./run-input-fields";

type Attempt = { flowId: string; inputs: Record<string, unknown>; idempotencyKey: string; revision?: number };

function useRunSession(flow: FlowDefinition, trial: boolean) {
  const [search, setSearch] = useSearchParams();
  const runId = search.get("runId") ?? "";
  const scope = useAgentsScope();
  const query = useQuery({ ...agentsQuery.run(scope, runId), select: (run) => { if (run.flowId !== flow.id) throw new AgentsError("automation.run.runMismatch"); return run; } });
  const request = useRequestRun(trial);
  const cancel = useCancelRun("inline");
  const [attempt, setAttempt] = useState<Attempt | null>(null);
  const inflight = useRef(false);
  const active = Boolean(runId && (!query.data || !isRunFinished(query.data.status)));
  const uncertain = request.isError && attempt !== null;
  const start = (validation: InputValidation) => {
    if (inflight.current || active || (!uncertain && !validInputs(validation))) return;
    const next = attempt ?? { flowId: flow.id, inputs: structuredClone(validation.values), idempotencyKey: createRequestId(), revision: trial ? undefined : flow.publishedRevision ?? undefined };
    inflight.current = true;
    setAttempt(next);
    cancel.reset();
    request.mutate(next, {
      onSuccess: ({ runId: created }) => { setAttempt(null); setSearch((current) => { const nextSearch = new URLSearchParams(current); nextSearch.set("runId", created); return nextSearch; }, { replace: true }); },
      onError: (error) => { if (rejectedRunRequest(error)) setAttempt(null); },
      onSettled: () => { inflight.current = false; },
    });
  };
  const abandonRecovery = () => { if (inflight.current) return; setAttempt(null); request.reset(); };
  return { query, request, cancel, runId, active, uncertain, start, abandonRecovery };
}

function ActionError({ error, uncertain }: { error: unknown; uncertain: boolean }) {
  const { t, formatError } = useI18n();
  if (!error) return null;
  return <div role="alert" className="grid gap-1 text-xs text-destructive"><p>{formatError(error)}<TraceIdButton error={error} inline /></p>{uncertain && <p>{t("automation.run.uncertain")}</p>}</div>;
}

function RunWorkspace({ definition, trial }: { definition: FlowDefinition; trial: boolean }) {
  const { t } = useI18n();
  const href = useAgentsHref();
  // 本次工作面固定参数定义和运行快照，后台刷新不能替换已填写参数所依据的配置。
  const [flow] = useState(definition);
  const fields = flowInputs(flow);
  const [draft, setDraft] = useState<RunInputDraft>(() => ({ mode: "table", rows: inputRows(fields), raw: "{}" }));
  const [edited, setEdited] = useState(false);
  const [reveal, setReveal] = useState(false);
  const validation = validateDraft(fields, draft);
  const session = useRunSession(flow, trial);
  const { query, request, cancel, runId, active, uncertain, abandonRecovery } = session;
  const received = query.data?.inputs ?? {};
  const submitted = Object.fromEntries(fields.filter((field) => Object.hasOwn(received, field.name)).map((field) => [field.name, received[field.name]]));
  const changed = Boolean(edited && query.data && hashKey([validation.values]) !== hashKey([submitted]));
  const start = () => { setReveal(true); session.start(validation); };
  const busy = request.isPending || active;
  return <div className="grid min-w-0 gap-4" onKeyDownCapture={(event) => { if (!event.nativeEvent.isComposing && event.key === "Enter" && (event.metaKey || event.ctrlKey)) { event.preventDefault(); event.stopPropagation(); start(); } }}>
    <PageHeader back={{ label: t("automation.run.edit"), to: href(`flows/${flow.id}`) }} title={flow.name || t("agents.flows.untitled")}
      actions={<>{active && query.data && <Button variant="outline" disabled={cancel.isPending} onClick={() => cancel.mutate(runId)}><Square aria-hidden="true" />{t("agents.action.cancel")}</Button>}{uncertain && <Button variant="outline" disabled={request.isPending} onClick={abandonRecovery}>{t("automation.run.startNew")}</Button>}<Button disabled={busy} onClick={start} aria-keyshortcuts="Control+Enter Meta+Enter">{request.isPending ? <LoaderCircle className="animate-spin" aria-hidden="true" /> : <Play aria-hidden="true" />}{t(uncertain ? "automation.run.retry" : trial ? "agents.action.testRun" : "agents.action.run")}</Button></>} />
    <RunInputFields fields={fields} draft={draft} validation={validation} reveal={reveal || draft.mode === "json"} disabled={request.isPending || uncertain} onChange={(next) => { setDraft(next); setEdited(true); }} />
    <ActionError error={request.error ?? cancel.error} uncertain={uncertain} />
    <FlowRunResult query={query} started={Boolean(runId)} changed={changed} />
  </div>;
}

export function FlowRunPage() {
  const { flowId = "" } = useParams();
  const [search] = useSearchParams();
  const { t } = useI18n();
  const href = useAgentsHref();
  const scope = useAgentsScope();
  const flow = useFlow(flowId);
  const trial = search.get("trial") === "1" || flow.data?.publishedRevision === null;
  const revision = flow.data?.publishedRevision;
  const published = useQuery({ queryKey: [...scope.root, "published-flow", flowId, revision], queryFn: () => scope.api.getFlow(flowId, revision!), enabled: flow.isSuccess && !trial && revision != null, staleTime: Infinity });
  const source = flow.status !== "success" || trial ? flow : published;
  return <PageFrame><PageColumn>
    {!source.data && <PageHeader back={{ label: t("agents.term.flows"), to: href("flows") }} title={flow.data?.name ?? t("agents.term.flow")} />}
    <QueryState query={source} isEmpty={false} empty={{ title: t("agents.flows.loadFailed") }}>
      {source.data && <RunWorkspace key={`${flowId}:${trial}`} definition={source.data} trial={trial} />}
    </QueryState>
  </PageColumn></PageFrame>;
}
