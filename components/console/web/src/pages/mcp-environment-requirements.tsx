import { useQuery } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { PersonalEnvironmentFields } from "../components/fusion-agents/personal-environment-fields";
import { PageSection, PageState } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useI18n } from "../components/use-i18n";
import { getPersonalLogicalEnvironment, listEnvironmentVariables } from "../lib/environment-config-api";
import { personalEnvironmentPath, type PersonalMCPRequirement } from "../lib/personal-environment-requirements";
import { usePersonalEnvironmentVariables } from "../lib/use-personal-environment-variables";

export function useMCPEnvironmentReadiness(keys: string[], userId: string) {
  const personal = useQuery({ queryKey: ["environment-config", "personal", userId], queryFn: () => getPersonalLogicalEnvironment(), enabled: keys.length > 0 && !!userId, staleTime: Infinity, retry: false });
  const variables = useQuery({ queryKey: ["environment-config", "variables", personal.data?.id, userId], queryFn: () => listEnvironmentVariables(personal.data!.id), enabled: keys.length > 0 && !!userId && personal.isSuccess, retry: false });
  const ready = keys.length === 0 || variables.isSuccess && keys.every(key => variables.data.find(variable => variable.key === key)?.resolution.status === "resolved");
  return { ready, personal, variables };
}

type Props = { mcp: PersonalMCPRequirement; workspaceId: string; userId: string; state: ReturnType<typeof useMCPEnvironmentReadiness> };
export function MCPEnvironmentRequirements(props: Props) {
  const { mcp, workspaceId, state } = props;
  const { t, formatError } = useI18n();
  if (!mcp.variables.length) return null;
  const error = state.personal.error || state.variables.error;
  const checking = state.personal.isPending || state.personal.isSuccess && state.variables.isPending;
  return <PageSection title={t("mcp.binding.requiredEnvironmentVariables")} description={t("mcp.binding.personalEnvironmentHelp")} actions={<Button asChild variant="outline" size="sm"><Link to={personalEnvironmentPath(workspaceId, mcp.id)}>{t("personalEnvironment.manage")}</Link></Button>}>
    {checking && <PageState kind="loading" title={t("common.loading")} />}
    {error && <p role="alert" className="text-xs text-destructive">{formatError(error)} <Button size="sm" variant="link" onClick={() => void (state.personal.isError ? state.personal.refetch() : state.variables.refetch())}>{t("common.retry")}</Button></p>}
    {state.personal.data && state.variables.isSuccess && <MCPEnvironmentForm {...props} />}
  </PageSection>;
}
function MCPEnvironmentForm({ mcp, workspaceId, userId, state }: Props) {
  const { t } = useI18n();
  const editor = usePersonalEnvironmentVariables(workspaceId, userId, state.personal.data!.id, state.variables.data!);
  const keys = mcp.variables.map(variable => variable.key);
  return <div className="grid gap-4">
    <PersonalEnvironmentFields fields={mcp.variables} variables={state.variables.data!} editor={editor} />
    {editor.error && <p role="alert" className="text-xs text-destructive">{editor.error}</p>}
    <div className="flex justify-end"><SaveButton type="button" pending={editor.pending} disabled={!editor.dirtyKeys.some(key => keys.includes(key))} onClick={() => editor.save(keys)}>{t("personalEnvironment.save")}</SaveButton></div>
  </div>;
}
