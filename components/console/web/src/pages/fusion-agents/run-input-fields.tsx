import { lazy, Suspense, useState } from "react";
import { MoreHorizontal } from "lucide-react";
import { PageSection } from "../../components/product/page";
import { Button } from "../../components/ui/button";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "../../components/ui/dropdown-menu";
import { Skeleton } from "../../components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../../components/ui/tabs";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../../components/ui/table";
import { Textarea } from "../../components/ui/textarea";
import { useI18n } from "../../components/use-i18n";
import { useConsolePreferences } from "../../components/console-preferences";
import type { FieldSpec } from "../../lib/fusion-agents/contract";
import { inputRows, jsonInputs, tableInputs, validInputs, type InputIssue, type InputRows, type InputValidation } from "../../lib/fusion-agents/run-inputs";

const JsonEditor = lazy(() => import("../../components/monaco-file-viewer").then((module) => ({ default: module.MonacoFileViewer })));

function InputError({ issue, id }: { issue?: InputIssue; id?: string }) {
  const { t } = useI18n();
  return issue ? <p id={id} role="alert" className="text-xs text-destructive">{t(issue.key, issue.values)}</p> : null;
}

function InputTable({ fields, rows, errors, onChange, disabled }: { fields: FieldSpec[]; rows: InputRows; errors: InputValidation["errors"]; onChange: (rows: InputRows) => void; disabled: boolean }) {
  const { t } = useI18n();
  const change = (name: string, value: string) => onChange({ ...rows, [name]: value });
  return <Table aria-label={t("automation.run.parameters")} className="text-xs">
    <TableHeader><TableRow><TableHead className="w-56">{t("automation.run.parameter")}</TableHead><TableHead>{t("automation.run.value")}</TableHead></TableRow></TableHeader>
    <TableBody>{fields.map((field) => {
      const errorId = `run-input-error-${field.name}`;
      const props = { id: `run-input-${field.name}`, "aria-label": field.name, "aria-invalid": errors.has(field.name), "aria-describedby": errors.has(field.name) ? errorId : undefined, value: Object.hasOwn(rows, field.name) ? rows[field.name] : "", disabled };
      return <TableRow key={field.name}>
        <TableCell><label htmlFor={props.id} className="font-mono">{field.name}</label></TableCell>
        <TableCell className="min-w-56"><div className="grid gap-1.5">
          <Textarea {...props} rows={2} className="min-h-16 font-mono text-xs" onChange={(event) => change(field.name, event.target.value)} />
          <InputError id={errorId} issue={errors.get(field.name)} />
        </div></TableCell>
      </TableRow>;
    })}</TableBody>
  </Table>;
}

export type RunInputDraft = { mode: "table" | "json"; rows: InputRows; raw: string };

export function RunInputFields({ fields, draft, validation, reveal, disabled, onChange }: { fields: FieldSpec[]; draft: RunInputDraft; validation: InputValidation; reveal: boolean; disabled: boolean; onChange: (draft: RunInputDraft) => void }) {
  const { t } = useI18n();
  const { resolvedTheme } = useConsolePreferences();
  const [switchError, setSwitchError] = useState(false);
  const showErrors = reveal || switchError;
  const errors = showErrors ? validation.errors : new Map();
  const switchMode = (mode: string) => {
    if (!validInputs(validation)) { setSwitchError(true); return; }
    setSwitchError(false);
    onChange(mode === "json" ? { ...draft, mode, raw: JSON.stringify(validation.values, null, 2) } : { ...draft, mode: "table", rows: inputRows(fields, validation.values) });
  };
  return <Tabs value={draft.mode} onValueChange={switchMode} className="min-w-0"><PageSection variant="plain">
    <div className="mb-3 flex items-center justify-between gap-3">
      <TabsList variant="underline" aria-label={t("automation.run.mode")}><TabsTrigger variant="underline" value="table" disabled={disabled}>{t("automation.run.table")}</TabsTrigger><TabsTrigger variant="underline" value="json" disabled={disabled}>{t("automation.run.json")}</TabsTrigger></TabsList>
      <DropdownMenu><DropdownMenuTrigger asChild><Button variant="ghost" size="icon" aria-label={t("automation.run.operations")} disabled={disabled}><MoreHorizontal aria-hidden="true" /></Button></DropdownMenuTrigger><DropdownMenuContent align="end">
        <DropdownMenuItem onSelect={() => { setSwitchError(false); onChange({ mode: draft.mode, rows: inputRows(fields), raw: "{}" }); }}>{t("automation.run.clear")}</DropdownMenuItem>
        {draft.mode === "json" && <DropdownMenuItem disabled={!validInputs(jsonInputs(fields, draft.raw))} onSelect={() => onChange({ ...draft, raw: JSON.stringify(validation.values, null, 2) })}>{t("automation.run.format")}</DropdownMenuItem>}
      </DropdownMenuContent></DropdownMenu>
    </div>
    <TabsContent value="table">{fields.length ? <InputTable fields={fields} rows={draft.rows} errors={errors} disabled={disabled} onChange={(rows) => onChange({ ...draft, rows })} /> : <p className="py-6 text-xs text-muted-foreground">{t("automation.run.empty")}</p>}</TabsContent>
    <TabsContent value="json"><div className="h-64 min-w-0 overflow-hidden rounded-md border border-border"><Suspense fallback={<Skeleton className="h-full" />}><JsonEditor path="automation-inputs.json" language="json" value={draft.raw} theme={resolvedTheme} onChange={disabled ? undefined : (raw) => onChange({ ...draft, raw })} /></Suspense></div>{[...errors].map(([name, issue]) => <InputError key={name} issue={issue} />)}</TabsContent>
    {showErrors && validation.issue && <div className="mt-3"><InputError issue={validation.issue} /></div>}
  </PageSection></Tabs>;
}

export function validateDraft(fields: FieldSpec[], draft: RunInputDraft) {
  return draft.mode === "table" ? tableInputs(fields, draft.rows) : jsonInputs(fields, draft.raw);
}
