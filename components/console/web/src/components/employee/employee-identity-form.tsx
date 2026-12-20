import { useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { useSettingsMutation } from "../../lib/settings-mutation";
import { useI18n } from "../use-i18n";
import { SaveButton } from "../ui/save-button";
import { Input } from "../ui/input";
import { Textarea } from "../ui/textarea";
import { PageFormField } from "../product/page";
import { colleagueQueryKey, type ColleagueApi, type ColleagueScope, type Employee } from "../../store/colleague-store";
import { createRequestId } from "../../lib/request-id";

/** 基本信息只改身份字段；Prompt 与 Skills 必须经过训练确认，不能从这里绕过。 */
export function EmployeeIdentityForm({ employee, scope, api, onSaved }: { employee: Employee; scope: ColleagueScope; api: ColleagueApi; onSaved: () => void }) {
  const { t, formatError } = useI18n();
  const client = useQueryClient();
  const [name, setName] = useState(employee.name);
  const [responsibility, setResponsibility] = useState(employee.responsibility);
  const [key, setKey] = useState(createRequestId);
  const configuration = employee.configuration;
  const changed = name.trim() !== employee.name || responsibility.trim() !== employee.responsibility;
  const needsDefinition = Boolean(scope.workspaceId && !employee.shareAssetId && !employee.templateId);
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => api.save({ ...scope, employeeId: employee.id, expectedRevision: employee.revision, displayName: name.trim(), configuration: { ...configuration!, responsibility: responsibility.trim() }, idempotencyKey: key }),
    onSuccess: result => {
      client.setQueryData(colleagueQueryKey(scope, "employee", employee.id), result);
      void client.invalidateQueries({ queryKey: colleagueQueryKey(scope) });
      void client.invalidateQueries({ queryKey: ["marketplace-assets"] });
      if (result.shareAssetId) void client.invalidateQueries({ queryKey: ["marketplace-asset", result.shareAssetId] });
      void client.invalidateQueries({ queryKey: ["chat-mention-agents", scope.workspaceId] });
      onSaved();
    },
  });
  if (!configuration) return <p role="alert" className="text-sm text-destructive">{t("employee.platform.identity.unavailable")}</p>;
  return <form className="grid gap-5" onSubmit={event => { event.preventDefault(); if ((changed || needsDefinition) && name.trim() && !save.isPending) save.mutate(); }}>
    <PageFormField label={t("employee.platform.identity.name")} htmlFor="employee-identity-name"><Input id="employee-identity-name" maxLength={120} value={name} onChange={event => { setName(event.target.value); setKey(createRequestId()); save.reset(); }} /></PageFormField>
    <PageFormField label={t("employee.platform.identity.responsibility")} htmlFor="employee-identity-responsibility"><Textarea id="employee-identity-responsibility" rows={3} maxLength={4000} value={responsibility} onChange={event => { setResponsibility(event.target.value); setKey(createRequestId()); save.reset(); }} /></PageFormField>
    {save.isError && <p role="alert" className="text-xs text-destructive">{formatError(save.error, "agentCreate.saveFailed")}</p>}
    <SaveButton className="justify-self-start" pending={save.isPending} disabled={(!changed && !needsDefinition) || !name.trim()}>{t("employee.platform.identity.save")}</SaveButton>
  </form>;
}
