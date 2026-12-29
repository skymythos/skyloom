import { useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { AlertCircle, LoaderCircle, Power } from "lucide-react";
import {
  useConsoleStateGuard,
  useConsoleStateMutation as useMutation,
  useConsoleStateQuery as useQuery,
  useConsoleStateQueryClient as useQueryClient,
  usePersonalEnvironmentKey,
} from "../../components/console-state-provider";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "../../components/ui/alert";
import { Button } from "../../components/ui/button";
import { useI18n } from "../../components/use-i18n";
import { agentEnvironmentState, type AgentEnvironmentState } from "../../lib/agent-environment-readiness";
import { listDevelopmentEnvironments, startDevelopmentEnvironment } from "../../lib/http-api";
import { adaptivePollInterval } from "../../lib/query-feedback";
import { colleagueFailure, colleagueQueryKey, type Employee } from "../../store/colleague-store";

export function isAgentServerUnavailable(error: unknown): boolean {
  return typeof error === "object" && error !== null && "code" in error && error.code === "chat.agent_server_unavailable";
}

export function hasPersonalSandboxUnavailable(sources?: readonly string[]): boolean {
  return Boolean(sources?.includes("personal_sandbox"));
}

function hasRootEnvironmentReason(employee?: Employee): boolean {
  return employee?.kind === "root" && (
    employee.reasons.includes("execution_environment_unavailable") ||
    employee.reasons.includes("runtime_starting")
  );
}

export function usePersonalSandboxBanner({
  ownerId,
  workspaceId,
  employee,
  reportedUnavailable,
  onReady,
}: {
  ownerId: string;
  workspaceId: string;
  employee?: Employee;
  reportedUnavailable: boolean;
  onReady?: () => void;
}) {
  const client = useQueryClient();
  const assertAccess = useConsoleStateGuard();
  const environmentKey = usePersonalEnvironmentKey(["personal-development-environment", ownerId]);
  const [startActive, setStartActive] = useState(false);
  const rootReason = hasRootEnvironmentReason(employee);
  const shouldProbe = Boolean(ownerId && workspaceId) && (rootReason || reportedUnavailable || startActive);

  const machines = useQuery({
    queryKey: environmentKey,
    queryFn: () => listDevelopmentEnvironments(),
    enabled: shouldProbe,
    retry: false,
    staleTime: 15_000,
    refetchInterval: adaptivePollInterval({ baseMs: 3_000, maxMs: 30_000, when: (query) => {
      if (query.state.status !== "success") return false;
      const current = agentEnvironmentState(query.state.data?.[0], false, false);
      return current === "starting" || current === "checking";
    } }),
  });

  const primaryEnvironment = machines.data?.find(item => !item.deletedAt && item.status !== "deleted");
  const state: AgentEnvironmentState | "idle" = !shouldProbe
    ? "idle"
    : agentEnvironmentState(primaryEnvironment, machines.isPending, machines.isError);

  const wasOfflineRef = useRef(false);
  const onReadyRef = useRef(onReady);
  onReadyRef.current = onReady;

  useEffect(() => {
    if (state !== "idle" && state !== "loading" && state !== "ready") {
      wasOfflineRef.current = true;
      return;
    }
    if (state === "ready" && (wasOfflineRef.current || startActive || reportedUnavailable)) {
      wasOfflineRef.current = false;
      setStartActive(false);
      onReadyRef.current?.();
      void client.invalidateQueries({ queryKey: colleagueQueryKey({ ownerId, workspaceId }) });
      void client.invalidateQueries({ queryKey: ["employee-recalls", ownerId, workspaceId] });
    }
  }, [client, ownerId, reportedUnavailable, startActive, state, workspaceId]);

  const start = useMutation({
    mutationFn: async () => {
      if (!primaryEnvironment) throw new Error("personal sandbox missing");
      setStartActive(true);
      return startDevelopmentEnvironment(primaryEnvironment.id);
    },
    onSuccess: (value) => {
      assertAccess();
      client.setQueryData(environmentKey, [value]);
      void client.invalidateQueries({ queryKey: ["personal-development-environment"] });
    },
  });

  const sandboxOffline = shouldProbe && state !== "ready";
  const showBanner = (!employee || employee.kind === "root") && sandboxOffline && state !== "loading";

  return {
    state,
    sandboxOffline,
    showBanner,
    canStart: Boolean(primaryEnvironment) && (state === "stopped" || state === "failed"),
    starting: start.isPending || state === "starting" || state === "checking",
    startError: start.isError ? start.error : undefined,
    start: () => {
      start.reset();
      start.mutate();
    },
  };
}

function bannerCopy(state: AgentEnvironmentState | "idle") {
  switch (state) {
    case "stopped":
    case "failed":
      return {
        title: "employee.overview.sandboxStoppedTitle",
        description: "employee.overview.sandboxStoppedDescription",
      } as const;
    case "starting":
    case "checking":
    case "loading":
      return {
        title: "employee.overview.sandboxStartingTitle",
        description: "employee.overview.sandboxStartingDescription",
      } as const;
    case "missing":
      return {
        title: "employee.overview.sandboxMissingTitle",
        description: "employee.overview.sandboxMissingDescription",
      } as const;
    case "recovering":
      return {
        title: "employee.overview.sandboxRecoveringTitle",
        description: "employee.overview.sandboxRecoveringDescription",
      } as const;
    default:
      return {
        title: "employee.overview.sandboxUnavailableTitle",
        description: "employee.overview.sandboxUnavailableDescription",
      } as const;
  }
}

export function PersonalSandboxBanner({
  workspaceId,
  state,
  canStart,
  starting,
  startError,
  onStart,
}: {
  workspaceId: string;
  state: AgentEnvironmentState | "idle";
  canStart: boolean;
  starting: boolean;
  startError?: unknown;
  onStart: () => void;
}) {
  const { t } = useI18n();
  const copy = bannerCopy(state);
  const environmentsPath = `/w/${encodeURIComponent(workspaceId)}/development-environments`;

  return (
    <Alert role="status" aria-label={t("employee.overview.sandboxBannerLabel")}>
      {starting
        ? <LoaderCircle aria-hidden="true" className="animate-spin" />
        : canStart
          ? <Power aria-hidden="true" />
          : <AlertCircle aria-hidden="true" />}
      <AlertTitle>{t(copy.title)}</AlertTitle>
      <AlertDescription className="text-xs">
        <p>{t(copy.description)}</p>
        {startError ? <p role="alert" className="mt-1 text-destructive">{colleagueFailure(startError, t)}</p> : null}
      </AlertDescription>
      <AlertAction>
        {canStart ? (
          <Button type="button" size="sm" disabled={starting} onClick={onStart}>
            {starting ? t("employee.overview.sandboxStartingAction") : t("employee.overview.sandboxStartAction")}
          </Button>
        ) : starting ? (
          <Button type="button" size="sm" disabled>
            {t("employee.overview.sandboxStartingAction")}
          </Button>
        ) : (
          <Button asChild size="sm" variant="outline">
            <Link to={environmentsPath}>{t("employee.overview.sandboxOpenAction")}</Link>
          </Button>
        )}
      </AlertAction>
    </Alert>
  );
}
