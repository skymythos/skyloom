import { useState } from "react";
import { useIsMutating, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import { PageFormField, PageSection } from "../components/product/page";
import { useI18n } from "../components/use-i18n";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { listArtifactEnvironmentValues, saveArtifactEnvironmentValue } from "../lib/environment-config-api";
import { beginMCPOAuth, getMCPConnectionStatus, isMCPMissingParameters, revokeMCPOAuth, type MCPAuthType, type MCPBindingInput } from "../lib/mcp-assets-api";
import { createRequestId } from "../lib/request-id";
import { ConnectorMetaCard, ConnectorMetaItem, ConnectorStatusBadge } from "./connectors/connector-dialog-chrome";
import { clearSubmittedValue, useConnectorDrafts } from "./connector-drafts";
import { connectorOAuthReturnTo, useConnectorOAuth } from "./connector-oauth";
import { connectorKeys } from "./connector-types";

type Props = {
  environmentReady?: boolean;
  binding: MCPBindingInput;
  draftKey: string;
  userId: string;
  workspaceName?: string;
  connectorEntryId: string;
  keys: string[];
  labels: Record<string, string>;
  authType: MCPAuthType;
};
type ValueSubmission = { key: string; draftKey: string; binding: MCPBindingInput; field: string; value: string; revision: number };

export function MCPConnectorParameters(props: Props) {
  const { binding, draftKey, userId } = props;
  const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const drafts = useConnectorDrafts();
  const keys = props.keys;
  const statusKey = ["connector-mcp-values", binding.workspaceId, binding.assetId, binding.version, binding.environmentId, userId];
  const statuses = useQuery({ queryKey: statusKey, queryFn: () => listArtifactEnvironmentValues({ artifactKind: "mcp", artifactId: binding.assetId, artifactVersion: binding.version, workspaceId: binding.workspaceId, environmentId: binding.environmentId }), enabled: keys.length > 0, retry: false });
  const mutationKey = ["connector-write", drafts.scope, draftKey];
  const busy = useIsMutating({ mutationKey, exact: true }) > 0;
  const save = useSettingsMutation({ meta: { feedback: { error: "inline", success: (result: { key: string }) => `${result.key}: ${t("feedback.settingsSaved")}` } }, mutationKey, mutationFn: (submission: ValueSubmission) => saveArtifactEnvironmentValue({ artifactKind: "mcp", artifactId: submission.binding.assetId, artifactVersion: submission.binding.version, workspaceId: submission.binding.workspaceId, environmentId: submission.binding.environmentId, key: submission.field, value: submission.value, expectedRevision: submission.revision }),
    onSuccess: (result, submitted) => {
      drafts.update(submitted.draftKey, current => clearSubmittedValue(current, submitted.field, submitted.value));
      queryClient.setQueryData(statusKeyFor(drafts.scope, userId, submitted.binding), (current: Array<{ key: string; configured: boolean; revision: number }> | undefined) => [...(current ?? []).filter(item => item.key !== result.key), result]);
      void queryClient.invalidateQueries({ predicate: query => sameStoredMCPValueScope(query.queryKey, submitted.binding, userId) });
    },
  });
  const submit = (field: string) => {
    const value = drafts.get(draftKey).values[field] ?? "";
    if (!value || busy || !statuses.isSuccess) return;
    save.mutate({ key: draftKey, draftKey, binding: { ...binding }, field, value, revision: statuses.data.find(item => item.key === field)?.revision ?? 0 });
  };
  const configured = (keys.length === 0 || statuses.isSuccess && keys.every(key => statuses.data?.find(item => item.key === key)?.configured)) && props.environmentReady !== false;
  return <>
    {keys.length > 0 && <PageSection title={t("connectors.mcp.parameters")} description={<>{t("connectors.lifecycle.parametersHelp")}<br />{t("connectors.lifecycle.parametersReuse")}</>}>
      {statuses.isError && <p role="alert" className="text-xs text-destructive">{formatError(statuses.error, "connectors.mcp.parametersFailed")}</p>}
      <div className="grid gap-5">{keys.map(field => <ParameterField key={field} field={field} label={props.labels[field] || field} value={drafts.get(draftKey).values[field] ?? ""} configured={Boolean(statuses.data?.find(item => item.key === field)?.configured)} pending={save.isPending && save.variables?.draftKey === draftKey && save.variables.field === field} disabled={busy || !statuses.isSuccess} onChange={value => { drafts.update(draftKey, current => ({ ...current, values: { ...current.values, [field]: value } })); }} onSave={() => submit(field)} />)}</div>
      {save.isError && save.variables?.draftKey === draftKey && <p role="alert" className="mt-3 text-xs text-destructive">{formatError(save.error, "connectors.mcp.saveFailed")}</p>}
    </PageSection>}
    <MCPAuthorization environmentReady={props.environmentReady !== false} binding={binding} draftKey={draftKey} connectorEntryId={props.connectorEntryId} userId={userId} workspaceName={props.workspaceName} scope={drafts.scope} authType={props.authType} configured={configured} />
  </>;
}

function statusKeyFor(scope: string, userId: string, binding: MCPBindingInput) {
  return ["connector-mcp-values", binding.workspaceId, binding.assetId, binding.version, binding.environmentId, userId];
}
function toolKey(scope: string, userId: string, binding: MCPBindingInput) {
  return ["mcp-tool-catalog", scope, userId, binding.workspaceId, binding.assetId, binding.version, binding.environmentId];
}

function sameStoredMCPValueScope(key: readonly unknown[], binding: MCPBindingInput, userId: string) {
  if (key[0] === "connector-mcp-values" || key[0] === "mcp-oauth-status") return key[2] === binding.assetId && key[4] === binding.environmentId && key[5] === userId;
  if (key[0] === "mcp-tool-catalog") return key[2] === userId && key[4] === binding.assetId && key[6] === binding.environmentId;
  return false;
}

function ParameterField({ field, label, value, configured, pending, disabled, onChange, onSave }: { field: string; label: string; value: string; configured: boolean; pending: boolean; disabled: boolean; onChange: (value: string) => void; onSave: () => void }) {
  const { t } = useI18n();
  const id = `connector-mcp-${field}`;
  return (
    <PageFormField
      htmlFor={id}
      label={label}
      aside={<ConnectorStatusBadge tone={configured ? "success" : "muted"} label={t(configured ? "connectors.mcp.configured" : "connectors.mcp.unconfigured")} />}
      hint={<code className="font-mono text-xs">{field}</code>}
    >
      <div className="flex min-w-0 gap-2">
        <Input id={id} type="password" autoComplete="new-password" value={value} placeholder={t("connectors.mcp.newValue")} disabled={disabled} onChange={event => onChange(event.target.value)} />
        <SaveButton type="button" variant="outline" pending={pending} disabled={disabled || !value} onClick={onSave}>{t("connectors.mcp.save")}</SaveButton>
      </div>
    </PageFormField>
  );
}

function MCPAuthorization({ environmentReady, binding, draftKey, connectorEntryId, userId, workspaceName, scope, authType, configured }: { environmentReady: boolean; binding: MCPBindingInput; draftKey: string; connectorEntryId: string; userId: string; workspaceName?: string; scope: string; authType: MCPAuthType; configured: boolean }) {
  const { t, formatError } = useI18n();
  const queryClient = useQueryClient();
  const statusKey = connectorKeys.mcpStatus(binding.workspaceId, binding.assetId, binding.version, binding.environmentId, userId);
  const status = useQuery({ queryKey: statusKey, queryFn: () => getMCPConnectionStatus(t, binding, createRequestId()), enabled: (authType === "oauth" || authType === "enterprise_connector") && environmentReady, retry: false });
  const oauth = useConnectorOAuth(() => queryClient.invalidateQueries({ queryKey: statusKey }), draftKey);
  const [revokeTarget, setRevokeTarget] = useState<MCPBindingInput | null>(null);
  const mutationKey = ["connector-write", scope, draftKey];
  const busy = useIsMutating({ mutationKey, exact: true }) > 0;
  const revoke = useMutation({ mutationKey, mutationFn: (target: MCPBindingInput) => revokeMCPOAuth(t, target, createRequestId()), onSuccess: (_, target) => { setRevokeTarget(null); void queryClient.invalidateQueries({ queryKey: connectorKeys.mcpStatus(target.workspaceId, target.assetId, target.version, target.environmentId, userId) }); void queryClient.invalidateQueries({ queryKey: toolKey(scope, userId, target) }); } });
  const authorized = status.isSuccess && (status.data.authStatus === "authorized" || status.data.authStatus === "connected");
  const missingParameters = isMCPMissingParameters(status.error);
  const statusText = !environmentReady
    ? t("connectors.mcp.credentialMissing")
    : status.isPending
      ? t("common.loading")
      : missingParameters
        ? t("connectors.mcp.credentialMissing")
        : status.isError
          ? t("connectors.unknown")
          : authorized
            ? t("connectors.mcp.authorized")
            : t("connectors.mcp.pending");

  if (authType === "enterprise_connector") {
    const enterpriseStatusText = !environmentReady
      ? t("connectors.mcp.credentialMissing")
      : status.isPending
        ? t("common.loading")
        : missingParameters
          ? t("connectors.mcp.credentialMissing")
          : status.isError
            ? t("connectors.unknown")
            : authorized
              ? t("connectors.authorized")
              : t("connectors.mcp.pending");
    return <PageSection title={t("connectors.mcp.authorization")}>
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border-card bg-surface-subtle px-4 py-3">
        <div role="status">
          <ConnectorStatusBadge tone={authorized ? "success" : "muted"} label={enterpriseStatusText} />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" disabled={status.isFetching || busy} onClick={() => void status.refetch()}>{t("mcp.gateway.refresh")}</Button>
          <Button asChild variant={authorized ? "outline" : "default"}>
            <Link to={`/w/${encodeURIComponent(binding.workspaceId)}/connectors?type=enterprise`}>{t("connectors.mcp.manageEnterpriseAuthorization")}</Link>
          </Button>
        </div>
      </div>
      <p className="mt-3 text-xs leading-5 text-muted-foreground">{t("connectors.mcp.enterpriseAuthHelp")}</p>
      {status.isError && !missingParameters && <p role="alert" className="mt-3 text-xs text-destructive">{formatError(status.error, "connectors.mcp.statusFailed")}</p>}
    </PageSection>;
  }
  if (authType !== "oauth") {
    return (
      <PageSection title={t("connectors.mcp.authorization")}>
        <div role="status">
          <ConnectorStatusBadge tone={configured ? "success" : "muted"} label={t(configured ? "connectors.mcp.credentialReady" : "connectors.mcp.credentialMissing")} />
        </div>
      </PageSection>
    );
  }
  return <PageSection title={t("connectors.mcp.authorization")}>
    <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-border-card bg-surface-subtle px-4 py-3">
      <div role="status">
        <ConnectorStatusBadge tone={authorized ? "success" : "muted"} label={statusText} />
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" disabled={status.isFetching || busy} onClick={() => void status.refetch()}>{t("mcp.gateway.refresh")}</Button>
        {authorized && <Button variant="destructive-ghost" disabled={busy || oauth.pending} onClick={() => setRevokeTarget({ ...binding })}>{t("connectors.mcp.revoke")}</Button>}
        <Button variant={authorized ? "outline" : "default"} disabled={!configured || busy || oauth.pending || status.isPending || status.isError} onClick={() => void oauth.start(() => beginMCPOAuth(t, { ...binding, returnTo: connectorOAuthReturnTo(binding.workspaceId, connectorEntryId) }, createRequestId()))}>{t("connectors.mcp.authorize")}</Button>
      </div>
    </div>
    {status.isError && !missingParameters && <p role="alert" className="mt-3 text-xs text-destructive">{formatError(status.error, "connectors.mcp.statusFailed")}</p>}
    {oauth.error != null && <p role="alert" className="mt-3 text-xs text-destructive">{formatError(oauth.error, "connectors.mcp.oauthFailed")}</p>}
    {oauth.url && <p className="mt-3 break-all text-xs"><a className="text-primary underline" href={oauth.url} target="_blank" rel="noopener noreferrer">{t("connectors.mcp.authorize")}</a></p>}
    {revoke.isError && <p role="alert" className="mt-3 text-xs text-destructive">{formatError(revoke.error, "connectors.mcp.oauthFailed")}</p>}
    <Dialog open={Boolean(revokeTarget)} layer="nested" tone="warning" title={t("connectors.lifecycle.revokeTitle")} onClose={() => setRevokeTarget(null)} closeDisabled={revoke.isPending} footer={<><Button variant="outline" onClick={() => setRevokeTarget(null)} disabled={revoke.isPending}>{t("connectors.mcp.cancel")}</Button><Button variant="destructive" disabled={revoke.isPending || !revokeTarget} onClick={() => revokeTarget && revoke.mutate(revokeTarget)}>{t("connectors.mcp.revoke")}</Button></>}>
      <p className="mb-3 text-xs leading-5 text-muted-foreground">{t("connectors.lifecycle.revokeHelp")}</p>
      {revokeTarget && (
        <ConnectorMetaCard>
          <ConnectorMetaItem label={t("connectors.personal.workspace")}>{workspaceName || revokeTarget.workspaceId}</ConnectorMetaItem>
        </ConnectorMetaCard>
      )}
    </Dialog>
  </PageSection>;
}
