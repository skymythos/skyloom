import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { listWorkNodeDefinitions } from "../lib/http-api";
import { currentWorkNodeDefinition } from "../lib/flow-registry-definition";
import type { WorkNodeDefinitionSpec } from "../lib/types";
import { PageField, PageSection, PageState } from "./product/page";
import { WorkNodeAgentEditor } from "./worknode-agent-editor";
import { useI18n } from "./use-i18n";
import { Button } from "./ui/button";

export interface FlowReturnContext {
  workspaceId: string;
  flowId: string;
  flowTitle: string;
  href: string;
  nodeId?: string;
}

/** 引用节点预览库中最新保存定义；当前 Flow 的名称、依赖与输入输出由检查器另行编辑。 */
export function WorkNodeReferenceDetails({
  workspaceId,
  reference,
  nodeId,
  flowReturn,
  onReplace,
}: {
  workspaceId: string;
  reference: { name: string; workspaceId?: string; version?: string; digest?: string };
  nodeId?: string;
  flowReturn?: FlowReturnContext;
  onReplace?: () => void;
}) {
  const { t } = useI18n();
  const catalog = useQuery({ queryKey: ["worknode-definitions", workspaceId], queryFn: () => listWorkNodeDefinitions(workspaceId), retry: false });
  const definition = currentWorkNodeDefinition(reference.name, catalog.data ?? [], workspaceId, reference.workspaceId);
  const sourceWorkspaceId = reference.workspaceId || definition?.workspaceId;
  const sourceSearch = sourceWorkspaceId && sourceWorkspaceId !== workspaceId ? `?${new URLSearchParams({ sourceWorkspaceId })}` : "";
  const linkState = flowReturn ? { flowReturn: { ...flowReturn, ...(nodeId ? { nodeId } : {}) } } : undefined;
  const spec = definition?.draft?.spec ?? definition?.releases.find(item => item.version === definition.tags.latest)?.spec ?? definition?.releases[0]?.spec;
  return <div className="grid min-w-0 gap-6" role="region" aria-label={t("workflow.flowDesignWorkbench.referencedDefinition")}>
    <PageSection variant="plain" title={t("workflow.flowDesignWorkbench.definitionSource")} actions={onReplace && <Button size="sm" variant="outline" onClick={onReplace}>{t("workflow.flowDesignWorkbench.replaceReference")}</Button>}>
      <code className="block break-all text-xs">{reference.name}</code>
      <p className="mt-2 text-xs leading-5 text-muted-foreground">{t("template.lifecycle.referenceHint")}</p>
      <Button asChild variant="link" size="inline" className="mt-2"><Link to={`/w/${workspaceId}/worknodes/${encodeURIComponent(reference.name)}${sourceSearch}`} state={linkState}>{t("workflow.flowDesignWorkbench.openTaskNode")}</Link></Button>
    </PageSection>
    {catalog.isPending ? <PageState kind="loading" title={t("common.loading")} /> : catalog.isError ? <PageState kind="error" title={t("feedback.loadFailed.title")} action={<Button variant="outline" onClick={() => void catalog.refetch()}>{t("common.retry")}</Button>} /> : spec ? <ReferencedExecution workspaceId={workspaceId} spec={spec} /> : <PageState kind="error" title={t("template.lifecycle.unavailable")} />}
  </div>;
}

function ReferencedExecution({ workspaceId, spec }: { workspaceId: string; spec: WorkNodeDefinitionSpec }) {
  const { t } = useI18n();
  return <>
    <PageSection title={t("observe.executionMetrics.primaryAgent")}>
      <WorkNodeAgentEditor workspaceId={workspaceId} value={spec} disabled showAgentHeading={false} onChange={() => {}} />
    </PageSection>
    {!spec.employee && <>
      <PageSection title={t("workflow.worknodesPage.capabilityAssembly")}>
        <PageField variant="plain" label={t("workflow.interface.skills")}><code className="break-all text-xs">{spec.skills.join(", ") || "—"}</code></PageField>
        <PageField variant="plain" label={t("workflow.interface.mcpServers")}><code className="break-all text-xs">{spec.mcp.join(", ") || "—"}</code></PageField>
      </PageSection>
      <PageSection title={t("workflow.worknodesPage.subagentDelegation")}>
        {spec.allowSubagents ? spec.subagents.map(agent => <PageField variant="plain" key={agent.name} label={agent.name} alignTop><code className="break-all text-xs">{agent.model}</code><p className="mt-2 whitespace-pre-wrap break-words text-xs leading-5">{agent.prompt}</p></PageField>) : <p className="text-xs text-muted-foreground">{t("template.lifecycle.noSubagents")}</p>}
      </PageSection>
    </>}
    <PageSection title={t("workflow.worknodesPage.completionPolicy")}>
      <PageField variant="plain" label={t("workflow.interface.unitGate")}><code className="break-all text-xs">{spec.unitGate || "—"}</code></PageField>
      <PageField variant="plain" label={t("workflow.interface.timeout")}><span className="text-xs">{spec.timeout || "—"}</span></PageField>
    </PageSection>
  </>;
}
