import { useState } from "react";
import { colleagueFailure } from "../../store/colleague-store";
import { cultivationReason, type EmployeeCapabilityChange } from "../../lib/employee-cultivation";
import { LocalizedError } from "../../lib/i18n-errors";
import { useI18n } from "../use-i18n";
import { PageFormField } from "../product/page";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Dialog } from "../ui/dialog";
import { DisclosureRoot, DisclosureTrigger, DisclosureContent } from "../ui/disclosure";
import { Input } from "../ui/input";
import { Textarea } from "../ui/textarea";
import { SaveButton } from "../ui/save-button";
import { Badge } from "../ui/badge";

type Props = { changes: EmployeeCapabilityChange[]; busy: boolean; sourceNames?: Record<string, string>; onChange: (changes: EmployeeCapabilityChange[]) => Promise<void> };

export function EmployeeCapabilityChanges({ changes, busy, sourceNames = {}, onChange }: Props) {
  const { t } = useI18n();
  const [editing, setEditing] = useState<EmployeeCapabilityChange>();
  const replace = async (change: EmployeeCapabilityChange) => {
    if (!changes.some(item => item.id === change.id)) throw new LocalizedError("employee.cultivation.changeRemoved");
    await onChange(changes.map(item => item.id === change.id ? change : item));
  };
  return <div className="grid min-w-0 gap-5">
    {changes.map(change => <article key={change.id} aria-label={change.title} className="grid min-w-0 gap-4 rounded-xl bg-surface-subtle p-5">
      <div className="flex min-w-0 flex-wrap items-start gap-3">
        <Checkbox aria-label={t("employee.cultivation.select", { name: change.title })} checked={change.selected} disabled={busy} onCheckedChange={checked => { void replace({ ...change, selected: checked === true }).catch(() => {}); }} />
        <div className="grid min-w-0 flex-1 gap-2"><h3 className="break-words text-sm font-semibold">{change.title}</h3><p className="text-sm text-muted-foreground">{t(change.target === "role" ? "employee.cultivation.role" : "employee.cultivation.skill")}</p></div>
        <Badge tone={change.verified ? "success" : "muted"}>{t(change.verified ? "employee.cultivation.checked" : "employee.cultivation.unchecked")}</Badge>
        {!change.skill && <Button variant="outline" size="sm" disabled={busy} onClick={() => setEditing(change)}>{t("employee.cultivation.edit")}</Button>}
      </div>
      {change.skill ? <p className="break-words text-sm">{t(change.remove ? "employee.cultivation.removeSkill" : "employee.cultivation.addSkill")} · {change.skill.name} · {change.skill.version}</p> : <p className="line-clamp-3 whitespace-pre-wrap break-words text-sm leading-7">{change.after}</p>}
      {!!change.validationErrors?.length && <ul className="grid gap-1 text-sm text-destructive">{change.validationErrors.map(error => <li key={error}>{cultivationReason(error, t, "employee.cultivation.checkFailed")}</li>)}</ul>}
      <ChangeSources sources={change.sources} names={sourceNames} />
      <CapabilityDifference change={change} />
    </article>)}
    {editing && <EmployeeCapabilityEditor key={editing.id} change={editing} busy={busy} onClose={() => setEditing(undefined)} onSave={async change => { await replace(change); setEditing(undefined); }} />}
  </div>;
}

function ChangeSources({ sources, names }: { sources: string[]; names: Record<string, string> }) {
  const labels = sources.flatMap(id => Object.hasOwn(names, id) ? [names[id]] : []);
  return labels.length ? <p className="break-words text-xs text-muted-foreground">{labels.join(" · ")}</p> : null;
}

function CapabilityDifference({ change }: { change: EmployeeCapabilityChange }) {
  const { t } = useI18n();
  return <DisclosureRoot className="min-w-0"><DisclosureTrigger asChild><Button variant="ghost" className="justify-start px-0">{t("employee.cultivation.difference")}</Button></DisclosureTrigger><DisclosureContent className="pt-3"><div className="grid min-w-0 gap-5"><div><h4 className="mb-2 text-sm font-semibold">{t("employee.cultivation.before")}</h4><pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words font-sans text-sm leading-7">{change.before || t("employee.cultivation.newSkill")}</pre></div><div><h4 className="mb-2 text-sm font-semibold">{t("employee.cultivation.after")}</h4><pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words font-sans text-sm leading-7">{change.after}</pre></div></div></DisclosureContent></DisclosureRoot>;
}

/** 编辑仅产生未检查的草稿；服务端仍负责清除检查标记并核对当前基础。 */
function EmployeeCapabilityEditor({ change, busy, tools = [], onSave, onClose }: {
  change: EmployeeCapabilityChange;
  busy: boolean;
  tools?: string[];
  onSave: (change: EmployeeCapabilityChange) => Promise<void>;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [title, setTitle] = useState(change.title);
  const [after, setAfter] = useState(change.after);
  const [selectedTools, setTools] = useState(change.tools ?? []);
  const [error, setError] = useState<unknown>();
  async function save() {
    setError(undefined);
    try { await onSave({ ...change, title: title.trim(), after, tools: selectedTools, verified: false, validationErrors: [] }); }
    catch (failure) { setError(failure); }
  }
  return <Dialog open title={t("employee.cultivation.editTitle")} className="w-[min(48rem,calc(100vw-2rem))]" onClose={onClose} busy={busy} closeDisabled={busy} footer={<><Button type="button" variant="ghost" disabled={busy} onClick={onClose}>{t("employee.cultivation.cancel")}</Button><SaveButton type="button" pending={busy} disabled={!title.trim() || !after.trim()} onClick={() => void save()}>{t("employee.cultivation.saveChange")}</SaveButton></>}>
    {error !== undefined && <p role="alert" className="mb-3 text-sm text-destructive">{colleagueFailure(error, t)}</p>}
    <div className="grid gap-5"><PageFormField label={t("employee.cultivation.changeName")} htmlFor="employee-change-title"><Input id="employee-change-title" value={title} maxLength={120} disabled={busy} onChange={event => setTitle(event.target.value)} /></PageFormField><PageFormField label={t("employee.cultivation.changeContent")} htmlFor="employee-change-content"><Textarea id="employee-change-content" rows={12} value={after} maxLength={65536} disabled={busy} onChange={event => setAfter(event.target.value)} /></PageFormField>{change.target === "skill" && tools.length > 0 && <div className="grid gap-3">{tools.map(tool => <label key={tool} className="flex items-center gap-3 text-sm"><Checkbox aria-label={tool} checked={selectedTools.includes(tool)} disabled={busy} onCheckedChange={checked => setTools(value => checked ? [...value, tool] : value.filter(item => item !== tool))} />{tool}</label>)}</div>}</div>
  </Dialog>;
}
