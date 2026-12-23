import { useI18n } from "./use-i18n";

/** 只展示服务端记录的身份与时间，历史缺项不从当前用户或作者推定。 */
export function ResourceAudit({ createdBy, createdAt, updatedBy, updatedAt, hideCreator = false, hideUpdatedAt = false, variant = "details" }: {
  createdBy?: string;
  createdAt?: string;
  updatedBy?: string;
  updatedAt?: string;
  hideCreator?: boolean;
  hideUpdatedAt?: boolean;
  variant?: "details" | "list" | "inline";
}) {
  const { t, locale } = useI18n();
  const unknown = t("resourceLifecycle.unknown");
  const date = (value?: string) => {
    if (!value || value.startsWith("0001-01-01T")) return unknown;
    const parsed = Date.parse(value);
    return Number.isFinite(parsed) && parsed > 0 ? new Date(parsed).toLocaleString(locale) : unknown;
  };
  const fields = [
    ...(!hideCreator ? [[t("resourceLifecycle.createdBy"), createdBy || unknown]] : []),
    ...(variant === "details" ? [[t("resourceLifecycle.createdAt"), date(createdAt)]] : []),
    [t("resourceLifecycle.updatedBy"), updatedBy || unknown],
    ...((variant === "details" || variant === "inline") && !hideUpdatedAt ? [[t("resourceLifecycle.updatedAt"), date(updatedAt)]] : []),
  ];
  const className = variant === "list"
    ? "grid min-w-0 gap-1 whitespace-normal text-xs text-muted-foreground"
    : variant === "inline"
      ? "inline-flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground"
      : "flex min-w-0 flex-wrap gap-x-5 gap-y-2 py-3 text-xs text-muted-foreground";
  return <dl aria-label={t("resourceLifecycle.audit")} className={className}>
    {fields.map(([label, value]) => <div key={label} className="flex min-w-0 gap-1.5"><dt className="shrink-0">{label}</dt><dd className="min-w-0 break-all">{value}</dd></div>)}
  </dl>;
}
