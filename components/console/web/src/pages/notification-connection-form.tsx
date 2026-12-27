import { useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "react-router-dom";
import type { NotificationConnection } from "../api/generated/models";
import { PageFormField, PageFormGrid } from "../components/product/page";
import { Button } from "../components/ui/button";
import { SaveButton } from "../components/ui/save-button";
import { useSettingsMutation } from "../lib/settings-mutation";
import { Dialog } from "../components/ui/dialog";
import { Input } from "../components/ui/input";
import { Textarea } from "../components/ui/textarea";
import { Switch } from "../components/ui/switch";
import { MultiSelect } from "../components/ui/multi-select";
import { SelectControl } from "../components/ui/select";
import { useI18n } from "../components/use-i18n";
import { formatWorkspaceName } from "../lib/workspace-name";
import type { ManagedWorkspace } from "../lib/types";
import { connectionKeys, listNotificationOAuthOptions, saveNotificationConnection, validConnection } from "../lib/notification-connections";
import { classifyError } from "../lib/query-feedback";

export function NotificationConnectionForm({ initial, workspaces, onClose }: { initial: NotificationConnection; workspaces: ManagedWorkspace[]; onClose: () => void }) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const [draft, setDraft] = useState(initial);
  const [secret, setSecret] = useState("");
  const [fields, setFields] = useState(initial.allowedFields.join("\n"));
  const value = { ...draft, allowedFields: fields.split("\n").map(field => field.trim()).filter(Boolean) };
  const save = useSettingsMutation({ mutationFn: () => saveNotificationConnection(value, secret), onSuccess: async () => { setSecret(""); await client.invalidateQueries({ queryKey: connectionKeys.root }); onClose(); }, meta: { feedback: { error: "inline" } } });
  const set = (patch: Partial<NotificationConnection>) => setDraft(current => ({ ...current, ...patch }));
  const conflict = save.isError && classifyError(save.error) === "conflict";
  const oauth = useQuery({ queryKey: [...connectionKeys.root, "oauth-options", draft.workspaceId], queryFn: () => listNotificationOAuthOptions(draft.workspaceId!), enabled: draft.scope === "workspace" && draft.authType === "oauth2", retry: false });
  const oauthUnavailable = draft.authType === "oauth2" && (oauth.isPending || oauth.isError || !oauth.data?.some(option => option.id === draft.oauthConnectorId));
  const formats = ["event", "slack_webhook", "slack_api", "lark_webhook", "lark_api", "dingtalk_webhook", "wecom_webhook"] as const;
  const authTypes: NotificationConnection["authType"][] = (["hmac", "bearer", "header", "basic", "none", ...(draft.scope === "workspace" ? ["oauth2" as const] : []), ...(draft.messageFormat === "lark_webhook" ? ["lark_signature" as const] : []), ...(draft.messageFormat === "dingtalk_webhook" ? ["dingtalk_signature" as const] : [])]);
  const secretLabel = (draft.authType === "hmac" || draft.authType === "lark_signature" || draft.authType === "dingtalk_signature") ? "automation.notify.secret" : draft.authType === "basic" ? "automation.notify.password" : "automation.notify.token";
  return <Dialog open title={t(initial.revision ? "automation.notify.edit" : "automation.notify.create")} onClose={onClose} closeDisabled={save.isPending} busy={save.isPending}
    footer={<><Button variant="outline" disabled={save.isPending} onClick={onClose}>{t("agents.action.cancel")}</Button><SaveButton type="button" pending={save.isPending} disabled={!validConnection(value, secret) || conflict || oauthUnavailable} onClick={() => save.mutate()} /></>}>
    <fieldset disabled={save.isPending} className="grid min-w-0 gap-5">
      <PageFormGrid>
        <PageFormField label={t("automation.notify.name")} htmlFor="connection-name"><Input id="connection-name" value={draft.name} maxLength={200} onChange={event => set({ name: event.target.value })} /></PageFormField>
        <PageFormField label={t("automation.notify.messageFormat")}><SelectControl ariaLabel={t("automation.notify.messageFormat")} value={draft.messageFormat} placeholder={t("automation.notify.messageFormat")} options={formats.map(type => ({ value: type, label: t(`automation.notify.format.${type}`) }))} onChange={format => {
          const messageFormat = format as NotificationConnection["messageFormat"];
          const authType = format.endsWith("_api") ? "bearer" : format === "event" ? "hmac" : "none";
          const responseType = format.startsWith("slack") ? "slack" : format.startsWith("lark") ? "lark" : format.startsWith("dingtalk") ? "dingtalk" : format.startsWith("wecom") ? "wecom" : "http";
          setSecret(""); set({ messageFormat, messageTemplate: format === "event" ? "" : draft.messageTemplate, receiverId: "", urlConfigured: false, url: format === "slack_api" ? "https://slack.com/api/chat.postMessage" : format === "lark_api" ? "https://open.feishu.cn/open-apis/im/v1/messages?receive_id_type=chat_id" : "", authType, headerName: "", username: "", secretConfigured: false, oauthConnectorId: "", responseType });
        }} /></PageFormField>
        <PageFormField label={t("automation.notify.url")} htmlFor="connection-url"><Input id="connection-url" type="url" autoComplete="off" spellCheck={false} maxLength={4096} value={draft.url} placeholder={initial.urlConfigured ? t("automation.notify.urlConfigured") : "https://"} onChange={event => set({ url: event.target.value })} /></PageFormField>
        <PageFormField label={t("automation.notify.authType")}><SelectControl ariaLabel={t("automation.notify.authType")} value={draft.authType} placeholder={t("automation.notify.authType")} options={authTypes.map(type => ({ value: type, label: t(`automation.notify.auth.${type}`) }))} onChange={type => {
          const authType = type as NotificationConnection["authType"];
          setSecret(""); set({ authType, oauthConnectorId: authType === "oauth2" ? initial.oauthConnectorId ?? "" : "", headerName: authType === "header" ? initial.headerName ?? "" : "", username: authType === "basic" ? initial.username ?? "" : "", secretConfigured: authType === initial.authType && initial.secretConfigured });
        }} /></PageFormField>
        {draft.authType === "oauth2" && <PageFormField label={t("automation.notify.oauthConnector")}><SelectControl ariaLabel={t("automation.notify.oauthConnector")} value={draft.oauthConnectorId ?? ""} placeholder={t("automation.notify.oauthConnector")} options={(oauth.data ?? []).map(option => ({ value: option.id, label: option.name }))} onChange={oauthConnectorId => set({ oauthConnectorId })} /><p className="text-xs text-muted-foreground">{t("automation.notify.oauthHint")} <Link className="underline" target="_blank" rel="noopener noreferrer" to={`/w/${draft.workspaceId}/connectors`}>{t("automation.notify.oauthManage")}</Link></p>{oauth.isError && <p role="alert" className="text-xs text-destructive">{formatError(oauth.error)}</p>}{oauth.isSuccess && oauth.data.length === 0 && <p role="status" className="text-xs text-muted-foreground">{t("automation.notify.oauthEmpty")}</p>}</PageFormField>}
        {draft.authType === "header" && <PageFormField label={t("automation.notify.headerName")} htmlFor="connection-header"><Input id="connection-header" value={draft.headerName ?? ""} maxLength={100} onChange={event => set({ headerName: event.target.value })} /></PageFormField>}
        {draft.authType === "basic" && <PageFormField label={t("automation.notify.username")} htmlFor="connection-username"><Input id="connection-username" autoComplete="off" value={draft.username ?? ""} maxLength={200} onChange={event => set({ username: event.target.value })} /></PageFormField>}
        {draft.authType !== "none" && draft.authType !== "oauth2" && <PageFormField label={t(secretLabel)} htmlFor="connection-secret"><Input id="connection-secret" type="password" autoComplete="new-password" value={secret} placeholder={draft.secretConfigured ? t("automation.notify.secretConfigured") : undefined} onChange={event => setSecret(event.target.value)} />{draft.authType === "hmac" && <p className="text-xs text-muted-foreground">{t("automation.notify.secretHint")}</p>}</PageFormField>}
        {draft.messageFormat.endsWith("_api") && <PageFormField label={t("automation.notify.receiver")} htmlFor="connection-receiver"><Input id="connection-receiver" value={draft.receiverId ?? ""} maxLength={200} onChange={event => set({ receiverId: event.target.value })} /></PageFormField>}
        {draft.messageFormat !== "event" && <PageFormField label={t("automation.notify.messageTemplate")} htmlFor="connection-template"><Textarea id="connection-template" rows={3} maxLength={4096} value={draft.messageTemplate ?? ""} placeholder={t("automation.notify.templatePlaceholder")} onChange={event => set({ messageTemplate: event.target.value })} /><p className="text-xs text-muted-foreground">{t("automation.notify.templateHint")}</p></PageFormField>}
        {draft.messageFormat === "event" && <PageFormField label={t("automation.notify.responseType")}><SelectControl ariaLabel={t("automation.notify.responseType")} value={draft.responseType} placeholder={t("automation.notify.responseType")} options={(["http", "slack", "lark", "dingtalk", "wecom"] as const).map(type => ({ value: type, label: t(`automation.notify.response.${type}`) }))} onChange={type => set({ responseType: type as NotificationConnection["responseType"] })} /></PageFormField>}
        <PageFormField label={t("automation.notify.allowedFields")} htmlFor="connection-fields"><Textarea id="connection-fields" rows={4} value={fields} onChange={event => setFields(event.target.value)} /><p className="text-xs text-muted-foreground">{t("automation.notify.fieldsHint")}</p></PageFormField>
        {draft.scope === "platform" && <PlatformAccess value={draft} workspaces={workspaces} set={set} />}
        <label className="flex items-center gap-2 text-xs"><Switch checked={draft.enabled} onCheckedChange={enabled => set({ enabled })} />{t("automation.notify.enabled")}</label>
      </PageFormGrid>
      <p className="text-xs text-muted-foreground">{t("automation.notify.retryHint")}</p>
      {save.isError && <p role="alert" className="text-xs text-destructive">{conflict ? t("automation.notify.conflict") : formatError(save.error)}</p>}
      {conflict && <Button variant="outline" onClick={onClose}>{t("automation.notify.reload")}</Button>}
    </fieldset>
  </Dialog>;
}

function PlatformAccess({ value, workspaces, set }: { value: NotificationConnection; workspaces: ManagedWorkspace[]; set: (patch: Partial<NotificationConnection>) => void }) {
  const { t } = useI18n();
  const options = workspaces.map(workspace => ({ value: workspace.id, label: formatWorkspaceName(t, workspace.name, workspace.public) }));
  for (const id of value.allowedWorkspaces) if (!options.some(option => option.value === id)) options.push({ value: id, label: id });
  return <PageFormField label={t("automation.notify.workspaces")}>
    <label className="flex items-center gap-2 text-xs"><Switch checked={value.allWorkspaces} onCheckedChange={allWorkspaces => set({ allWorkspaces, allowedWorkspaces: [] })} />{t("automation.notify.allWorkspaces")}</label>
    {!value.allWorkspaces && <MultiSelect placeholder={t("automation.notify.workspaces")} label={t("automation.notify.workspaces")} options={options} value={value.allowedWorkspaces} display="tags" searchable onValueChange={allowedWorkspaces => set({ allowedWorkspaces })} />}
  </PageFormField>;
}
