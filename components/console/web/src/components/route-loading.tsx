import { useSyncExternalStore } from "react";
import { routeLoadingStore } from "../lib/route-loading";
import { useI18n } from "./use-i18n";
import { Skeleton } from "./ui/skeleton";

export function RoutePendingNotice() {
  const count = useSyncExternalStore(routeLoadingStore.subscribe, routeLoadingStore.snapshot, () => 0);
  const { t } = useI18n();
  return count > 0 ? <div role="status" className="pointer-events-none absolute top-3 right-4 z-40 rounded-lg border border-border bg-background px-3 py-2 text-xs text-muted-foreground shadow-popover">{t("common.loading")}</div> : null;
}

export function RouteLoadingSkeleton() {
  return <div aria-hidden="true" className="grid gap-4 px-7 py-6 xl:px-10"><Skeleton className="h-6 w-40" /><Skeleton className="h-9 w-64" /><Skeleton className="h-48 w-full" /></div>;
}
