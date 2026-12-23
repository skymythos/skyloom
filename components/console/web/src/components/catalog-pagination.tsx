import { useI18n } from "./use-i18n";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "./ui/button";
import { SelectControl } from "./ui/select";

export function CatalogPagination({ total, page, pageSize, onPageChange, onPageSizeChange }: { total: number; page: number; pageSize: number; onPageChange: (page: number) => void; onPageSizeChange: (size: number) => void }) { const { t } = useI18n();
  const pages = Math.max(1, Math.ceil(total / pageSize));
  const current = Math.min(page, pages);
  const start = Math.max(1, Math.min(current - 2, pages - 4));
  const visible = Array.from({ length: Math.min(5, pages) }, (_, index) => start + index);
  return <nav data-slot="catalog-pagination" aria-label={t("catalog.catalogPagination.resourcePagination")} className="mt-4 flex flex-wrap items-center justify-between gap-3 border-t border-border py-4 text-xs text-muted-foreground [[data-slot=table-container]+&]:mt-0">
    <span aria-live="polite">{t("catalog.pagination.summary", { count: total, start: total ? (current - 1) * pageSize + 1 : 0, end: Math.min(current * pageSize, total) })}</span>
    <div className="flex flex-wrap items-center gap-1"><div className="mr-3"><SelectControl width="auto" placeholder={t("catalog.catalogPagination.select")} ariaLabel={t("catalog.catalogPagination.itemsPerPage")} value={String(pageSize)} options={[5, 10, 20, 50].map(value => ({ value: String(value), label: t("catalog.catalogPagination.perPage", { value0: value }) }))} onChange={value => onPageSizeChange(Number(value))} /></div><Button variant="ghost" size="icon" className="size-8" aria-label={t("catalog.catalogPagination.previousPage")} disabled={current <= 1} onClick={() => onPageChange(current - 1)}><ChevronLeft size={14} /></Button>{visible.map(value => <Button key={value} variant={current === value ? "outline" : "ghost"} size="icon" className="size-8" aria-label={t("catalog.catalogPagination.page", { value0: value })} aria-current={current === value ? "page" : undefined} onClick={() => onPageChange(value)}>{value}</Button>)}<Button variant="ghost" size="icon" className="size-8" aria-label={t("catalog.catalogPagination.nextPage")} disabled={current >= pages} onClick={() => onPageChange(current + 1)}><ChevronRight size={14} /></Button></div>
  </nav>;
}
