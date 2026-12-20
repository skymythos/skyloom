import { useId } from "react";
import { useI18n } from "./use-i18n";
import { Checkbox } from "./ui/checkbox";
import { Input } from "./ui/input";
import { repositoryDirectoryError } from "./repository-directory";

type Props = {
  defaultName: string;
  value?: string;
  onChange: (value: string | undefined) => void;
  disabled?: boolean;
  index?: number;
  allowNested?: boolean;
  inputLabel?: string;
  error?: string;
};

/** 草稿归父表单所有；关闭重写后立即恢复 Git 推导的目录名。 */
export function RepositoryDirectoryField({ defaultName, value, onChange, disabled, index, allowNested, inputLabel, error: suppliedError }: Props) {
  const { t } = useI18n(); const id = useId();
  const custom = value !== undefined;
  const name = value ?? defaultName;
  const error = suppliedError || repositoryDirectoryError(name, t, allowNested);
  const label = inputLabel ?? t("gitRepositories.directory.label", { index: index ?? "" }).trim();
  const rewrite = t("gitRepositories.directory.rewrite", { index: index ?? "" }).trim();
  return <div className="grid min-w-0 gap-2">
    <label className="flex w-fit items-center gap-2 text-xs" htmlFor={`${id}-rewrite`}><Checkbox id={`${id}-rewrite`} checked={custom} disabled={disabled} onCheckedChange={checked => onChange(checked === true ? defaultName : undefined)} />{rewrite}</label>
    {custom ? <div className="grid min-w-0 gap-2"><label htmlFor={`${id}-name`} className="text-xs font-medium">{label}</label><Input id={`${id}-name`} value={name} disabled={disabled} autoComplete="off" spellCheck={false} aria-invalid={Boolean(error)} aria-describedby={`${id}-help${error ? ` ${id}-error` : ""}`} onChange={event => onChange(event.target.value)} /></div> : <p className="min-w-0 break-all text-xs text-muted-foreground">{t("gitRepositories.directory.default", { name })}</p>}
    <p id={`${id}-help`} className="text-xs leading-5 text-muted-foreground">{t("gitRepositories.directory.help")}</p>
    {error && <p id={`${id}-error`} role="alert" className="text-xs text-destructive">{error}</p>}
  </div>;
}
