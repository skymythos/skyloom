import { useEffect, useReducer } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

interface CursorPaginationState {
  identity: string;
  cursors: string[];
  index: number;
}

type CursorPaginationAction =
  | { type: "sync"; identity: string }
  | { type: "previous"; identity: string }
  | { type: "next"; identity: string; cursor: string };

function cursorPaginationReducer(state: CursorPaginationState, action: CursorPaginationAction): CursorPaginationState {
  const base = state.identity === action.identity ? state : { identity: action.identity, cursors: [""], index: 0 };
  if (action.type === "sync") {
    return base;
  }
  if (action.type === "previous") {
    return { ...base, index: Math.max(0, base.index - 1) };
  }
  if (!action.cursor) {
    return base;
  }
  return {
    identity: action.identity,
    cursors: [...base.cursors.slice(0, base.index + 1), action.cursor],
    index: base.index + 1,
  };
}

/** 游标只在当前查询条件内使用；返回上一页时复用已访问的游标。 */
export function useCursorPagination(identity: string) {
  const [state, dispatch] = useReducer(cursorPaginationReducer, { identity, cursors: [""], index: 0 });
  const current = state.identity === identity ? state : { identity, cursors: [""], index: 0 };
  useEffect(() => {
    dispatch({ type: "sync", identity });
  }, [identity]);
  return {
    cursor: current.cursors[current.index],
    page: current.index + 1,
    previous: () => dispatch({ type: "previous", identity }),
    next: (cursor: string) => dispatch({ type: "next", identity, cursor }),
  };
}

export function CursorPagination({ page, nextCursor, busy, onPrevious, onNext }: {
  page: number; nextCursor?: string; busy: boolean; onPrevious: () => void; onNext: () => void;
}) {
  const { t } = useI18n();
  return <nav aria-label={t("catalog.catalogPagination.resourcePagination")} className="flex items-center justify-end gap-3 border-t border-border py-4 text-xs text-muted-foreground">
    <span aria-live="polite">{t("catalog.catalogPagination.page", { value0: page })}</span>
    <Button variant="ghost" size="icon" aria-label={t("catalog.catalogPagination.previousPage")} disabled={busy || page === 1} onClick={onPrevious}><ChevronLeft size={14} /></Button>
    <Button variant="ghost" size="icon" aria-label={t("catalog.catalogPagination.nextPage")} disabled={busy || !nextCursor} onClick={onNext}><ChevronRight size={14} /></Button>
  </nav>;
}
