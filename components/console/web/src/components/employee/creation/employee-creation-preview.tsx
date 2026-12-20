import type { EmployeeCreationPreview } from "../../../store/colleague-store";
import { Badge } from "../../ui/badge";
import { useI18n } from "../../use-i18n";

export function CreationPreview({ data }: { data: EmployeeCreationPreview }) {
  const { t } = useI18n();
  const kind = (value: EmployeeCreationPreview["dependencies"][number]["kind"]) =>
    t(value === "model" ? "employee.platform.creation.previewKindModel" : value === "skill" ? "employee.platform.creation.previewKindSkill" : "employee.platform.creation.previewKindMcp");
  const status = (value: EmployeeCreationPreview["dependencies"][number]["status"]) =>
    t(value === "connected" ? "employee.platform.creation.previewStatusConnected" : value === "not_connected" ? "employee.platform.creation.previewStatusNotConnected" : "employee.platform.creation.previewStatusUnavailable");
  return (
    <section aria-label={t("employee.platform.creation.previewResult")} className="grid min-w-0 gap-5 rounded-xl bg-surface-subtle p-5">
      <p role="status" className="text-xs text-muted-foreground">{t(data.persisted ? "employee.platform.creation.previewPersisted" : "employee.platform.creation.previewNotPersisted")}</p>
      <div className="grid gap-2"><h3 className="text-sm font-semibold">{t("employee.platform.creation.previewOutput")}</h3><pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words font-sans text-sm leading-7">{data.output}</pre></div>
      <div className="grid gap-1 text-sm"><span className="text-xs text-muted-foreground">{t("employee.platform.creation.previewModel")}</span><span className="break-words">{data.model || t("employee.platform.creation.previewModelUnknown")}</span></div>
      <div className="grid gap-2"><h3 className="text-sm font-semibold">{t("employee.platform.creation.previewDependencies")}</h3>{data.dependencies.length ? <ul className="grid gap-2">{data.dependencies.map((item, index) => <li key={`${item.kind}:${item.name}:${index}`} className="flex min-w-0 flex-wrap items-center gap-2 rounded-lg bg-background p-3"><Badge tone="muted">{kind(item.kind)}</Badge><span className="min-w-0 break-words text-sm">{item.name}</span>{item.version && <span className="text-xs text-muted-foreground">{item.version}</span>}<Badge tone={item.status === "connected" ? "success" : item.status === "not_connected" ? "warning" : "muted"}>{status(item.status)}</Badge>{item.reason && <span className="w-full break-words text-xs text-muted-foreground">{item.reason}</span>}</li>)}</ul> : <p className="text-sm text-muted-foreground">{t("employee.platform.work.empty")}</p>}</div>
      {data.limitations.length > 0 && <div className="grid gap-2"><h3 className="text-sm font-semibold">{t("employee.platform.creation.previewLimitations")}</h3><ul className="grid list-disc gap-1 pl-5 text-sm">{data.limitations.map((item, index) => <li key={`${item}:${index}`} className="break-words">{item}</li>)}</ul></div>}
    </section>
  );
}
