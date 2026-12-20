import { useEffect, type ReactNode } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { CircleAlert, CircleCheck, ExternalLink, LoaderCircle } from "lucide-react";
import { PageSection } from "../components/product/page";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import { useSettingsMutation } from "../lib/settings-mutation";
import { adaptivePollInterval } from "../lib/query-feedback";
import { getMaaSAccountStatus, getMaaSPlatformStatus, maasAccountKey, maasPlatformKey, retryMaaSAccount, selectBuiltinMaaS, type MaaSAccountStatus } from "../lib/maas-integration-api";
import { connectorKeys } from "./connector-types";
import { useOnboardingScope } from "./use-onboarding-scope";

export function useMaaSPlatformStatus(userId: string, enabled: boolean) {
  const client = useQueryClient();
  const status = useQuery({
    queryKey: maasPlatformKey(userId), queryFn: ({ signal }) => getMaaSPlatformStatus(signal), enabled: enabled && Boolean(userId),
    retry: false, staleTime: 5_000,
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000, when: query => Boolean(query.state.data?.selected && !query.state.data.ready) }),
  });
  useEffect(() => {
    if (!enabled || !status.data?.selected || !status.data.ready) return;
    for (const queryKey of [["admin", "llm-gateways"], ["admin", "llm-credentials"], ["onboarding", "readiness"]]) void client.invalidateQueries({ queryKey });
  }, [client, enabled, status.data?.selected, status.data?.ready]);
  return status;
}

function useMaaSAccountStatus(userId: string) {
  return useQuery({
    queryKey: maasAccountKey(userId), queryFn: ({ signal }) => getMaaSAccountStatus(signal), enabled: Boolean(userId),
    retry: false, staleTime: 5_000,
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000, when: query => query.state.data?.state === "pending" }),
  });
}

function MaaSConsoleLink({ url }: { url: string }) {
  const { t } = useI18n();
  if (!/^https?:\/\//.test(url)) return null;
  return <Button asChild size="sm" variant="outline"><a href={url} target="_blank" rel="noopener noreferrer"><ExternalLink className="size-3.5" />{t("maas.builtin.open")}</a></Button>;
}

/** 选择只提交服务端部署版本；URL 与后台 token 均不进入浏览器请求。 */
export function BuiltinMaaSPlatformSection({ userId, enabled, draftDirty = false, embedded = false, actions }: { userId: string; enabled: boolean; draftDirty?: boolean; embedded?: boolean; actions?: ReactNode }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const status = useMaaSPlatformStatus(userId, enabled);
  const bind = useOnboardingScope(userId);
  const select = useSettingsMutation({
    meta: { feedback: { success: false, error: "inline" } },
    mutationFn: async () => {
      const guard = bind(); guard();
      if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== userId || !status.data) throw new Error("onboarding_scope_changed");
      const result = await selectBuiltinMaaS(status.data.revision);
      guard();
      if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== userId) throw new Error("onboarding_scope_changed");
      return result;
    },
    onSuccess: result => {
      client.setQueryData(maasPlatformKey(userId), result);
      for (const queryKey of [["admin", "llm-gateways"], ["admin", "llm-credentials"], ["onboarding", "readiness"], maasAccountKey(userId)]) void client.invalidateQueries({ queryKey });
    },
    onError: () => { void status.refetch(); },
  });
  if (!enabled || status.isPending || status.data && !status.data.deploymentAvailable && !status.data.selected) return null;
  if (status.isError && !status.data) return <div role="status" className="mb-5 flex items-center gap-3 text-xs text-muted-foreground"><span>{t("maas.builtin.statusFailed")}</span><Button size="sm" variant="ghost" onClick={() => void status.refetch()}>{t("maas.builtin.refresh")}</Button></div>;
  const value = status.data;
  if (!value) return null;
  const blocked = draftDirty;
  const failed = select.isError || Boolean(value.error);
  return <PageSection variant={embedded ? "plain" : undefined} className={embedded ? "grid gap-3" : "mb-6"} title={embedded ? undefined : t("maas.builtin.title")} description={embedded ? undefined : t("maas.builtin.description")}>
    {value.selected && <p role="status" className="flex items-center gap-2 text-xs font-medium">
      {value.ready ? <CircleCheck aria-hidden="true" className="size-3.5 shrink-0 text-success" /> : failed ? <CircleAlert aria-hidden="true" className="size-3.5 shrink-0 text-destructive" /> : <LoaderCircle aria-hidden="true" className="size-3.5 shrink-0 motion-safe:animate-spin" />}
      {t(value.ready ? embedded ? "maas.builtin.connected" : "maas.builtin.ready" : failed ? "maas.builtin.failed" : "maas.builtin.preparing")}
    </p>}
    {(!value.selected && embedded || value.selected) && <p className={`${embedded ? "" : "mt-2 "}text-xs leading-5 text-muted-foreground`}>{t(value.selected ? value.ready ? "maas.builtin.readyHelp" : "maas.builtin.pendingHelp" : "maas.builtin.description")}</p>}
    {!value.selected && blocked && <p className="text-xs leading-5 text-muted-foreground">{t("maas.builtin.draft")}</p>}
    {!value.selected && select.isError && <p role="alert" className="text-xs text-destructive">{t("maas.builtin.failed")}</p>}
    <div className={`${embedded ? "" : "mt-4 "}flex flex-wrap items-center gap-3`} data-slot="maas-platform-actions">
      {(!value.selected || !value.ready) && <Button size="sm" disabled={select.isPending || blocked || !value.deploymentAvailable} aria-busy={select.isPending} onClick={() => select.mutate()}>{select.isPending && <LoaderCircle className="size-3.5 motion-safe:animate-spin" />}{t(value.selected ? "maas.builtin.retry" : "maas.builtin.select")}</Button>}
      {value.selected && <MaaSConsoleLink url={value.consoleUrl} />}
      {actions}
    </div>
  </PageSection>;
}

export function MaaSAccountSection({ userId, gatewayId, compact = false }: { userId: string; gatewayId?: string; compact?: boolean }) {
  const status = useMaaSAccountStatus(userId);
  const value = status.data;
  if (!value?.selected || gatewayId && value.gatewayId !== gatewayId) return null;
  return <MaaSAccountState key={userId} userId={userId} value={value} compact={compact} />;
}

function MaaSAccountState({ userId, value, compact }: { userId: string; value: MaaSAccountStatus; compact: boolean }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const bind = useOnboardingScope(userId);
  const retry = useSettingsMutation({
    meta: { feedback: { success: false, error: "inline" } },
    mutationFn: async () => {
      const guard = bind(); guard();
      if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== userId) throw new Error("onboarding_scope_changed");
      const result = await retryMaaSAccount(); guard();
      if (client.getQueryData<{ userId: string }>(["auth", "me"])?.userId !== userId) throw new Error("onboarding_scope_changed");
      return result;
    },
    onSuccess: result => { client.setQueryData(maasAccountKey(userId), result); },
  });
  useEffect(() => {
    if (value.state !== "ready") return;
    void client.invalidateQueries({ queryKey: connectorKeys.model(userId) });
    void client.invalidateQueries({ queryKey: ["user", "llm-credentials"] });
  }, [client, userId, value.state]);
  const state = value.state === "unselected" ? "pending" : value.state;
  const content = <>
    <p role="status" className="text-xs font-medium">{state === "pending" && <LoaderCircle className="mr-2 inline size-3.5 motion-safe:animate-spin" />}{t(`maas.account.${state}`)}</p>
    {state === "ready" && <p className="mt-2 text-xs leading-5 text-muted-foreground">{t("maas.account.readyHelp")}</p>}
    <div className="mt-3 flex flex-wrap gap-3">
      {(state === "failed" || state === "conflict" || state === "pending") && <Button size="sm" variant="outline" disabled={retry.isPending} aria-busy={retry.isPending} onClick={() => retry.mutate()}>{retry.isPending && <LoaderCircle className="size-3.5 motion-safe:animate-spin" />}{t(retry.isPending ? "maas.account.retrying" : "maas.account.retry")}</Button>}
      {state !== "suspended" && <MaaSConsoleLink url={value.consoleUrl} />}
    </div>
    {retry.isError && <p role="alert" className="mt-3 text-xs text-destructive">{t("maas.account.failed")}</p>}
  </>;
  return compact ? <div className="mb-5 border-y border-border py-4" data-slot="maas-account-status">{content}</div> : <PageSection className="mb-5" title={t("maas.account.title")}>{content}</PageSection>;
}
