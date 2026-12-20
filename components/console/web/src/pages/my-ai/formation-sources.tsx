import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { CatalogPagination } from "../../components/catalog-pagination";
import { PageCount, PageSection, PageState } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { Checkbox } from "../../components/ui/checkbox";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import type { Translator } from "../../lib/i18n";
import { useI18n } from "../../components/use-i18n";
import { colleagueFailure, colleagueQueryKey, type ColleagueApi, type ColleagueScope, type FormationSource } from "../../store/colleague-store";

export const formationSourceKey = (source: Pick<FormationSource, "employeeId" | "entryId">) => `${source.employeeId}/${source.entryId}`;

export function formationSourceAvailability(source: FormationSource, t: Translator) {
    if (source.available) return t("formationFlow.available");
    const reasons = {
      revision_changed: "formationFlow.sourceChanged",
      needs_validation: "formationFlow.needs_validation",
      excluded: "formationFlow.excluded",
      counterexample: "formationFlow.counterexample",
      scope_not_reusable: "formationFlow.scope_not_reusable",
    } as const;
    return t(reasons[source.unavailableReason as keyof typeof reasons] ?? "formationFlow.unavailableSource");
  }

export function FormationSources({ scope, api, selected, onChange, disabled }: {
  scope: ColleagueScope;
  api: ColleagueApi;
  selected: FormationSource[];
  onChange: (sources: FormationSource[]) => void;
  disabled: boolean;
}) {
  const { t } = useI18n();
  const [page, setPage] = useState(1);
  const [size, setSize] = useState(10);
  const query = useQuery({
    queryKey: colleagueQueryKey(scope, "formation-sources", page, size),
    queryFn: ({ signal }) => api.formationSources!({ ...scope, page, size }, signal),
    enabled: Boolean(api.formationSources),
    retry: false,
  });
  const selectedKeys = new Set(selected.map(formationSourceKey));
  function toggle(source: FormationSource, checked: boolean) {
    if (checked) onChange([...selected, source]);
    else onChange(selected.filter(value => formationSourceKey(value) !== formationSourceKey(source)));
  }
  return <PageSection title={t("formationFlow.sources")} description={t("formationFlow.sourcesHint")}>
    <PageCount>{t("formationFlow.selected", { count: selected.length })}</PageCount>
    {selected.length > 0 && <ul className="mb-4 flex flex-wrap gap-2" aria-label={t("formationFlow.selected", { count: selected.length })}>
      {selected.map(source => <li key={formationSourceKey(source)}><Button type="button" variant="outline" size="sm" disabled={disabled} aria-label={t("formationFlow.remove", { title: source.title })} onClick={() => toggle(source, false)}>{source.title} ×</Button></li>)}
    </ul>}
    {!api.formationSources ? <PageState kind="error" title={t("formationFlow.unavailable")} /> : query.isPending ? <PageState kind="loading" title={t("formationFlow.loading")} /> : query.isError ? <PageState kind="error" title={t("formationFlow.loadSourcesFailed")} description={colleagueFailure(query.error, t)} action={<Button type="button" variant="outline" onClick={() => void query.refetch()}>{t("formationFlow.reload")}</Button>} /> : !query.data?.items.length ? <PageState kind="empty" title={t("formationFlow.noSources")} description={t("formationFlow.noSourcesHint")} /> : <>
      <Table aria-label={t("formationFlow.sources")}>
        <TableHeader><TableRow><TableHead>{t("formationFlow.select", { title: "" })}</TableHead><TableHead>{t("formationFlow.sourceTitle")}</TableHead><TableHead>{t("formationFlow.sourceEmployee")}</TableHead><TableHead>{t("formationFlow.sourceState")}</TableHead></TableRow></TableHeader>
        <TableBody>{query.data.items.map(source => {
          const checked = selectedKeys.has(formationSourceKey(source));
          return <TableRow key={formationSourceKey(source)} data-state={checked ? "selected" : undefined}>
            <TableCell><Checkbox aria-label={t("formationFlow.select", { title: source.title })} checked={checked} disabled={disabled || !source.available || (!checked && selected.length >= 64)} onCheckedChange={value => toggle(source, value === true)} /></TableCell>
            <TableCell className="min-w-60 whitespace-normal text-xs"><strong className="font-medium">{source.title}</strong><p className="mt-1 text-muted-foreground">{t("formationFlow.sourceVersion", { revision: source.revision })} · {t(source.projectId ? "formationFlow.projectScope" : source.workspaceId ? "formationFlow.workspaceScope" : "formationFlow.personalScope")}{source.projectId ? ` · ${source.projectId}` : ""}</p><p className="mt-1 max-w-2xl break-words text-muted-foreground">{source.content}</p></TableCell>
            <TableCell className="whitespace-normal text-xs">{source.employeeName}</TableCell>
            <TableCell className="max-w-48 whitespace-normal text-xs text-muted-foreground">{formationSourceAvailability(source, t)}</TableCell>
          </TableRow>;
        })}</TableBody>
      </Table>
    </>}
    {query.data && query.data.total > 0 && <CatalogPagination total={query.data.total} page={page} pageSize={size} onPageChange={setPage} onPageSizeChange={value => { setSize(value); setPage(1); }} />}
  </PageSection>;
}
