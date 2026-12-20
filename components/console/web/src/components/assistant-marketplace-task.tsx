import { useEffect, useRef } from "react";
import { Link } from "react-router-dom";
import { CheckCircle2, FileText, LoaderCircle } from "lucide-react";
import { authoringCandidate } from "../lib/assistant-authoring";
import { assistantTurnContext } from "../lib/assistant-message-context";
import { parseCreationDefinition } from "../lib/marketplace-creation-source";
import type { ChatConversationDetail } from "../lib/types";
import { useMarketplaceCreation, type MarketplaceCreationTask } from "./marketplace-creation-context";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";
/** 只消费当前创建请求的成功候选；消息文本本身从不触发资源写入。 */
export function AssistantMarketplaceTask({ task, detail }: { task: MarketplaceCreationTask; detail?: ChatConversationDetail }) {
  const creation = useMarketplaceCreation();
  const { t, formatError } = useI18n();
  const handled = useRef(new Set<string>());
  useEffect(() => {
    const turn = detail?.turns?.at(-1);
    const candidate = authoringCandidate(detail);
    if (!turn || candidate === undefined || handled.current.has(turn.id)) return;
    const context = assistantTurnContext(detail, turn.id);
    if (context?.authoring?.requestId !== task.id) return;
    const revision = Number(context.page?.view.creationRevision);
    if (!Number.isSafeInteger(revision) || revision < 0) return;
    handled.current.add(turn.id); creation?.receive(task.id, candidate, revision, turn.id);
  }, [creation?.receive, detail, task.id]);
  let name = ""; let invalid: unknown;
  if (task.source) { try { name = parseCreationDefinition(task.kind, task.source).name; } catch (error) { invalid = error; } }
  const resource = t(`marketCreate.${task.kind}`);
  return <section className="grid min-h-0 max-h-48 shrink-0 gap-2 overflow-y-auto overscroll-contain border-b border-border bg-muted/40 px-4 py-3" aria-label={t("marketCreate.title", { resource })}>
    <p className="flex min-w-0 items-center gap-2 text-xs font-semibold">{task.result ? <CheckCircle2 className="size-4 shrink-0 text-success" aria-hidden="true" /> : <FileText className="size-4 shrink-0" aria-hidden="true" />}<span className="break-all">{task.result ? t("marketCreate.created", { name: task.result.name }) : t("marketCreate.title", { resource })}</span></p>
    <p className="text-xs text-muted-foreground">{t(task.scope === "public" ? "skill.lifecycle.public" : "skill.lifecycle.workspace")} · {task.result ? task.result.name : name || t("marketCreate.unsaved")}</p>
    {!task.result && <p className="text-xs leading-5 text-muted-foreground">{t("marketCreate.review")}</p>}
    {task.candidate && <p role="status" className="text-xs leading-5">{t("marketCreate.conflict")}</p>}
    {Boolean(task.error || invalid) && <p role="alert" className="text-xs leading-5">{formatError(task.error || invalid)}</p>}
    {task.retained && !task.result && <p className="text-xs leading-5 text-muted-foreground">{t("marketCreate.partial")}</p>}
    <div className="flex flex-wrap gap-2">{!task.result && task.source && !task.editing && <Button size="sm" variant="outline" onClick={creation?.reopen}>{t("marketCreate.open")}</Button>}{task.result ? <Button size="sm" asChild><Link to={task.result.href}>{t("marketCreate.open")}</Link></Button> : !task.editing || !task.source ? <Button size="sm" disabled={!task.source || !!invalid || task.busy || !!task.candidate} onClick={() => void creation?.create()}>{task.busy && <LoaderCircle className="size-3.5 motion-safe:animate-spin" aria-hidden="true" />}{t(task.busy ? "marketCreate.creating" : "marketCreate.create", { resource })}</Button> : null}{task.retained && !task.result && <Button size="sm" variant="outline" asChild><Link to={`/w/${encodeURIComponent(task.workspaceId)}/marketplace/skills/${encodeURIComponent(task.retained.capabilityId)}?edit=1`}>{t("marketCreate.openRetained")}</Link></Button>}</div>
  </section>;
}
