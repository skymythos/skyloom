import { useState } from "react";
import { Eye, EyeOff } from "lucide-react";
import { Button } from "../ui/button";
import { Checkbox } from "../ui/checkbox";
import { Input } from "../ui/input";
import { useI18n } from "../use-i18n";
import type { EnvironmentVariable, EnvironmentVariableBinding, EnvironmentVariableDraft } from "../../lib/environment-config-api";

type Props = {
  draft: EnvironmentVariableDraft; saved?: EnvironmentVariable; editing: boolean; pending: boolean;
  inlineEditAction?: boolean;
  onChange: (draft: EnvironmentVariableDraft) => void; onCancel: () => void;
};
export function personalValueInputId(key: string) { return `personal-value-${key}`; }
function literalValue(binding: EnvironmentVariableBinding) { return binding.kind === "literal" ? binding.value ?? "" : ""; }
export function beginPersonalValueEdit(draft: EnvironmentVariableDraft, saved: EnvironmentVariable): EnvironmentVariableDraft {
  return { ...draft, binding: { kind: "literal", value: literalValue(saved.binding) } };
}

/** 环境入口只编辑实际值，存量引用在显式输入替换前保持原样。 */
export function PersonalEnvironmentValue(props: Props) {
  const { saved, editing } = props;
  if (saved && !editing && saved.resolution.status === "resolved") return <SavedPersonalEnvironmentValue {...props} saved={saved} />;
  return <PersonalEnvironmentValueEditor {...props} />;
}
function SavedPersonalEnvironmentValue({ draft, saved, pending, inlineEditAction = true, onChange }: Props & { saved: EnvironmentVariable }) {
  const { t } = useI18n();
  const isMasked = saved.secret || saved.binding.kind === "envRef";
  const value = isMasked ? "••••••••••••" : literalValue(saved.binding);
  if (!inlineEditAction) {
    if (isMasked) {
      return <span className="inline-flex items-center rounded-md border border-border/70 bg-muted/35 px-2.5 py-1 font-mono text-xs tracking-widest text-muted-foreground select-none">{value}</span>;
    }
    return <code className="block min-w-0 max-w-md truncate font-mono text-xs text-foreground" title={value}>{value}</code>;
  }
  const modify = () => onChange(beginPersonalValueEdit(draft, saved));
  return <div className="flex min-w-0 max-w-lg items-center justify-between gap-3 rounded-lg border border-border bg-muted/20 px-3 py-2">
    <span className="min-w-0 truncate font-mono text-xs text-muted-foreground">{value}</span>
    <Button type="button" variant="ghost" size="xs" className="text-console-action" disabled={pending} onClick={modify}>{t("personalEnvironment.edit")}</Button>
  </div>;
}
function personalValueIsSecret(draft: EnvironmentVariableDraft) { return draft.secret || Boolean(draft.binding.kind === "literal" && draft.binding.secret); }
function PersonalEnvironmentValueEditor({ draft, saved, editing, pending, inlineEditAction = true, onChange, onCancel }: Props) {
  const { t } = useI18n();
  const [visible, setVisible] = useState(false);
  const secret = personalValueIsSecret(draft);
  const change = (value: string) => onChange({ ...draft, binding: { kind: "literal", value } });
  const cancel = () => { setVisible(false); onCancel(); };
  const label = t("agents.environments.values.valueLabel", { key: draft.key });
  return <div className="grid min-w-0 max-w-lg gap-2.5">
    <div className="flex min-w-0 items-center gap-2">
      <Input id={personalValueInputId(draft.key)} aria-label={label} value={literalValue(draft.binding)} type="text" disabled={pending} placeholder={t("personalEnvironment.value")} className={secret && !visible ? "[-webkit-text-security:disc]" : ""} autoComplete="off" autoCapitalize="off" autoCorrect="off" spellCheck={false} data-1p-ignore data-lpignore="true" onChange={event => change(event.target.value)} />
      {secret && <Button type="button" variant="outline" size="icon" disabled={pending} aria-label={t(visible ? "agents.environments.values.hide" : "agents.environments.values.show", { key: draft.key })} aria-pressed={visible} onMouseDown={event => event.preventDefault()} onClick={() => setVisible(current => !current)}>{visible ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}</Button>}
      {inlineEditAction && saved && editing && <Button type="button" variant="ghost" size="sm" disabled={pending} onClick={cancel}>{t("personalEnvironment.cancel")}</Button>}
    </div>
    <label className="flex w-fit items-center gap-2 text-xs text-muted-foreground"><Checkbox checked={draft.secret} disabled={pending || draft.binding.kind === "envRef"} onCheckedChange={checked => onChange({ ...draft, secret: checked === true })} />{t("environment.bindings.secret")}</label>
  </div>;
}
