import { type RefObject } from "react";
import { PageSearch, PageState, PageToolbar } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SelectControl } from "../components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { connectorDraftKey, useConnectorDrafts } from "./connector-drafts";
import { ConnectorLogo, ConnectorStatusLabel, useConnectorLabels } from "./connector-presentation";
import type { ConnectorEntry, ConnectorStatus } from "./connector-types";

export type ConnectorStatusFilter = "all" | "usable" | "setup" | "unconfirmed";
const groups = ["model", "git", "enterprise", "tracker", "custom", "mcp"] as const;
const filters = ["all", "usable", "setup", "unconfirmed"] as const;
type BrowserProps = {
  entries: ConnectorEntry[]; status: ConnectorStatusFilter;
  query: string; onQuery: (value: string) => void; type: string; onType: (value: string) => void;
  onStatus: (value: ConnectorStatusFilter) => void; fallbackFocusRef: RefObject<HTMLDivElement | null>;
  loading: boolean; onClear: () => void; onSelect: (id: string) => void;
};

function matchesConnectorStatus(status: ConnectorStatus, filter: ConnectorStatusFilter) {
  if (filter === "all") return true;
  if (filter === "usable") return status === "connected" || status === "ready" || status === "runtime";
  if (filter === "setup") return status === "disconnected" || status === "reauthorize";
  return status === "unknown" || status === "loading";
}

/** 搜索、类型先限定目录；状态计数始终基于同一份限定结果。 */
export function ConnectorBrowser(props: BrowserProps) {
  const { t } = useI18n();
  const { entries, status, onStatus, query, onQuery, type, onType, loading, onClear, onSelect, fallbackFocusRef } = props;
  const types = [{ value: "all", label: t("catalog.connectorsPage.allTypes") }, ...groups.map(value => ({ value, label: t(`connectors.${value}`) }))];
  const visible = entries.filter(entry => matchesConnectorStatus(entry.status, status));
  return <div className="flex min-h-0 min-w-0 flex-1 flex-col">
    <PageToolbar>
      <div ref={fallbackFocusRef} tabIndex={-1} className="min-w-0 outline-none"><PageSearch label={t("catalog.connectorsPage.searchConnectors")} placeholder={t("connectors.search")} value={query} onChange={event => onQuery(event.target.value)} /></div>
      <SelectControl ariaLabel={t("catalog.connectorsPage.connectorType")} placeholder={t("catalog.connectorsPage.allTypes")} value={type} options={types} triggerClassName="w-40" onChange={onType} />
    </PageToolbar>
    <Tabs activationMode="manual" value={status} onValueChange={value => onStatus(value as ConnectorStatusFilter)} className="min-h-0 min-w-0 flex-1">
      <TabsList variant="underline" aria-label={t("connectors.statusFilter")} className="w-full">{filters.map(filter => <TabsTrigger key={filter} value={filter} variant="underline">{t(`connectors.filter.${filter}`)}{" "}<span className="text-muted-foreground">{entries.filter(entry => matchesConnectorStatus(entry.status, filter)).length}</span></TabsTrigger>)}</TabsList>
      <TabsContent value={status} className="pt-2">
        {groups.map(group => {
          const items = visible.filter(entry => group === "mcp" ? entry.kind === "mcp" || entry.kind === "registry" : entry.kind === group);
          return items.length > 0 && <section key={group} aria-label={t(`connectors.${group}`)} className="pb-5"><h2 className="border-b border-border py-3 text-xs font-semibold text-muted-foreground">{t(`connectors.${group}`)}</h2><ul className="divide-y divide-border">{items.map(entry => <ConnectorListItem key={entry.id} entry={entry} onSelect={onSelect} />)}</ul></section>;
        })}
        {!visible.length && <PageState kind={loading ? "loading" : "empty"} title={loading ? t("common.loading") : t("connectors.empty")} description={!loading && t("connectors.emptyHelp")} action={!loading && <Button variant="outline" onClick={onClear}>{t("catalog.connectorsPage.clearFilters")}</Button>} />}
      </TabsContent>
    </Tabs>
  </div>;
}

function ConnectorListItem({ entry, onSelect }: { entry: ConnectorEntry; onSelect: (id: string) => void }) {
  const { t } = useI18n(); const labels = useConnectorLabels(); const drafts = useConnectorDrafts();
  const version = entry.kind === "mcp" || entry.kind === "registry" ? "current" : "";
  const environment = entry.kind === "mcp" || entry.kind === "registry" ? "default" : "";
  const dirty = drafts.dirty(connectorDraftKey(entry.kind, entry.id, version, environment));
  const manage = matchesConnectorStatus(entry.status, "usable");
  const workspaceShared = entry.kind === "model" && Boolean(entry.credential?.configured && !entry.credential.needsReauthorization && entry.credential.source === "workspace");
  const summary = entry.kind === "enterprise" ? t("connectors.personal.enterpriseUsage") : entry.description;
  return <li className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-5 py-4" data-slot="connector-list-item">
    <div className="flex min-w-0 items-center gap-3"><ConnectorLogo entry={entry} /><div className="min-w-0"><h3 className="truncate text-sm font-semibold">{entry.name}</h3>{summary && <p className="mt-1 truncate text-xs text-muted-foreground">{summary}</p>}<p className="mt-1 truncate text-xs text-muted-foreground">{labels.publisher(entry) || labels.method(entry)}{dirty && ` · ${t("connectors.draft")}`}</p></div></div>
    <ConnectorStatusLabel status={entry.status} oauth={labels.method(entry) === t("connectors.oauth")} workspaceShared={workspaceShared} />
    <Button variant="outline" size="sm" aria-label={t(manage ? "connectors.manageNamed" : "connectors.configureNamed", { name: entry.name })} onClick={() => onSelect(entry.id)}>{t(manage ? "connectors.manage" : "connectors.configure")}</Button>
  </li>;
}
