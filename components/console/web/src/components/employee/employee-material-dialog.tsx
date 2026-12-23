import { useEffect, useRef, useState } from "react";
import { createRequestId } from "../../lib/request-id";
import type { ColleagueScope } from "../../store/colleague-store";
import { employeeLarkMaterials, employeeMarkdownMaterial, employeeMaterialKey, mergeEmployeeMaterials, type EmployeeMaterial } from "../../lib/employee-materials";
import { colleagueFailure } from "../../store/colleague-store";
import { useI18n } from "../use-i18n";
import { PageFormField } from "../product/page";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { FileUpload } from "../ui/file-upload";
import { Input } from "../ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../ui/tabs";
import { Textarea } from "../ui/textarea";
import { EmployeeKnowledgeMaterials } from "./employee-knowledge-materials";

type Props = { scope: ColleagueScope; existing: EmployeeMaterial[]; onAdd: (materials: EmployeeMaterial[]) => Promise<void>; onClose: () => void };

/** 跨类别只装配本轮草稿，确认后交给父级持久化；读取失败和取消都不提交部分文件。 */
export function EmployeeMaterialDialog({ scope, existing, onAdd, onClose }: Props) {
  const { t } = useI18n();
  const [staged, setStaged] = useState<EmployeeMaterial[]>([]);
  const [error, setError] = useState<unknown>();
  const [reading, setReading] = useState(false);
  const [saving, setSaving] = useState(false);
  const alive = useRef(true);
  useEffect(() => { alive.current = true; return () => { alive.current = false; }; }, []);
  const stage = (additions: EmployeeMaterial[]) => {
    const merged = mergeEmployeeMaterials(existing, mergeEmployeeMaterials(staged, additions));
    const known = new Set(existing.map(employeeMaterialKey));
    setStaged(merged.filter(item => !known.has(employeeMaterialKey(item))));
    setError(undefined);
  };
  const attempt = (action: () => void) => { try { action(); } catch (failure) { setError(failure); } };
  async function readFiles(files: FileList | null) {
    if (!files?.length || reading) return;
    setReading(true); setError(undefined);
    try { const additions = await Promise.all(Array.from(files).map(employeeMarkdownMaterial)); if (alive.current) stage(additions); }
    catch (failure) { if (alive.current) setError(failure); }
    finally { if (alive.current) setReading(false); }
  }
  async function save() {
    if (!staged.length || saving || reading) return;
    setSaving(true); setError(undefined);
    try { await onAdd(staged); if (alive.current) onClose(); }
    catch (failure) { if (alive.current) setError(failure); }
    finally { if (alive.current) setSaving(false); }
  }
  return <Dialog open title={t("employee.cultivation.materialDialog")} className="w-[min(56rem,calc(100vw-2rem))]" busy={saving} closeDisabled={saving} onClose={onClose} footer={<><Button variant="ghost" disabled={saving} onClick={onClose}>{t("employee.cultivation.cancel")}</Button><Button disabled={!staged.length || reading || saving} onClick={() => void save()}>{t("employee.cultivation.addSelected", { count: staged.length })}</Button></>}>
    <div className="grid min-w-0 gap-5">
      <fieldset disabled={reading || saving} className="min-w-0">
        <Tabs defaultValue="markdown" orientation="vertical" className="grid min-w-0 grid-cols-[10rem_minmax(0,1fr)] gap-6">
          <TabsList variant="list" aria-label={t("employee.cultivation.materialSources")} className="self-start">{(["markdown", "lark", "knowledge"] as const).map(kind => <TabsTrigger key={kind} value={kind} variant="list">{t(`employee.cultivation.${kind}`)}</TabsTrigger>)}</TabsList>
          <div className="min-w-0"><TabsContent value="markdown"><MarkdownSource onFiles={readFiles} onStage={item => attempt(() => stage([item]))} /></TabsContent><TabsContent value="lark"><LarkSource onStage={input => attempt(() => stage(employeeLarkMaterials(input)))} /></TabsContent><TabsContent value="knowledge"><EmployeeKnowledgeMaterials scope={scope} selected={staged} existing={existing} onToggle={(item, checked) => checked ? attempt(() => stage([item])) : setStaged(value => value.filter(candidate => employeeMaterialKey(candidate) !== employeeMaterialKey(item)))} /></TabsContent></div>
        </Tabs>
      </fieldset>
      {reading && <p role="status" className="text-sm">{t("employee.cultivation.reading")}</p>}
      {error !== undefined && <p role="alert" className="text-sm text-destructive">{colleagueFailure(error, t)}</p>}
      <StagedMaterials materials={staged} disabled={reading || saving} onRemove={id => setStaged(value => value.filter(item => item.id !== id))} />
    </div>
  </Dialog>;
}

function MarkdownSource({ onFiles, onStage }: { onFiles: (files: FileList | null) => Promise<void>; onStage: (item: EmployeeMaterial) => void }) {
  const { t } = useI18n();
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  return <div className="grid gap-4">
    <FileUpload ariaLabel={t("employee.cultivation.upload")} title={t("employee.cultivation.upload")} description={t("employee.cultivation.uploadHint")} accept=".md,.markdown,.txt" multiple onFiles={onFiles} />
    <PageFormField label={t("employee.cultivation.pasteTitle")} htmlFor="employee-material-name"><Input id="employee-material-name" value={name} maxLength={120} onChange={event => setName(event.target.value)} /></PageFormField>
    <PageFormField label={t("employee.cultivation.pasteContent")} htmlFor="employee-material-content"><Textarea id="employee-material-content" rows={6} value={content} maxLength={1024 * 1024} onChange={event => setContent(event.target.value)} /></PageFormField>
    <Button type="button" variant="outline" disabled={!name.trim() || !content.trim()} onClick={() => { onStage({ id: createRequestId(), kind: "markdown", name: name.trim(), content }); }}>{t("employee.cultivation.stageText")}</Button>
  </div>;
}

function LarkSource({ onStage }: { onStage: (input: string) => void }) {
  const { t } = useI18n();
  const [links, setLinks] = useState("");
  return <div className="grid gap-4"><p className="text-sm text-muted-foreground">{t("employee.cultivation.larkHint")}</p><PageFormField label={t("employee.cultivation.larkUrls")} htmlFor="employee-material-links"><Textarea id="employee-material-links" rows={7} value={links} onChange={event => setLinks(event.target.value)} /></PageFormField><Button type="button" variant="outline" disabled={!links.trim()} onClick={() => onStage(links)}>{t("employee.cultivation.stageLinks")}</Button></div>;
}

function StagedMaterials({ materials, disabled, onRemove }: { materials: EmployeeMaterial[]; disabled: boolean; onRemove: (id: string) => void }) {
  const { t } = useI18n();
  if (!materials.length) return null;
  return <section className="grid gap-3" aria-label={t("employee.cultivation.staged", { count: materials.length })}><h3 className="text-sm font-semibold">{t("employee.cultivation.staged", { count: materials.length })}</h3><ul className="grid gap-2">{materials.map(item => <li key={item.id} className="flex min-w-0 items-center gap-3 rounded-xl bg-surface-subtle p-3 text-sm"><span className="min-w-0 flex-1 break-words">{item.name}</span><Button type="button" variant="ghost" size="sm" disabled={disabled} aria-label={t("employee.cultivation.removeMaterial", { name: item.name })} onClick={() => onRemove(item.id)}>{t("employee.cultivation.removeMaterial", { name: item.name })}</Button></li>)}</ul></section>;
}
