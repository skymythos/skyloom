import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Navigate, useLocation, useParams } from "react-router-dom";
import { getOnboardingState, onboardingKey, useCurrentIdentity } from "../lib/auth-api";
import { describeError } from "../lib/query-feedback";
import { buildLoginRedirectHref } from "../lib/session-expiration";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

/** 首次配置独立于产品工作台；账号页面保留登录恢复入口。 */
export function OnboardingGate({ children }: { children: ReactNode }) {
  const { t, formatError } = useI18n();
  const { workspaceId = "" } = useParams();
  const location = useLocation();
  const identity = useCurrentIdentity();
  const state = useQuery({ queryKey: onboardingKey(identity.data?.userId ?? ""), queryFn: getOnboardingState, enabled: Boolean(identity.data), retry: false, staleTime: 60_000 });
  if (identity.isPending) return <div role="status" className="grid min-h-dvh place-items-center text-sm text-muted-foreground">{t("common.loading")}</div>;
  const failure = identity.isError ? describeError(identity.error, { t }) : undefined;
  if (failure?.kind === "unauthorized") return <Navigate replace to={buildLoginRedirectHref(location)} />;
  if (failure && !identity.data) return <div className="grid min-h-dvh place-content-center justify-items-center gap-4 bg-background text-sm"><p role="alert">{formatError(identity.error)}</p>{failure.retryable && <Button onClick={() => void identity.refetch()}>{t("common.retry")}</Button>}</div>;
  if (!identity.data || !identity.data.workspaceMemberships?.some(item => item.workspaceId === workspaceId)) return children;
  if (state.isPending) return <div role="status" className="grid min-h-dvh place-items-center text-sm text-muted-foreground">{t("common.loading")}</div>;
  if (state.isError) return <div className="grid min-h-dvh place-content-center justify-items-center gap-4 bg-background text-sm"><p role="alert">{t("onboarding.loadError")}</p><Button onClick={() => void state.refetch()}>{t("common.retry")}</Button></div>;
  if (!state.data.setupCompleted) {
    const next = encodeURIComponent(`${location.pathname}${location.search}`);
    return <Navigate replace to={`/w/${encodeURIComponent(workspaceId)}/onboarding?next=${next}`} />;
  }
  return children;
}
