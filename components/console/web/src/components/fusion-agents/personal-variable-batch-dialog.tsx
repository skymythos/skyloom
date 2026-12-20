import { useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { Eye, EyeOff, Plus, Trash2 } from "lucide-react";
import type { EnvironmentVariableDraft } from "../../lib/environment-config-api";
import { newEnvironmentVariable } from "../../lib/environment-variable-draft";
import { EnvironmentVariableSaveError } from "../../lib/environment-variable-save";
import { formatTranslatedError } from "../../lib/i18n-errors";
import { batchValue, newBatchRows, validateBatch, type BatchErrors } from "../../lib/personal-variable-batch";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { PageFormField, PageFormGrid } from "../product/page";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Dialog } from "../ui/dialog";
import { Input } from "../ui/input";
import { SaveButton } from "../ui/save-button";
import { useI18n } from "../use-i18n";

type Props = { open: boolean; onClose: () => void; existingKeys: string[]; onSave: (drafts: EnvironmentVariableDraft[]) => Promise<unknown> };

export function PersonalVariableBatchDialog({ open, onClose, existingKeys, onSave }: Props) {
  const { t } = useI18n();
  const [rows, setRows] = useState(newBatchRows);
  const [errors, setErrors] = useState<BatchErrors>({});
  const [message, setMessage] = useState("");
  const [written, setWritten] = useState<string[]>([]);
  const formRef = useRef<HTMLFormElement>(null);
  const save = useSettingsMutation({ mutationFn: onSave, meta: { feedback: { error: "inline" } } });
  const reset = () => { setRows(newBatchRows()); setErrors({}); setMessage(""); setWritten([]); };
  const close = () => { if (!save.isPending) { reset(); onClose(); } };
  const addRow = () => {
    const row = newEnvironmentVariable();
    setRows((current) => [...current, row]);
    requestAnimationFrame(() => formRef.current?.querySelector<HTMLInputElement>(`[data-row-id="${row.rowId}"][data-field="key"]`)?.focus());
  };
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (save.isPending) return;
    const result = validateBatch(rows, [...existingKeys, ...written]);
    setErrors(result.errors);
    setMessage("");
    if (!result.drafts.length) { setMessage(t("personalEnvironment.batch.empty")); formRef.current?.querySelector<HTMLInputElement>("input")?.focus(); return; }
    if (Object.keys(result.errors).length) {
      const first = rows.find((row) => result.errors[row.rowId]);
      const field = first && (result.errors[first.rowId].key ? "key" : "value");
      formRef.current?.querySelector<HTMLInputElement>(`[data-row-id="${first?.rowId}"][data-field="${field}"]`)?.focus();
      return;
    }
    try {
      await save.mutateAsync(result.drafts);
      reset();
      onClose();
    } catch (error) {
      if (error instanceof EnvironmentVariableSaveError && error.written.length) {
        const keys = error.written.map((variable) => variable.key);
        setWritten((previous) => [...new Set([...previous, ...keys])]);
        setRows((previous) => { const remaining = previous.filter((row) => !keys.includes(row.key.trim().toUpperCase())); return remaining.length ? remaining : [newEnvironmentVariable()]; });
      } else setMessage(formatTranslatedError(t, error, "personalEnvironment.batch.failed"));
    }
  };
  return <Dialog open={open} title={t("personalEnvironment.batch.title")} busy={save.isPending} closeDisabled={save.isPending} onClose={close}
    className="w-full max-w-3xl" footer={<><Button type="button" variant="outline" disabled={save.isPending} onClick={close}>{t("common.cancel")}</Button><SaveButton form="personal-variable-batch" pending={save.isPending} /></>}>
    <p className="mb-4 text-sm text-muted-foreground">{t("personalEnvironment.batch.description")}</p>
    <form id="personal-variable-batch" ref={formRef} onSubmit={submit} onKeyDown={submitOnEnter} noValidate className="grid gap-4">
      {written.length > 0 && <p role="status" className="text-sm text-foreground">{t("personalEnvironment.batch.partial", { keys: written.join(", ") })}</p>}
      {message && <p role="alert" className="text-sm text-destructive">{message}</p>}
      {rows.map((row, index) => <BatchRow key={row.rowId} row={row} index={index} issue={errors[row.rowId]} pending={save.isPending} canRemove={rows.length > 1}
        onChange={(next) => { setRows((current) => current.map((item) => item.rowId === row.rowId ? next : item)); setErrors((current) => { const updated = { ...current }; delete updated[row.rowId]; return updated; }); }}
        onRemove={() => setRows((current) => current.filter((item) => item.rowId !== row.rowId))} />)}
      <div><Button type="button" variant="outline" size="sm" disabled={save.isPending} onClick={addRow}><Plus />{t("personalEnvironment.batch.add")}</Button></div>
    </form>
  </Dialog>;
}

function submitOnEnter(event: KeyboardEvent<HTMLFormElement>) {
  if (event.key !== "Enter" || event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229 || !(event.target instanceof HTMLInputElement)) return;
  event.preventDefault();
  event.currentTarget.requestSubmit();
}

function errorAttributes(id: string, issue: string | undefined) {
  return { "aria-invalid": !!issue, "aria-describedby": issue ? `${id}-error` : undefined };
}

type RowProps = { row: EnvironmentVariableDraft; index: number; issue?: BatchErrors[string]; pending: boolean; canRemove: boolean; onChange: (row: EnvironmentVariableDraft) => void; onRemove: () => void };
function BatchRow({ row, index, issue, pending, canRemove, onChange, onRemove }: RowProps) {
  const { t } = useI18n();
  const [visible, setVisible] = useState(false);
  const number = index + 1;
  const keyId = `batch-key-${row.rowId}`;
  const valueId = `batch-value-${row.rowId}`;
  return <div className="@container grid gap-2 border-b border-border pb-4">
    <PageFormGrid columns={2}>
      <PageFormField label={t("personalEnvironment.batch.key")} htmlFor={keyId}>
        <Input id={keyId} aria-label={t("personalEnvironment.batch.rowKey", { row: number })} data-row-id={row.rowId} data-field="key" {...errorAttributes(keyId, issue?.key)} disabled={pending} value={row.key} autoComplete="off" onChange={(event) => onChange({ ...row, key: event.target.value.toUpperCase() })} />
        {issue?.key && <p id={`${keyId}-error`} className="text-xs text-destructive">{t(`personalEnvironment.batch.${issue.key}`)}</p>}
      </PageFormField>
      <PageFormField label={t("personalEnvironment.batch.value")} htmlFor={valueId}>
        <div className="flex gap-2"><Input id={valueId} aria-label={t("personalEnvironment.batch.rowValue", { row: number })} data-row-id={row.rowId} data-field="value" {...errorAttributes(valueId, issue?.value)} disabled={pending} type="text" className={row.secret && !visible ? "[-webkit-text-security:disc]" : ""} autoComplete="off" data-1p-ignore data-lpignore="true" spellCheck={false} value={batchValue(row)} onChange={(event) => onChange({ ...row, binding: { kind: "literal", value: event.target.value } })} />
          {row.secret && <Button type="button" variant="outline" size="icon" disabled={pending} aria-label={t(visible ? "personalEnvironment.batch.hide" : "personalEnvironment.batch.show", { row: number })} aria-pressed={visible} onClick={() => setVisible(!visible)}>{visible ? <EyeOff /> : <Eye />}</Button>}
        </div>
        {issue?.value && <p id={`${valueId}-error`} className="text-xs text-destructive">{t(`personalEnvironment.batch.${issue.value}`)}</p>}
      </PageFormField>
    </PageFormGrid>
    <div className="flex items-center justify-between"><label className="flex items-center gap-2 text-xs"><Checkbox aria-label={t("personalEnvironment.batch.rowSecret", { row: number })} disabled={pending} checked={row.secret} onCheckedChange={(checked) => { setVisible(false); onChange({ ...row, secret: checked === true }); }} />{t("personalEnvironment.batch.secret")}</label>
      <Button type="button" variant="ghost" size="icon" disabled={pending || !canRemove} aria-label={t("personalEnvironment.batch.remove", { row: number })} onClick={onRemove}><Trash2 /></Button></div>
  </div>;
}
