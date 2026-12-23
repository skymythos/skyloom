import { useMemo } from "react";
import { useIsMutating, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { useSettingsDraftNavigation } from "../components/settings-draft-navigation";
import { useI18n } from "../components/use-i18n";
import { deleteEnvironmentVariable, type EnvironmentVariable, type EnvironmentVariableDraft } from "./environment-config-api";
import { environmentVariableDrafts, newEnvironmentVariable } from "./environment-variable-draft";
import { usePersonalEnvironmentDrafts } from "./personal-environment-drafts";
import { personalVariableChanged, savePersonalEnvironmentVariables } from "./personal-environment-save";
import { useSettingsMutation } from "./settings-mutation";
import { EnvironmentVariableSaveError } from "./environment-variable-save";
import { formatTranslatedError } from "./i18n-errors";

type Submission = { drafts: EnvironmentVariableDraft[]; notify: boolean; after?: () => void };
const valuesKey = (environmentId: string, userId: string) => ["environment-config", "variables", environmentId, userId];
function refreshPersonalConsumers(client: QueryClient, userId: string) {
  void client.invalidateQueries({ predicate: query => {
    const key = query.queryKey;
    if (key[0] === "mcp-oauth-status" || key[0] === "connector-mcp-values") return key[5] === userId;
    if (key[0] === "mcp-tool-catalog") return key[2] === userId;
    return key[0] === "fusion-agents";
  } });
}

export function usePersonalEnvironmentVariables(workspaceId: string, userId: string, environmentId: string, variables: EnvironmentVariable[]) {
  const { t } = useI18n();
  const client = useQueryClient();
  const { drafts, store, scope } = usePersonalEnvironmentDrafts(workspaceId, userId, environmentId);
  const key = valuesKey(environmentId, userId);
  const get = (name: string, secret = true): EnvironmentVariableDraft => drafts[name] ?? environmentVariableDrafts(variables.filter(variable => variable.key === name))[0] ?? { ...newEnvironmentVariable(name), secret };
  const dirtyKeys = Object.keys(drafts).filter(name => personalVariableChanged(drafts[name], variables.find(variable => variable.key === name)));
  const mutation = useSettingsMutation({
    mutationKey: ["personal-environment-write", userId, environmentId],
    meta: { feedback: { error: "inline", success: (result: { notify: boolean }) => result.notify ? t("feedback.settingsSaved") : undefined } },
    mutationFn: async (input: Submission) => {
      const valid = scope.capture();
      const guard = () => scope.assertCurrent(valid);
      const known = client.getQueryData<EnvironmentVariable[]>(key) ?? variables;
      const saved = await savePersonalEnvironmentVariables(environmentId, input.drafts, known, guard, variable => {
        store.submitted(Object.fromEntries(input.drafts.filter(draft => draft.key === variable.key).map(draft => [draft.key, draft])));
        client.setQueryData<EnvironmentVariable[]>(key, current => [...(current ?? known).filter(item => item.key !== variable.key), variable]);
      });
      return { saved, notify: input.notify };
    },
    onSuccess: (result, input) => {
      client.setQueryData(key, result.saved);
      refreshPersonalConsumers(client, userId);
      void client.invalidateQueries({ queryKey: key });
      input.after?.();
    },
    onError: () => refreshPersonalConsumers(client, userId),
  });
  const pending = useIsMutating({ mutationKey: ["personal-environment-write", userId, environmentId] }) > 0;
  const copy = useMemo(() => ({ title: t("personalEnvironment.leaveTitle"), description: t("personalEnvironment.leaveHelp"), leaveLabel: t("personalEnvironment.leave") }), [t]);
  useSettingsDraftNavigation(dirtyKeys.length > 0, pending, copy, retainsPersonalDraft);
  return { drafts, dirtyKeys, pending, get, error: mutation.variables?.notify ? personalEnvironmentSaveMessage(t, mutation.error) : "",
    change: (name: string, draft?: EnvironmentVariableDraft) => { mutation.reset(); store.update(name, draft); },
    save: (keys: string[], after?: () => void) => { if (!pending) mutation.mutate({ drafts: keys.map(name => get(name)), notify: true, after }); },
    create: (drafts: EnvironmentVariableDraft[]) => mutation.mutateAsync({ drafts, notify: false }),
  };
}

function retainsPersonalDraft(current: { pathname: string }, next: { pathname: string }) {
  const match = current.pathname.match(/^\/w\/([^/]+)\/(connectors|personal-environment)$/);
  return Boolean(match && ["connectors", "personal-environment"].some(page => next.pathname === `/w/${match[1]}/${page}`));
}
function personalEnvironmentSaveMessage(t: ReturnType<typeof useI18n>["t"], error: Error | null) {
  if (!error) return "";
  if (error instanceof EnvironmentVariableSaveError && error.written.length) return t("personalEnvironment.partial", { keys: error.written.map(variable => variable.key).join(", ") });
  return formatTranslatedError(t, error instanceof EnvironmentVariableSaveError ? error.cause : error, "agents.environments.dialog.saveFailed");
}

export function usePersonalVariableDeletion(workspaceId: string, userId: string, environmentId: string) {
  const client = useQueryClient();
  const { store } = usePersonalEnvironmentDrafts(workspaceId, userId, environmentId);
  return useSettingsMutation({
    mutationKey: ["personal-environment-write", userId, environmentId], meta: { feedback: { success: "personalEnvironment.deleted", error: "inline" } },
    mutationFn: (variable: EnvironmentVariable) => deleteEnvironmentVariable({ environmentId, key: variable.key, expectedRevision: variable.revision }),
    onSuccess: (_, variable) => {
      store.update(variable.key);
      client.setQueryData<EnvironmentVariable[]>(valuesKey(environmentId, userId), current => current?.filter(item => item.key !== variable.key));
      refreshPersonalConsumers(client, userId);
    },
  });
}
export type PersonalEnvironmentEditor = ReturnType<typeof usePersonalEnvironmentVariables>;
