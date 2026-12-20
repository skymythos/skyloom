import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { getMarketplaceAsset } from "../../lib/http-api";
import { useI18n } from "../use-i18n";
import { Button } from "../ui/button";
import { SaveButton } from "../ui/save-button";
import { Dialog } from "../ui/dialog";
import { SelectControl } from "../ui/select";
import { PageFormField } from "../product/page";

/** 调整同一员工定义的可见范围，保留工作区归属；私人资料不进入定义。 */
export function EmployeeShareDialog({ onClose, onShare, busy = false, error, assetId }: {
  onClose: () => void;
  onShare?: (scope: "workspace" | "public") => Promise<void>;
  busy?: boolean;
  error?: string;
  assetId?: string;
}) {
  const { t } = useI18n();
  const [selection, setSelection] = useState<"workspace" | "public">();
  const [submitting, setSubmitting] = useState(false);
  const asset = useQuery({ queryKey: ["marketplace-asset", assetId], queryFn: () => getMarketplaceAsset(assetId!), enabled: Boolean(assetId), retry: false });
  const scope = selection ?? (asset.data?.scope === "public" ? "public" : "workspace");
  const blocked = Boolean(assetId && !asset.isSuccess);
  async function submit() {
    if (!onShare || submitting || blocked) return;
    setSubmitting(true);
    try { await onShare(scope); } catch { /* parent keeps the draft and displays the error */ } finally { setSubmitting(false); }
  }
  return <Dialog open title={t("employee.platform.share.title")} className="w-[min(32rem,calc(100vw-2rem))]" onClose={onClose} busy={busy || submitting} closeDisabled={busy || submitting} footer={<><Button variant="ghost" disabled={busy || submitting} onClick={onClose}>{t("employee.platform.share.cancel")}</Button><SaveButton pending={busy || submitting} disabled={!onShare || blocked} onClick={() => void submit()}>{t("employee.platform.share.submit")}</SaveButton></>}>
    <div className="grid gap-4">
      <PageFormField label={t("employee.platform.share.scope")}>
        <SelectControl ariaLabel={t("employee.platform.share.scope")} placeholder={t("employee.platform.share.scope")} value={scope} disabled={busy || submitting || blocked} options={[{ value: "workspace", label: t("employee.platform.share.workspace") }, { value: "public", label: t("employee.platform.share.public") }]} onChange={value => setSelection(value as "workspace" | "public")} />
      </PageFormField>
      <p className="text-xs leading-5 text-muted-foreground">{t("employee.platform.share.visibilityHint")}</p>
      <p className="text-xs leading-5 text-muted-foreground">{t("employee.platform.share.excludes")}</p>
      {assetId && asset.isLoading && <p role="status" className="text-xs text-muted-foreground">{t("employee.catalog.loading")}</p>}
      {asset.isError && <div role="alert" className="text-xs text-destructive">{t("employee.catalog.error")}<Button variant="ghost" size="sm" onClick={() => void asset.refetch()}>{t("employee.catalog.retry")}</Button></div>}
      {error && <p role="alert" className="text-xs text-destructive">{error}</p>}
    </div>
  </Dialog>;
}
