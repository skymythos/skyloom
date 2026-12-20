import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { SelectControl } from "../components/ui/select";
import { Button } from "../components/ui/button";
import { useI18n } from "../components/use-i18n";
import {
  beginGitAuthorization, getUserGitCredentials, getUserLLMCredentials, listAllAvailableModels, listGitConnectors,
} from "../lib/http-api";
import { useCurrentIdentity } from "../lib/auth-api";
import { getHiddenOnboardingConnectors } from "../lib/onboarding-api";
import type { GitConnector, UserGitCredentialStatus } from "../lib/types";

import { ModelCredentialStatus } from "./connector-credential-dialog";
import { ConnectorOAuthProvider, connectorOAuthReturnTo, useConnectorOAuth } from "./connector-oauth";
import { connectorKeys } from "./connector-types";

export function OnboardingPersonalConnectors(props: { kind: "git" | "llm"; workspaceId: string }) { return <ConnectorOAuthProvider><PersonalConnectors {...props} /></ConnectorOAuthProvider>; }

function PersonalConnectors({ kind, workspaceId }: { kind: "git" | "llm"; workspaceId: string }) {
  const { t } = useI18n();
  const [selectedId, setSelectedId] = useState("");
  const policies = useQuery({ queryKey: ["onboarding", workspaceId, "hidden-connectors"], queryFn: () => getHiddenOnboardingConnectors(workspaceId), retry: false });
  const sites = useQuery({ queryKey: ["git-connectors", "available"], queryFn: listGitConnectors, enabled: kind === "git" });
  const identity = useCurrentIdentity({ enabled: kind === "git" });
  const userId = identity.data?.userId ?? "";
  const gitKeys = useQuery({ queryKey: connectorKeys.git(userId), queryFn: () => getUserGitCredentials(), enabled: kind === "git" && Boolean(userId) });
  const models = useQuery({ queryKey: ["onboarding", "models", "available"], queryFn: () => listAllAvailableModels(""), enabled: kind === "llm" });
  const llmKeys = useQuery({ queryKey: ["user", "llm-credentials", workspaceId], queryFn: () => getUserLLMCredentials(undefined, workspaceId), enabled: kind === "llm" });
  const hidden = new Set(policies.data?.ids);
  const choices = kind === "git"
    ? (sites.data ?? []).filter(site => site.enabled && !hidden.has(`git-${site.id}`)).map(site => ({ value: site.id, label: site.name }))
    : [...new Map((models.data ?? []).filter(model => !hidden.has(`llm-${model.gatewayId}`)).map(model => [model.gatewayId, { value: model.gatewayId, label: model.gatewayName }])).values()];
  const relevant = kind === "git" ? [policies, sites, identity, gitKeys] : [policies, models, llmKeys];
  if (relevant.some(query => query.isError)) return <div className="grid gap-3"><p role="alert" className="text-sm text-destructive">{t("onboarding.loadError")}</p><Button variant="outline" onClick={() => void Promise.all(relevant.map(query => query.refetch()))}>{t("common.retry")}</Button></div>;
  if (relevant.some(query => query.isPending)) return <p role="status" className="text-sm text-muted-foreground">{t("common.loading")}</p>;
  const selected = choices.find(item => item.value === selectedId) ?? choices[0];
  if (!selected) return <p role="status" className="border-y border-border py-6 text-sm text-muted-foreground">{t(kind === "git" ? "onboarding.noGit" : "onboarding.noLLM")}</p>;
  const site = sites.data?.find(item => item.id === selected.value);
  return <div className="max-w-xl">
    <label className="grid gap-2 text-xs font-medium">
      <span>{t(kind === "git" ? "onboarding.selectGit" : "onboarding.selectLLM")}</span>
      <SelectControl ariaLabel={t(kind === "git" ? "onboarding.selectGit" : "onboarding.selectLLM")} placeholder={t(kind === "git" ? "onboarding.selectGit" : "onboarding.selectLLM")} value={selected.value} options={choices} onChange={setSelectedId} />
    </label>
    {kind === "git" && site ? <PersonalGitAuthorization key={site.id} connector={site} workspaceId={workspaceId} userId={userId} status={gitKeys.data?.find(key => key.connectorId === site.id)} />
      : <div className="mt-5"><ModelCredentialStatus credential={llmKeys.data?.find(key => key.gatewayId === selected.value)} /></div>}
    {kind === "git" && <p className="mt-5 text-xs leading-5 text-muted-foreground">{t("onboarding.credentialNotice")}</p>}
  </div>;
}

function PersonalGitAuthorization({ connector, workspaceId, userId, status }: { connector: GitConnector; workspaceId: string; userId: string; status?: UserGitCredentialStatus }) {
  const { t } = useI18n();
  const client = useQueryClient();
  const oauth = useConnectorOAuth(async () => {
    await Promise.all([client.invalidateQueries({ queryKey: connectorKeys.git(userId) }), client.invalidateQueries({ queryKey: ["user", "git-credentials"] }), client.invalidateQueries({ queryKey: ["git-repositories"] })]);
  }, `git:${connector.id}`);
  return <div className="mt-5 grid gap-3"><p className="text-sm">{t(status?.configured && !status.needsReauthorization ? "catalog.connectorsPage.authorized" : "catalog.connectorsPage.notAuthorized")}</p>
    <Button disabled={oauth.pending} onClick={() => void oauth.start(async () => ({ url: (await beginGitAuthorization({ connectorId: connector.id, returnTo: connectorOAuthReturnTo(workspaceId, `git:${connector.id}`) })).authorizationUrl }))}>{t(status?.configured ? "connectors.personal.reauthorizeAction" : "connectors.personal.authorize")}</Button>
    {oauth.url && <div><a className="text-xs text-primary underline" href={oauth.url} target="_blank" rel="noopener noreferrer">{t("connectors.personal.oauthFallback")}</a> <Button variant="outline" size="sm" onClick={() => { void client.invalidateQueries({ queryKey: connectorKeys.git(userId) }); void client.invalidateQueries({ queryKey: ["user", "git-credentials"] }); void client.invalidateQueries({ queryKey: ["git-repositories"] }); }}>{t("connectors.personal.refresh")}</Button></div>}
    {oauth.error != null && <p role="alert" className="text-xs text-destructive">{t("connectors.personal.gitOAuthFailed")}</p>}
  </div>;
}
