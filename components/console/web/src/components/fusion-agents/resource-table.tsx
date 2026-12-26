import { useEffect, useState, type ReactNode } from "react";
import { cva } from "class-variance-authority";
import { CatalogPagination } from "../catalog-pagination";
import { PageCount, PageSearch, PageState, PageToolbar } from "../product/page";
import { SelectControl } from "../ui/select";
import { useI18n } from "../use-i18n";

/**
 * Fusion Agents 列表页的统一结构，与能力市场列表页一致：工具栏（搜索与筛选）→ 结果数 → 表格 → 分页。
 * 调度编排、运行记录、运行环境共用。每行的主按钮按业务场景决定，次要操作放在更多菜单。
 */
const PAGE_SIZE = 20;

/** 每页条数只保存在当前页面；筛选条件或每页条数变化时回到第一页。 */
export function usePagination<T>(items: T[], resetKey: unknown, initialPageSize = PAGE_SIZE) {
  const [page, setPage] = useState(1);
  const [pageSize, setSize] = useState(initialPageSize);
  useEffect(() => { setPage(1); }, [resetKey]);
  const pages = Math.max(1, Math.ceil(items.length / pageSize));
  const current = Math.min(page, pages);
  const setPageSize = (size: number) => { setSize(size); setPage(1); };
  return { page: current, pages, pageSize, total: items.length, rows: items.slice((current - 1) * pageSize, current * pageSize), setPage, setPageSize };
}

export function FilterSelect<V extends string>({ label, value, options, onChange }: { label: string; value: V; options: { value: V; label: string }[]; onChange: (value: V) => void }) {
  const { t } = useI18n();
  return (
    <div className="min-w-44 max-w-full">
      <SelectControl width="auto" ariaLabel={label} value={value} placeholder={label} options={options.map((o) => ({ value: o.value, label: t("agents.ui.table.filterOption", { label, value: o.label }) }))} onChange={(v) => onChange(v as V)} />
    </div>
  );
}

type Pager = { page: number; pageSize: number; total: number; setPage: (page: number) => void; setPageSize: (size: number) => void };

/** label 是列表名称；searchLabel 是搜索框的无障碍名称，默认“搜索 + label”。 */
export function ResourceTable({ label, searchLabel, search, onSearch, searchPlaceholder, filter, state, pager, children }: {
  label: string;
  searchLabel?: string;
  search: string;
  onSearch: (value: string) => void;
  searchPlaceholder: string;
  filter?: ReactNode;
  /** action 放“重试”“清除筛选”等按钮，显示在状态文字下方。 */
  state?: { kind: "loading" | "empty" | "error"; message: string; action?: ReactNode };
  pager: Pager;
  children: ReactNode;
}) {
  const { t } = useI18n();
  return (
    <section data-slot="resource-table" aria-label={label} className="min-w-0">
      <PageToolbar>
        <PageSearch data-focus-fallback="" label={searchLabel ?? t("agents.ui.table.search", { label })} placeholder={searchPlaceholder} value={search} onChange={(e) => onSearch(e.target.value)} />
        {filter}
      </PageToolbar>
      <PageCount>{t("agents.ui.pager.total", { count: pager.total })}</PageCount>
      {state ? <PageState kind={state.kind} title={state.message} action={state.action} /> : children}
      {pager.total > 0 && <CatalogPagination total={pager.total} page={pager.page} pageSize={pager.pageSize} onPageChange={pager.setPage} onPageSizeChange={pager.setPageSize} />}
    </section>
  );
}

const rowActionsVariants = cva("grid items-center justify-end gap-1", {
  variants: { variant: { default: "grid-cols-[6rem_2.25rem]", icon: "grid-cols-[2.25rem_2.25rem]", "icon-group": "grid-cols-[auto_2rem]" } },
  defaultVariants: { variant: "default" },
});

/** 行操作：主按钮和更多菜单按文字或图标宽度对齐。 */
export function RowActions({ primary, menu, variant = "default" }: { primary?: ReactNode; menu?: ReactNode; variant?: "default" | "icon" | "icon-group" }) {
  return (
    <div className={rowActionsVariants({ variant })}>
      <div className={variant === "icon-group" ? "flex items-center justify-end gap-0.5" : "grid [&>button]:w-full"}>{primary}</div>
      <div className="grid justify-items-center">{menu}</div>
    </div>
  );
}

export function IdCell({ id }: { id: string }) {
  return <code className="font-mono text-xs text-foreground">{id}</code>;
}
