import { useEffect, useId, useState } from "react";
import { useIsMutating, useQuery, useQueryClient } from "@tanstack/react-query";
import { RefreshCw } from "lucide-react";
import { PageSearch, PageSection } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Checkbox } from "../components/ui/checkbox";
import { getMCPToolCatalog, saveMCPToolPolicy, type MCPBindingInput, type MCPToolDefinition } from "../lib/mcp-assets-api";
import { createRequestId } from "../lib/request-id";
import { sameToolSet, useConnectorDrafts } from "./connector-drafts";
import { MCPToolDefinitionView } from "./mcp-tool-definition";

type SaveSnapshot = { binding: MCPBindingInput; draftKey: string; selected: string[] };

/** 可选工具限于已发布且管理员允许的工具。 */
export function MCPConnectorTools({ binding, draftKey, userId, ready }: { binding: MCPBindingInput; draftKey: string; userId: string; ready: boolean }) {
  const { t, formatError } = useI18n();
  const drafts = useConnectorDrafts();
  const updateDraft = drafts.update;
  const queryClient = useQueryClient();
  const queryKey = ["mcp-tool-catalog", drafts.scope, userId, binding.workspaceId, binding.assetId, binding.version, binding.environmentId];
  const catalog = useQuery({ queryKey, queryFn: () => getMCPToolCatalog(t, binding, createRequestId()), enabled: ready, retry: false });
  const mutationKey = ["connector-write", drafts.scope, draftKey];
  const busy = useIsMutating({ mutationKey, exact: true }) > 0;
  const save = useSettingsMutation({ meta: { feedback: { error: "inline" } }, mutationKey, mutationFn: (snapshot: SaveSnapshot) => saveMCPToolPolicy(t, { ...snapshot.binding, allowedTools: snapshot.selected }, createRequestId()),
    onSuccess: (_, snapshot) => {
      updateDraft(snapshot.draftKey, current => ({ ...current, tools: { selected: current.tools?.selected ?? snapshot.selected, baseline: snapshot.selected } }));
      const targetKey = ["mcp-tool-catalog", drafts.scope, userId, snapshot.binding.workspaceId, snapshot.binding.assetId, snapshot.binding.version, snapshot.binding.environmentId];
      queryClient.setQueryData(targetKey, (current: Awaited<ReturnType<typeof getMCPToolCatalog>> | undefined) => current && { ...current, allowedTools: snapshot.selected });
      void queryClient.invalidateQueries({ queryKey: targetKey });
    },
  });
  useEffect(() => {
    if (!catalog.data) return;
    const allowed = catalog.data.allowedTools;
    const next = catalog.data.tools.map(tool => tool.name).filter(name => allowed === null || allowed.includes(name));
    updateDraft(draftKey, current => current.tools && !sameToolSet(current.tools.selected, current.tools.baseline) ? current : { ...current, tools: { selected: next, baseline: next } });
  }, [catalog.data, draftKey, updateDraft]);
  const selected = drafts.get(draftKey).tools?.selected ?? [];
  const baseline = drafts.get(draftKey).tools?.baseline ?? [];
  const tools = catalog.data?.tools ?? [];
  const missing = selected.filter(name => !tools.some(tool => tool.name === name));
  const dirty = !sameToolSet(selected, baseline);
  const editable = ready && catalog.isSuccess && !catalog.isFetching && !busy;
  const toggle = (name: string, checked: boolean) => { updateDraft(draftKey, current => ({ ...current, tools: { selected: checked ? [...(current.tools?.selected ?? []), name] : (current.tools?.selected ?? []).filter(value => value !== name), baseline: current.tools?.baseline ?? [] } })); };
  const discard = () => {
    if (!catalog.isSuccess) return;
    const allowed = catalog.data.allowedTools;
    const baseline = catalog.data.tools.map(tool => tool.name).filter(name => allowed === null || allowed.includes(name));
    updateDraft(draftKey, current => ({ ...current, tools: { selected: baseline, baseline } }));
  };
  const submit = () => { if (editable && dirty && !missing.length) save.mutate({ binding: { ...binding }, draftKey, selected: [...selected] }); };
  return <PageSection title={t("connectors.mcp.tools")} description={t("connectors.mcp.toolsHelp")} actions={<Button variant="outline" size="sm" disabled={!ready || catalog.isFetching || busy} onClick={() => void catalog.refetch()}><RefreshCw aria-hidden="true" />{catalog.data ? t("connectors.mcp.refreshTools") : t("connectors.mcp.loadTools")}</Button>}>
    {!ready && <p role="status" className="text-xs text-muted-foreground">{t("connectors.mcp.toolsNotReady")}</p>}
    {catalog.isFetching && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
    {catalog.isError && <p role="alert" className="text-xs text-destructive">{formatError(catalog.error, "connectors.mcp.toolsFailed")}</p>}
    {catalog.data && <>{tools.length ? <ToolBrowser key={draftKey} tools={tools} selected={selected} editable={editable} onToggle={toggle} /> : <p className="text-xs text-muted-foreground">{t("connectors.mcp.toolsEmpty")}</p>}
      {missing.length > 0 && <div role="alert" className="mt-3 grid gap-2 text-xs text-destructive"><span>{t("connectors.mcp.missingTools")}</span>{missing.map(name => <Button key={name} variant="outline" size="sm" className="justify-self-start" disabled={!editable} onClick={() => toggle(name, false)}>{t("connectors.mcp.removeMissing", { name })}</Button>)}</div>}
      <div className="mt-4 flex flex-wrap items-center justify-between gap-3"><div className="flex flex-wrap items-center gap-3 text-xs"><p>{!selected.length ? t("connectors.mcp.allDisabled") : t("connectors.mcp.toolsSelected", { selected: selected.length, total: tools.length })}</p>{dirty && <p className="text-muted-foreground">{t("connectors.mcp.toolsUnsaved")}</p>}</div><div className="flex gap-2"><Button variant="outline" disabled={!dirty || busy || !catalog.isSuccess} onClick={discard}>{t("connectors.mcp.discardTools")}</Button><SaveButton type="button" pending={save.isPending && save.variables?.draftKey === draftKey} disabled={!editable || !dirty || missing.length > 0} onClick={submit}>{t("connectors.mcp.saveTools")}</SaveButton></div></div></>}
    {save.isError && save.variables?.draftKey === draftKey && <p role="alert" className="mt-3 text-xs text-destructive">{formatError(save.error, "connectors.mcp.saveFailed")}</p>}
  </PageSection>;
}

function ToolBrowser({ tools, selected, editable, onToggle }: { tools: MCPToolDefinition[]; selected: string[]; editable: boolean; onToggle: (name: string, checked: boolean) => void }) {
  const { t } = useI18n();
  const [search, setSearch] = useState("");
  const [definitionName, setDefinitionName] = useState<string>();
  const detailId = useId();
  const query = search.trim().toLocaleLowerCase();
  const visible = tools.filter(tool => `${tool.name} ${tool.description ?? ""}`.toLocaleLowerCase().includes(query));
  const definition = visible.find(tool => tool.name === definitionName) ?? visible[0];
  return <div className="grid h-168 max-h-[calc(100dvh-16rem)] min-h-32 grid-cols-[minmax(0,9fr)_minmax(0,11fr)] overflow-hidden rounded-lg border border-border text-sm">
    <div className="flex min-h-0 min-w-0 flex-col border-r border-border">
      <div className="shrink-0 p-3"><PageSearch label={t("connectors.mcp.searchTools")} placeholder={t("connectors.mcp.searchTools")} className="block w-full" value={search} onChange={event => setSearch(event.target.value)} /></div>
      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain" data-slot="connector-tool-list">
        {visible.length ? <ul aria-label={t("connectors.mcp.toolList")} className="divide-y divide-border">{visible.map(tool => <li key={tool.name} data-state={definition?.name === tool.name ? "selected" : undefined} className="flex items-start gap-3 px-4 data-[state=selected]:bg-muted">
          <Checkbox className="mt-4 shrink-0" aria-label={t("connectors.mcp.enableTool", { name: tool.name })} checked={selected.includes(tool.name)} disabled={!editable} onCheckedChange={checked => onToggle(tool.name, checked === true)} />
          <Button variant="file" className="h-auto min-h-12 flex-1 justify-start rounded-none px-0 py-3 text-left whitespace-normal" aria-label={t("connectors.mcp.toolDefinition", { name: tool.name })} aria-pressed={definition?.name === tool.name} aria-controls={detailId} onClick={() => setDefinitionName(tool.name)}><span className="grid min-w-0 gap-1"><span className="break-all font-mono text-sm text-foreground">{tool.name}</span>{tool.description && <span className="line-clamp-2 text-sm leading-5 font-normal text-muted-foreground">{tool.description}</span>}</span></Button>
        </li>)}</ul> : <p role="status" className="p-4 text-muted-foreground">{t("connectors.mcp.noMatchingTools")}</p>}
      </div>
    </div>
    <div id={detailId} role="region" aria-label={t("mcp.marketplaceMcpAssetDetail.toolDefinition")} tabIndex={0} className="min-h-0 min-w-0 overflow-auto overscroll-contain p-5 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-foreground/60">
      {definition ? <MCPToolDefinitionView key={definition.name} tool={definition} inputView="parameters" /> : <p className="text-muted-foreground">{t("connectors.mcp.selectToolDefinition")}</p>}
    </div>
  </div>;
}
