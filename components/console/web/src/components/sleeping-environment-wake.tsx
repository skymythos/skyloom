import { useEffect, useRef, type ReactNode } from "react";
import { ApiClientError } from "../api/errors";
import { agentEnvironmentState } from "../lib/agent-environment-readiness";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import { listDevelopmentEnvironments, startDevelopmentEnvironment } from "../lib/http-api";
import { formatTranslatedError } from "../lib/i18n-errors";
import { useConsoleStateMutation, useConsoleStateQuery, useConsoleStateQueryClient } from "./console-state-provider";
import { adaptivePollInterval } from "../lib/query-feedback";
import { Button } from "./ui/button";
import { useI18n } from "./use-i18n";

function isSleepingApiError(error: unknown): boolean {
  if (error instanceof ApiClientError) {
    return error.code === "chat.agent_server_unavailable"
      || error.code === "chat.sandbox_waking"
      || error.status === 503;
  }
  return Boolean(
    error
    && typeof error === "object"
    && "status" in error
    && (error as { status?: unknown }).status === 503,
  );
}

/** 休眠态云端 Thread/任务总览阻塞区：提供显式「立即唤醒」按钮，就绪后自动触发 onReady 刷新。 */
export function SleepingEnvironmentWakeNotice({
  environment,
  error,
  fallback,
  onRetry,
  onReady,
  className = "p-4 text-xs",
}: {
  environment: ExecutionEnvironment;
  error: unknown;
  fallback: ReactNode;
  onRetry: () => void;
  onReady: () => void;
  className?: string;
}) {
  const { t } = useI18n();
  const queryClient = useConsoleStateQueryClient();
  const sleepingError = isSleepingApiError(error);

  const machines = useConsoleStateQuery({
    queryKey: ["personal-development-environment"],
    queryFn: () => listDevelopmentEnvironments(),
    enabled: environment.kind === "cloud",
    retry: false,
    staleTime: 15_000,
    refetchInterval: adaptivePollInterval({ baseMs: 2_000, maxMs: 20_000, when: (query) => agentEnvironmentState(query.state.data?.[0], false, query.state.status === "error") === "starting" }),
  });

  const machine = machines.data?.[0];
  const cloudState = agentEnvironmentState(machine, machines.isPending, machines.isError);
  const wakeMutation = useConsoleStateMutation({
    mutationFn: (id: string) => startDevelopmentEnvironment(id),
    onSuccess: (started) => {
      queryClient.setQueryData<typeof machines.data>(["personal-development-environment"], (current) =>
        current?.[0]?.id === started.id ? [started] : current,
      );
    },
    onSettled: () => void queryClient.invalidateQueries({ queryKey: ["personal-development-environment"] }),
  });

  const prevStateRef = useRef(cloudState);
  const onReadyRef = useRef(onReady);
  onReadyRef.current = onReady;
  useEffect(() => {
    const previous = prevStateRef.current;
    prevStateRef.current = cloudState;
    if (environment.kind === "cloud" && previous !== "ready" && cloudState === "ready") {
      onReadyRef.current();
    }
  }, [cloudState, environment.kind]);

  const errorCode = error instanceof ApiClientError ? error.code : undefined;
  const waking = Boolean(
    wakeMutation.isPending
    || cloudState === "starting"
    || errorCode === "chat.sandbox_waking",
  );
  const showWakeFlow = environment.kind === "cloud" && (waking || cloudState === "stopped" || (sleepingError && Boolean(machine?.id)));

  if (!showWakeFlow) {
    return (
      <div role="alert" className={className}>
        {fallback}
      </div>
    );
  }

  return (
    <div role={waking ? "status" : "alert"} className={`space-y-3 ${className}`}>
      <p className="font-medium text-foreground">
        {waking ? t("chat.threads.wakingHint") : t("chat.threads.sleepingHint")}
      </p>
      {Boolean(error) && (
        <p className="text-muted-foreground">{formatTranslatedError(t, error)}</p>
      )}
      {wakeMutation.isError && (
        <p className="text-destructive">{formatTranslatedError(t, wakeMutation.error)}</p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {waking ? (
          <Button type="button" size="xs" disabled>
            {t("skybot.localConnector.wakingNow")}
          </Button>
        ) : machine?.id ? (
          <Button
            type="button"
            size="xs"
            onClick={() => wakeMutation.mutate(machine.id)}
          >
            {t("skybot.localConnector.wakeNowAction")}
          </Button>
        ) : null}
        <Button type="button" variant="outline" size="xs" onClick={onRetry}>
          {t("common.retry")}
        </Button>
      </div>
    </div>
  );
}
