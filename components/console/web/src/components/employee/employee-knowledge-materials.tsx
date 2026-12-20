import { useState } from "react";
import { createRequestId } from "../../lib/request-id";
import { useQuery } from "@tanstack/react-query";
import { listAccessibleKnowledgeBases, listKnowledgeDocuments } from "../../lib/http-api";
import type { ColleagueScope } from "../../store/colleague-store";
import type { EmployeeMaterial } from "../../lib/employee-materials";
import { useI18n } from "../use-i18n";
import { Checkbox } from "../ui/checkbox";
import { Input } from "../ui/input";
import { SelectControl } from "../ui/select";
import { Button } from "../ui/button";

/** 目录来自真实授权接口；跨知识库勾选保留，培养时由服务端重新读取授权正文。 */
export function EmployeeKnowledgeMaterials({ scope, selected, existing = [], onToggle }: {
  scope: ColleagueScope;
  selected: EmployeeMaterial[];
  existing?: EmployeeMaterial[];
  onToggle: (material: EmployeeMaterial, checked: boolean) => void;
}) {
  const { t } = useI18n();
  const [search, setSearch] = useState("");
  const [documentSearch, setDocumentSearch] = useState("");
  const [baseId, setBaseId] = useState("");
  const bases = useQuery({ queryKey: ["employee-material-bases", scope.ownerId, scope.workspaceId], queryFn: () => listAccessibleKnowledgeBases(scope.workspaceId), retry: false });
  const active = bases.data?.filter(base => base.status === "active") ?? [];
  const filtered = active.filter(base => `${base.name} ${base.description ?? ""}`.toLowerCase().includes(search.toLowerCase()));
  const chosen = active.find(base => base.id === baseId);
  const documents = useQuery({ queryKey: ["employee-material-documents", scope.ownerId, scope.workspaceId, chosen?.id], queryFn: () => listKnowledgeDocuments(chosen!.id), enabled: Boolean(chosen), retry: false });
  const matching = documents.data?.filter(item => item.kind === "document" && item.title.toLowerCase().includes(documentSearch.toLowerCase())) ?? [];
  return <div className="grid min-w-0 gap-4">
    <p className="text-sm text-muted-foreground">{t("employee.cultivation.knowledgeHint")}</p>
    <Input aria-label={t("employee.cultivation.searchKnowledge")} placeholder={t("employee.cultivation.searchKnowledge")} value={search} onChange={event => setSearch(event.target.value)} />
    {bases.isPending ? <p role="status" className="text-sm">{t("employee.cultivation.loading")}</p> : bases.isError ? <MaterialCatalogError onRetry={() => void bases.refetch()} /> : <>
      {!filtered.length && <p className="text-sm text-muted-foreground">{t("employee.cultivation.noKnowledge")}</p>}
      <SelectControl ariaLabel={t("employee.cultivation.chooseKnowledge")} placeholder={t("employee.cultivation.chooseKnowledge")} value={chosen?.id ?? ""} options={[...new Map([...(chosen ? [chosen] : []), ...filtered].map(base => [base.id, { value: base.id, label: base.name }])).values()]} onChange={value => { setBaseId(value); setDocumentSearch(""); }} />
    </>}
    {chosen && <>
      <Input aria-label={t("employee.cultivation.searchDocuments")} placeholder={t("employee.cultivation.searchDocuments")} value={documentSearch} onChange={event => setDocumentSearch(event.target.value)} />
      {documents.isPending ? <p role="status" className="text-sm">{t("employee.cultivation.loading")}</p> : documents.isError ? <MaterialCatalogError onRetry={() => void documents.refetch()} /> : <div className="grid max-h-64 gap-3 overflow-y-auto">
        {!matching.length && <p className="text-sm text-muted-foreground">{t("employee.cultivation.noDocuments")}</p>}
        {matching.map(document => <label key={document.id} className="flex min-w-0 items-start gap-3 rounded-xl bg-surface-subtle p-3 text-sm">
          <Checkbox aria-label={document.title} checked={[...existing, ...selected].some(item => item.kind === "knowledge" && item.knowledgeBaseId === chosen.id && item.documentId === document.id)} disabled={existing.some(item => item.kind === "knowledge" && item.knowledgeBaseId === chosen.id && item.documentId === document.id)} onCheckedChange={checked => onToggle({ id: createRequestId(), kind: "knowledge", name: `${chosen.name} / ${document.title}`, knowledgeBaseId: chosen.id, documentId: document.id }, checked === true)} />
          <span className="min-w-0 break-words">{document.title}</span>
        </label>)}
      </div>}
    </>}
  </div>;
}

function MaterialCatalogError({ onRetry }: { onRetry: () => void }) {
  const { t } = useI18n();
  return <div role="alert" className="flex items-center gap-3 text-sm text-destructive">{t("employee.cultivation.failed")}<Button type="button" variant="outline" size="sm" onClick={onRetry}>{t("employee.cultivation.refresh")}</Button></div>;
}
