import { useI18n } from "./use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useEffect, useState } from "react";
import { ArchiveRestore, ChevronDown, LoaderCircle } from "lucide-react";
import type { RuntimeSnapshotRecord } from "../lib/types";
import { Button } from "./ui/button";
import { RadioGroup, RadioGroupChoice } from "./ui/radio-group";
import { Dialog } from "./ui/dialog";
import { DisclosureContent, DisclosureRoot, DisclosureTrigger } from "./ui/disclosure";

export function RuntimeRestoreDialog({ open, snapshots, loading, submitting, error, onClose, onRestore }: {
  open: boolean;
  snapshots: RuntimeSnapshotRecord[];
  loading: boolean;
  submitting: boolean;
  error?: string;
  onClose: () => void;
  onRestore: (snapshotId: string) => Promise<unknown>;
}) {
  const { t, locale } = useI18n();
  const [selected, setSelected] = useState("");
  useEffect(() => {
    if (!open) return;
    setSelected((current) => snapshots.some((item) => item.id === current) ? current : snapshots[0]?.id ?? "");
  }, [open, snapshots]);
  const snapshot = snapshots.find((item) => item.id === selected);

  return <Dialog open={open} title={t("runtime.runtimeRestoreDialog.restoreFromSnapshot")} busy={submitting} closeDisabled={submitting} bodyClassName="space-y-4 text-sm leading-relaxed" onClose={onClose} footer={<>
    <Button type="button" variant="ghost" disabled={submitting} onClick={onClose}>{t("environment.environmentDetail.cancel")}</Button>
    <Button type="button" disabled={loading || submitting || !selected} onClick={() => void onRestore(selected)}>
      {submitting ? <LoaderCircle className="size-4 animate-spin" /> : <ArchiveRestore className="size-4" />}
      {t(submitting ? "runtime.runtimeRestoreDialog.restoringAndVerifying" : "runtime.runtimeRestoreDialog.createNewRuntime")}
    </Button>
  </>}>
    <p className="text-muted-foreground">{t("runtime.runtimeRestoreDialog.createsANewRuntimeGenerationAndReissues")}</p>
    {loading ? <div role="status" className="flex items-center gap-2 py-4 text-muted-foreground"><LoaderCircle className="size-4 animate-spin" />{t("runtime.runtimeRestoreDialog.loadingRecoveryPoints")}</div>
      : snapshots.length === 0 ? <p className="rounded-md bg-muted/40 px-3 py-4 text-muted-foreground">{t("runtime.runtimeRestoreDialog.noCompatibleReadySnapshotTheOriginalRuntime")}</p>
        : <RadioGroup aria-label={t("runtime.runtimeRestoreDialog.selectRuntimeSnapshot")} value={selected} disabled={submitting} onValueChange={setSelected}>
          {snapshots.map((item, index) => {
            const title = index === 0 ? t("runtime.runtimeRestoreDialog.latestCompatibleRecoveryPoint") : formatTime(item.createdAt, t, locale);
            return <RadioGroupChoice key={item.id} value={item.id} aria-label={t("runtime.runtimeRestoreDialog.selectValue", { value1: title })} className="min-h-16 border border-border px-3 py-3">
              <span className="block text-sm font-medium text-foreground">{title}</span>
              <span className="mt-1 flex items-center gap-3 text-xs text-muted-foreground">{index === 0 && <time dateTime={item.createdAt}>{formatTime(item.createdAt, t, locale)}</time>}<span>{t("workflow.interface.countedFiles", { count: item.manifest.entries.length })}</span></span>
            </RadioGroupChoice>;
          })}
        </RadioGroup>}
    {!loading && snapshot && <DisclosureRoot className="group border-t border-border pt-3">
      <DisclosureTrigger asChild><Button type="button" variant="ghost" size="sm" className="-ml-2 text-muted-foreground">{t("runtime.runtimeRestoreDialog.snapshotDetails")}<ChevronDown className="size-3.5 transition-transform group-data-[state=open]:rotate-180" /></Button></DisclosureTrigger>
      <DisclosureContent className="space-y-2 pt-2 text-xs text-muted-foreground">
        <p>{t("runtime.runtimeRestoreDialog.generations", { runtime: snapshot.manifest.runtimeGeneration, execution: snapshot.manifest.executionGeneration })}</p>
        <div className="space-y-1"><p>{t("runtime.runtimeRestoreDialog.checksum")}</p><code className="block break-all font-mono text-foreground">{snapshot.manifestSha256}</code></div>
      </DisclosureContent>
    </DisclosureRoot>}
    {error && <p role="alert" className="text-destructive">{error}</p>}
  </Dialog>;
}

function formatTime(value: string, t: Translator = (key, values) => translate("zh-CN", key, values), locale: string = "zh-CN") {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? t("runtime.runtimeRestoreDialog.historicalRecoveryPoints") : new Intl.DateTimeFormat(locale, { month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit" }).format(date);
}
