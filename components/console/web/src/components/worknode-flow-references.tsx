import { useQuery } from "@tanstack/react-query";
import { GitFork } from "lucide-react";
import { useMemo, useState } from "react";
import { Link } from "react-router-dom";
import { listFlowDefinitions } from "../lib/http-api";
import type { WorkNodeDefinition } from "../lib/types";
import { findWorkNodeFlowReferences } from "../lib/worknode-flow-references";
import { QueryState } from "./query-state";
import { Button } from "./ui/button";
import { Dialog } from "./ui/dialog";
import { useI18n } from "./use-i18n";

/**
 * 只读展示哪个可见 Flow 引用了当前 WorkNode。
 * 目录查询按当前工作区分页聚合，不新增删除保护或写操作。
 */
export function WorkNodeFlowReferences({ workspaceId, name, sourceWorkspaceId, definitions }: {
  workspaceId: string;
  name: string;
  sourceWorkspaceId: string;
  definitions: WorkNodeDefinition[];
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const flows = useQuery({
    queryKey: ["flows", workspaceId],
    queryFn: () => listFlowDefinitions(workspaceId),
    enabled: open && Boolean(workspaceId),
    retry: false,
  });
  // 列表里每行都挂载本组件；关闭时不要按完整可见目录重复扫描。
  const references = useMemo(
    () => (open ? findWorkNodeFlowReferences(flows.data ?? [], { workspaceId, name, sourceWorkspaceId }, definitions) : []),
    [open, flows.data, workspaceId, name, sourceWorkspaceId, definitions],
  );

  return <>
    <Button type="button" variant="link" size="inline" onClick={() => setOpen(true)}>
      <GitFork size={15} />{t("workflow.worknodesPage.referencingFlows")}
    </Button>
    <Dialog
      open={open}
      title={t("workflow.worknodesPage.referencingFlows")}
      className="w-[min(44rem,calc(100vw-2rem))]"
      onClose={() => setOpen(false)}
    >
      <p className="m-0 text-xs leading-5 text-muted-foreground">{t("workflow.worknodesPage.visibleReferencesHint")}</p>
      <div className="mt-4 min-w-0">
        <QueryState
          query={flows}
          isEmpty={references.length === 0}
          empty={{ title: t("workflow.worknodesPage.noVisibleReferences") }}
        >
          <ul className="m-0 grid list-none gap-3 p-0" aria-label={t("workflow.worknodesPage.referencingFlows")}>
            {references.map((reference) => {
              const flowWorkspaceId = reference.definition.workspaceId || workspaceId;
              const search = flowWorkspaceId !== workspaceId ? `?${new URLSearchParams({ sourceWorkspaceId: flowWorkspaceId })}` : "";
              const href = `/w/${workspaceId}/flows/${encodeURIComponent(reference.definition.name)}${search}`;
              return <li className="min-w-0 rounded-lg border border-border p-3" key={`${flowWorkspaceId}:${reference.definition.name}`}>
                <div className="flex min-w-0 flex-wrap items-start justify-between gap-2">
                  <div className="min-w-0">
                    <strong className="block truncate text-sm text-foreground">{reference.title}</strong>
                    <span className="mt-1 flex flex-wrap items-center gap-2 text-3xs text-muted-foreground">
                      <code className="break-all">{reference.definition.name}</code>
                      {flowWorkspaceId !== workspaceId && <span className="rounded bg-muted px-1.5 py-0.5">{flowWorkspaceId}</span>}
                    </span>
                  </div>
                  <Button asChild variant="link" size="inline" className="shrink-0">
                    <Link to={href}>{t("workflow.flowsPage.viewValueDetails", { value1: reference.title })}</Link>
                  </Button>
                </div>
                <ul className="m-0 mt-2 grid list-none gap-1.5 p-0">
                  {reference.occurrences.map((occurrence) => <li className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1 text-xs" key={occurrence.kind === "draft" ? `draft-${occurrence.revision}` : `release-${occurrence.version}`}>
                    <span className="font-medium text-foreground">{occurrence.kind === "draft" ? t("workflow.flowsPage.draft") : t("workflow.flowsPage.version")}</span>
                    <code className="text-muted-foreground">{occurrence.kind === "draft" ? t("workflow.worknodesPage.draftRevision", { value1: occurrence.revision ?? 0 }) : occurrence.version}</code>
                    <span className="text-muted-foreground">{t("workflow.worknodesPage.matchedNodeIds")}</span>
                    <span className="flex min-w-0 flex-wrap gap-1">{occurrence.nodeIds.map((nodeId) => <code className="max-w-full break-all rounded bg-muted px-1.5 py-0.5 text-3xs" key={nodeId}>{nodeId}</code>)}</span>
                  </li>)}
                </ul>
              </li>;
            })}
          </ul>
        </QueryState>
      </div>
    </Dialog>
  </>;
}
