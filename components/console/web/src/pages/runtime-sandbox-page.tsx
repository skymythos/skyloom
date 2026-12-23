import { formatTranslatedError } from "../lib/i18n-errors";
import { useI18n } from "../components/use-i18n";
import { useQuery } from "@tanstack/react-query";
import { useParams } from "react-router-dom";
import { PageFrame, PageHeader, PageState } from "../components/product/page";
import { SandboxTerminal } from "../components/sandbox-terminal";
import { createSandboxAccess } from "../lib/http-api";

export function RuntimeSandboxPage() {
  const { t } = useI18n();
  const { workspaceId = "", taskId = "" } = useParams();
  const access = useQuery({ queryKey: ["sandbox-access", workspaceId, taskId, "terminal"], queryFn: () => createSandboxAccess(workspaceId, taskId, "terminal"), retry: false, staleTime: Infinity });
  return <PageFrame variant="workbench" className="pb-5 [&>[data-slot=page-header]]:shrink-0">
    <PageHeader back={{ to: `/w/${workspaceId}/runtimes/${taskId}`, label: t("runtime.runtimeSandboxPage.backToRuntime") }} title={taskId} description={t("workflow.detail.agentRuntimeTerminal")} />
    {access.isLoading ? <PageState kind="loading" title={t("runtime.runtimeSandboxPage.establishingTerminalAccess")} /> : access.isError ? <PageState kind="error" title={t("runtime.runtimeSandboxPage.terminalTemporarilyUnavailable")} description={formatTranslatedError(t, access.error, "runtime.runtimeSandboxPage.checkThatTheRuntimeIsReady")} /> : <SandboxTerminal ariaLabel={t("workflow.detail.terminalValue1", { value1: taskId })} launchURL={access.data?.url} />}
  </PageFrame>;
}
