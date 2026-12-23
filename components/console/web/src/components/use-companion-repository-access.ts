import { useMemo } from "react";
import { createCompanionFilesAccess } from "../lib/companion-files-access";
import type { ExecutionEnvironment } from "../lib/execution-environment";
import { listDevelopmentEnvironments } from "../lib/http-api";
import { getLocalConnectorStatus, localConnectorQueryKey } from "../lib/local-connector-api";
import { useConsoleStateQuery } from "./console-state-provider";
import { useI18n } from "./use-i18n";

/** 在 Companion 模式下为 Thread Diff 等视图解析本机连接器只读仓库访问器，避免请求云端沙箱。 */
export function useCompanionRepositoryAccess(
  workspaceId: string,
  conversationId: string,
  environment: ExecutionEnvironment,
  enabled = true,
) {
  const { t } = useI18n();
  const machines = useConsoleStateQuery({
    queryKey: ["personal-development-environment"],
    queryFn: () => listDevelopmentEnvironments(),
    enabled: enabled && environment.kind === "cloud",
    retry: false,
    staleTime: 15_000,
  });
  const isCompanion = Boolean(environment.kind === "cloud" && machines.data?.[0]?.tier === "companion");
  const statusQuery = useConsoleStateQuery({
    queryKey: localConnectorQueryKey,
    queryFn: getLocalConnectorStatus,
    enabled: enabled && isCompanion && Boolean(conversationId),
    retry: false,
    staleTime: 15_000,
  });
  const primaryDir = statusQuery.data?.dispatchedDirectories?.[0];
  const repositoryAccess = useMemo(
    () => (isCompanion && conversationId
      ? createCompanionFilesAccess({
          workspaceId,
          conversationId,
          directoryId: primaryDir?.id ?? "",
          directoryLabel: primaryDir?.label || t("skybot.localConnector.defaultFallbackWorkspaceLabel"),
        }).repository
      : undefined),
    [isCompanion, workspaceId, conversationId, primaryDir?.id, primaryDir?.label, t],
  );
  return {
    isCompanion,
    repositoryAccess,
    pollInterval: isCompanion ? (false as const) : undefined,
  };
}
