import { Link } from "react-router-dom";
import { ArrowUpRight, Trash2 } from "lucide-react";
import { beginPersonalValueEdit, PersonalEnvironmentValue } from "../components/fusion-agents/personal-environment-value";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../components/ui/table";
import { useI18n } from "../components/use-i18n";
import type { EnvironmentVariable } from "../lib/environment-config-api";
import { personalMCPConnectorPath, type PersonalMCPRequirement } from "../lib/personal-environment-requirements";
import type { PersonalEnvironmentEditor } from "../lib/use-personal-environment-variables";

export function PersonalEnvironmentTable({ keys, groups, variables, editor, workspaceId, onDelete }: {
  keys: string[]; groups: PersonalMCPRequirement[]; variables: EnvironmentVariable[]; editor: PersonalEnvironmentEditor;
  workspaceId: string; onDelete: (variable: EnvironmentVariable) => void;
}) {
  const { t } = useI18n();
  return <Table className="w-full text-xs"><TableHeader><TableRow><TableHead className="w-72">{t("agents.environments.values.keyLabel")}</TableHead><TableHead>{t("personalEnvironment.value")}</TableHead><TableHead className="w-52">{t("environment.bindings.usedBy")}</TableHead><TableHead className="w-28 text-right">{t("personalEnvironment.actions")}</TableHead></TableRow></TableHeader><TableBody>
    {keys.map(key => {
      const saved = variables.find(variable => variable.key === key);
      const owners = groups.filter(group => group.variables.some(variable => variable.key === key));
      const field = owners.flatMap(group => group.variables).find(variable => variable.key === key);
      const dirty = editor.dirtyKeys.includes(key);
      const draft = editor.get(key, field?.secret);
      const editing = Boolean(editor.drafts[key]);
      return <TableRow key={key}><TableCell className="whitespace-normal align-top py-4"><code className="block break-all font-mono text-xs font-medium text-foreground">{key}</code><div className="mt-2"><Badge tone={dirty ? "info" : saved?.resolution.status === "resolved" ? "muted" : "warning"}>{t(dirty ? "personalEnvironment.dirty" : saved?.resolution.status === "resolved" ? "environment.bindings.ready" : "personalEnvironment.missing")}</Badge></div></TableCell>
        <TableCell className="min-w-64 whitespace-normal align-top py-3.5"><PersonalEnvironmentValue inlineEditAction={false} draft={draft} saved={saved} editing={editing} pending={editor.pending} onChange={next => editor.change(key, next)} onCancel={() => editor.change(key)} /></TableCell>
        <TableCell className="max-w-52 whitespace-normal align-top py-4">{owners.length ? <div className="flex flex-col items-start gap-1.5">{owners.map(owner => <Button asChild key={owner.id} variant="link" size="inline" className="max-w-full justify-start text-xs text-console-action"><Link to={personalMCPConnectorPath(workspaceId, owner.id)} title={owner.name}><span className="truncate">{owner.name}</span><ArrowUpRight className="size-3 shrink-0" aria-hidden="true" /></Link></Button>)}</div> : <span className="text-muted-foreground">{t("personalEnvironment.unused")}</span>}</TableCell>
        <TableCell className="align-top py-3.5 text-right"><div className="inline-flex items-center justify-end gap-1">{saved && saved.resolution.status === "resolved" && (!editing ? <Button type="button" variant="ghost" size="xs" className="text-console-action" disabled={editor.pending} onClick={() => editor.change(key, beginPersonalValueEdit(draft, saved))}>{t("personalEnvironment.edit")}</Button> : <Button type="button" variant="ghost" size="xs" disabled={editor.pending} onClick={() => editor.change(key)}>{t("personalEnvironment.cancel")}</Button>)}{saved && <Button type="button" variant="ghost" size="icon" className="size-7 text-muted-foreground hover:text-destructive" disabled={editor.pending} aria-label={t("personalEnvironment.delete", { key })} onClick={() => onDelete(saved)}><Trash2 className="size-3.5" /></Button>}</div></TableCell>
      </TableRow>;
    })}
  </TableBody></Table>;
}
