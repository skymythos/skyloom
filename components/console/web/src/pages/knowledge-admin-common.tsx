import { useSearchParams } from "react-router-dom";
import { useI18n } from "../components/use-i18n";
import { PageState } from "../components/product/page";
import { SelectControl } from "../components/ui/select";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";

export function formatKnowledgeBytes(bytes: number, locale = "zh-CN") {
  if (bytes < 1024) return `${bytes.toLocaleString(locale)} B`;
  const unit = Math.min(3, Math.floor(Math.log(bytes) / Math.log(1024)));
  return `${(bytes / 1024 ** unit).toLocaleString(locale, { maximumFractionDigits: 2 })} ${["B", "KiB", "MiB", "GiB"][unit]}`;
}
export const positive = (value: string | null, fallback: number) =>
  value && /^\d+$/.test(value) && Number(value) > 0 ? Number(value) : fallback;
export function useKnowledgeNavigation() {
  const [params, setParams] = useSearchParams();
  const href = (patch: Record<string, string | number | null>) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, String(value));
    }
    return `?${next}`;
  };
  const change = (patch: Record<string, string | number | null>) =>
    setParams(href(patch).slice(1), { replace: true });
  return { params, href, change };
}

export function KnowledgeDate({ value }: { value: string }) {
  const { locale } = useI18n();
  return (
    <time dateTime={value}>
      {value && !Number.isNaN(Date.parse(value))
        ? new Date(value).toLocaleDateString(locale, {
            year: "numeric",
            month: "2-digit",
            day: "2-digit",
          })
        : "—"}
    </time>
  );
}
export function IndexStatus({ value }: { value?: string }) {
  const { t } = useI18n();
  const key =
    value === "ready" || value === "indexed" || value === "succeeded"
      ? "ready"
      : value === "failed"
        ? "failed"
        : value === "processing" || value === "running"
          ? "processing"
          : "pending";
  return <Badge>{t(`knowledgeAdmin.${key}`)}</Badge>;
}
export function SortControl({
  value,
  onChange,
  article = false,
}: {
  value: string;
  onChange: (value: string) => void;
  article?: boolean;
}) {
  const { t } = useI18n();
  return (
    <SelectControl
      ariaLabel={t(
        article ? "knowledgeAdmin.articleSort" : "knowledgeAdmin.baseSort",
      )}
      placeholder={t("knowledgeAdmin.updated")}
      value={value}
      onChange={onChange}
      options={[
        { value: "updated", label: t("knowledgeAdmin.updated") },
        { value: "bytes", label: t("knowledgeAdmin.byBytes") },
        ...(!article
          ? [{ value: "articles", label: t("knowledgeAdmin.byArticles") }]
          : []),
        { value: "name", label: t("knowledgeAdmin.byName") },
      ]}
    />
  );
}
export function LoadError({ retry }: { retry: () => void }) {
  const { t } = useI18n();
  return (
    <PageState
      kind="error"
      title={t("knowledgeAdmin.loadFailed")}
      action={
        <Button variant="outline" onClick={retry}>
          {t("common.retry")}
        </Button>
      }
    />
  );
}

export function KnowledgeSource({ value }: { value?: string }) {
  const { t } = useI18n();
  const labels: Record<string, string> = {
    manual: t("knowledge.knowledgeNavigation.manualMaintenance"),
    upload: t("knowledge.knowledgeNavigation.fileUpload"),
    feishu: t("knowledgeSync.source.feishu"),
    lark: "Lark",
    slack: "Slack",
    dingtalk: t("knowledgeSync.source.dingtalk"),
    wecom: t("knowledgeSync.source.wecom"),
    github_wiki: t("knowledgeSync.source.github_wiki"),
    api: t("knowledgeSync.source.api"),
  };
  return (
    labels[value ?? ""] ?? t("knowledge.knowledgeNavigation.sourceNotRecorded")
  );
}
