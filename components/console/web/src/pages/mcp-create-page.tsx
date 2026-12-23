import { Link, useParams } from "react-router-dom";
import { useState } from "react";
import { useI18n } from "../components/use-i18n";
import { PageFormField, PageSection, MarketplacePageFrame as PageFrame, PageHeader } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { Checkbox } from "../components/ui/checkbox";
import { Dialog } from "../components/ui/dialog";
import { SelectControl } from "../components/ui/select";
import { Input } from "../components/ui/input";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import type { MCPToolDefinition } from "../lib/mcp-assets-api";
import { MCPSourceEditor } from "./mcp-source-editor";
import { MCPToolDefinitionView } from "./mcp-tool-definition";
import { useMCPCreation } from "./mcp-create-state";

/** 登记公共定义；环境引用在使用前由个人或工作区环境提供。 */
export function MCPCreatePage() {
  const { workspaceId } = useParams();
  return <MCPCreateForm key={workspaceId} />;
}

function MCPCreateForm() {
  const { t, formatError } = useI18n();
  const form = useMCPCreation();
  const [detail, setDetail] = useState<MCPToolDefinition>();
  const { source, preview, selected, progress, saving } = form;
  const locked = saving || form.frozen;
  const local = source.type === "local_mcp";
  const oauth = source.auth?.type === "oauth";

  return (
    <PageFrame variant="workbench" className="overflow-auto">
      <div className="mx-auto w-full max-w-3xl pb-24">
        <PageHeader
          back={{ label: t("mcp.onboarding.back"), to: `/w/${form.workspaceId}/marketplace?type=mcp&scope=workspace` }}
          title={t("mcp.onboarding.title")}
          description={t("mcp.onboarding.description")}
        />
        <form className="grid min-w-0 gap-5" aria-busy={saving} onSubmit={event => { event.preventDefault(); void form.save(); }}>
          <PageFormField label={t("mcp.onboarding.resourceID")} hint={t("mcp.onboarding.resourceIDHelp")}>
            <Input aria-label={t("mcp.onboarding.resourceID")} placeholder={t("mcp.onboarding.resourceIDPlaceholder")} value={form.resourceName} disabled={locked} onChange={event => form.setResourceName(event.target.value)} />
          </PageFormField>
          <PageFormField label={t("resourceLifecycle.visibility")}>
            <SelectControl ariaLabel={t("resourceLifecycle.visibility")} value={form.scope} placeholder={t("resourceLifecycle.visibility")} disabled={locked} options={[{ value: "workspace", label: t("catalog.marketplacePage.workspace") }, { value: "public", label: t("catalog.marketplacePage.public") }]} onChange={value => form.setScope(value as "workspace" | "public")} />
          </PageFormField>
          <MCPSourceEditor sourceName={form.resourceName} value={source} disabled={locked} onChange={form.changeSource} onPendingChange={form.setReading} headerRows={form.headers} onHeadersChange={rows => { form.invalidate(); form.setHeaders(rows); }} queryRows={form.query} onQueryChange={rows => { form.invalidate(); form.setQuery(rows); }} environmentRows={form.environment} onEnvironmentChange={rows => { form.invalidate(); form.setEnvironment(rows); }} />
          {form.needsEnvironment && <p role="status" className="text-xs leading-5 text-muted-foreground">{t("mcp.binding.configureBeforeDiscovery")}</p>}
          {preview && !local && !oauth && <PageSection title={t("mcp.onboarding.tools")}><CreationTools tools={preview.tools} selected={selected} disabled={locked} onChange={form.setSelected} onDetail={setDetail} /><p className="mt-3 text-xs text-muted-foreground">{t("mcp.onboarding.toolsSelected", { count: selected.length })}</p></PageSection>}
          {form.frozen && !progress.asset && <PageSection title={t("mcp.onboarding.resultUnknown")}><p role="status" className="text-xs leading-5 text-muted-foreground">{t("mcp.onboarding.resultUnknownHelp")}</p><Button asChild variant="link"><Link to={`/w/${form.workspaceId}/marketplace?type=mcp&scope=workspace`}>{t("mcp.onboarding.savedLink")}</Link></Button></PageSection>}
          {progress.asset && <PageSection title={t("mcp.onboarding.saved")}><p role="status" className="text-xs leading-5 text-muted-foreground">{t("mcp.onboarding.savedHelp")}</p><Button asChild variant="link" className="mt-2 px-0"><Link to={`/w/${form.workspaceId}/marketplace/mcps/${progress.asset.id}`}>{t("mcp.onboarding.savedLink")}</Link></Button></PageSection>}
          {Boolean(form.error) && <p role="alert" className="text-xs leading-5 text-destructive">{formatError(form.error, "mcp.onboarding.failure")}</p>}
          {source.type === "openapi" && !oauth && !preview && <p className="text-xs text-muted-foreground">{t("mcp.onboarding.autoParseHelp")}</p>}
          <div className="flex items-center justify-end gap-3 border-t border-border pt-5">
            {!local && !oauth && !form.needsEnvironment && !progress.asset && <Button type="button" variant="outline" disabled={form.previewing || form.reading || locked} onClick={() => void form.discover()}>{t(form.previewing ? "mcp.onboarding.previewing" : source.type === "openapi" ? "mcp.onboarding.parse" : "mcp.onboarding.discover")}</Button>}
            <SaveButton pending={saving} pendingLabel={t("mcp.onboarding.saving")} disabled={form.previewing || form.reading || !form.resourceName.trim() || local && !source.command?.trim() || !local && !oauth && !form.needsEnvironment && (preview ? !selected.length : source.type !== "openapi")}>{t(form.frozen ? "mcp.onboarding.retry" : oauth ? "mcp.onboarding.authorize" : "mcp.onboarding.save")}</SaveButton>
          </div>
        </form>
        <Dialog open={Boolean(detail)} title={t("mcp.onboarding.definition")} onClose={() => setDetail(undefined)} footer={<Button variant="outline" onClick={() => setDetail(undefined)}>{t("mcp.onboarding.close")}</Button>}>
          {detail && <MCPToolDefinitionView tool={detail} />}
        </Dialog>
      </div>
    </PageFrame>
  );
}

function CreationTools({ tools, selected, disabled, onChange, onDetail }: { tools: MCPToolDefinition[]; selected: string[]; disabled: boolean; onChange: (names: string[]) => void; onDetail: (tool: MCPToolDefinition) => void }) {
  const { t } = useI18n();
  return <Table><TableHeader><TableRow><TableHead className="w-9"><Checkbox aria-label={t("mcp.onboarding.selectAll")} disabled={disabled} checked={selected.length === tools.length && tools.length > 0 ? true : selected.length ? "indeterminate" : false} onCheckedChange={value => onChange(value ? tools.map(tool => tool.name) : [])} /></TableHead><TableHead>{t("mcp.onboarding.toolName")}</TableHead><TableHead /></TableRow></TableHeader><TableBody>{tools.map(tool => <TableRow key={tool.name}><TableCell><Checkbox aria-label={t("mcp.onboarding.selectTool", { name: tool.name })} disabled={disabled} checked={selected.includes(tool.name)} onCheckedChange={value => onChange(value ? [...selected, tool.name] : selected.filter(name => name !== tool.name))} /></TableCell><TableCell className="whitespace-normal"><span className="break-all font-mono text-xs">{tool.name}</span><p className="mt-1 text-xs text-muted-foreground">{tool.description}</p></TableCell><TableCell className="text-right"><Button type="button" variant="ghost" size="sm" aria-label={t("mcp.onboarding.viewTool", { name: tool.name })} onClick={() => onDetail(tool)}>{t("mcp.onboarding.definition")}</Button></TableCell></TableRow>)}</TableBody></Table>;
}
