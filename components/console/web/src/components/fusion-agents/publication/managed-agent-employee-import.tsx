import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { autopilotEmployeeImportPreview } from "../../../api/generated/autopilot/autopilot";
import type { AutopilotEmployeeImportApplyRequestFieldsItem, AutopilotEmployeeImportPreview, AutopilotManagedAgent } from "../../../api/generated/models";
import { useImportEmployee } from "../../../lib/autopilot/queries";
import { colleagueApi } from "../../../lib/colleague-api";
import { useCurrentIdentity } from "../../../lib/auth-api";
import { describeError } from "../../../lib/query-feedback";
import type { Employee } from "../../../store/colleague-store";
import { PageFormField } from "../../product/page";
import { Button } from "../../ui/button";
import { Checkbox } from "../../ui/checkbox";
import { Dialog } from "../../ui/dialog";
import { SelectControl } from "../../ui/select";
import { useI18n } from "../../use-i18n";
import type { MessageKey } from "../../../lib/i18n";

const importUnavailableReasonKeys: Readonly<Record<string, MessageKey>> = {
  credential_mode_selection_required: "autopilot.import.reason.credentialModeRequired",
  workspace_model_unavailable: "autopilot.import.reason.workspaceModelUnavailable",
  workspace_model_selection_required: "autopilot.import.reason.workspaceModelSelectionRequired",
  workspace_skill_unavailable: "autopilot.import.reason.workspaceSkillUnavailable",
  workspace_mcp_unavailable: "autopilot.import.reason.workspaceMcpUnavailable",
  capability_import_unavailable: "autopilot.import.reason.capabilityImportUnavailable",
};

const fieldLabels = {
  name: "autopilot.editor.name",
  responsibility: "autopilot.editor.responsibility",
  instructions: "autopilot.import.instructions",
  model: "autopilot.import.model",
  skills: "autopilot.import.skills",
  mcpBindings: "autopilot.import.mcp",
} as const;

async function listEmployeeSources(workspaceId: string, ownerId: string, signal: AbortSignal) {
  const items: Employee[] = [];
  for (let page = 1; ; page++) {
    const result = await colleagueApi.list({ ownerId, workspaceId, page, size: 100, kind: "professional" }, signal);
    items.push(...result.items.filter((employee) => employee.ownerUserId === ownerId && employee.kind === "specialist" && employee.lifecycle === "active"));
    if (!result.items.length || page * 100 >= result.total) return items;
  }
}

function displayValue(value: unknown) {
  if (typeof value === "string") return value || "—";
  if (value == null) return "—";
  return JSON.stringify(value, null, 2);
}

function ImportFields({ preview, selected, onSelect }: {
  preview: AutopilotEmployeeImportPreview;
  selected: AutopilotEmployeeImportApplyRequestFieldsItem[];
  onSelect: (field: AutopilotEmployeeImportApplyRequestFieldsItem, checked: boolean) => void;
}) {
  const { t } = useI18n();
  const changeLabels = {
    available: "autopilot.import.available",
    unchanged: "autopilot.import.unchanged",
    sourceChanged: "autopilot.import.sourceChanged",
    draftChanged: "autopilot.import.draftChanged",
    conflict: "autopilot.import.conflict",
  } as const;
  return <>
    <p className="text-xs text-muted-foreground">{t("autopilot.import.sourceRevision", { revision: preview.revision })}</p>
    <ul className="grid gap-3">
      {preview.fields.map(({ field, status, baseline, current, incoming }) => (
        <li key={field} className="grid gap-2 rounded-lg border border-border p-3">
          <label className="flex items-center gap-2 text-sm">
            <Checkbox checked={selected.includes(field)} onCheckedChange={(checked) => onSelect(field, checked === true)} />
            {t(fieldLabels[field])}
            <span className="text-xs text-muted-foreground">{t(changeLabels[status])}</span>
          </label>
          <dl className="grid gap-2 text-xs">
            {status !== "available" && (
              <>
                <div><dt className="text-muted-foreground">{t("autopilot.import.baseline")}</dt><dd className="whitespace-pre-wrap break-words">{displayValue(baseline)}</dd></div>
                <div><dt className="text-muted-foreground">{t("autopilot.import.current")}</dt><dd className="whitespace-pre-wrap break-words">{displayValue(current)}</dd></div>
              </>
            )}
            <div><dt className="text-muted-foreground">{t("autopilot.import.incoming")}</dt><dd className="whitespace-pre-wrap break-words">{displayValue(incoming)}</dd></div>
          </dl>
        </li>
      ))}
    </ul>
    {(preview.unavailable ?? []).map(({ field, reason }) => (
      <p key={`${field}:${reason}`} className="text-xs text-warning">
        {field in fieldLabels ? t(fieldLabels[field as keyof typeof fieldLabels]) : field} ·{" "}
        {importUnavailableReasonKeys[reason] ? t(importUnavailableReasonKeys[reason]) : reason}
      </p>
    ))}
  </>;
}

export function ManagedAgentEmployeeImport({ workspaceId, draft, initialEmployeeId, onClose, onImported }: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  initialEmployeeId?: string;
  onClose: () => void;
  onImported: (draft: AutopilotManagedAgent) => void;
}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const ownerId = identity.data?.userId ?? "";
  const [employeeId, setEmployeeId] = useState(initialEmployeeId ?? "");
  const [selection, setSelection] = useState<{ digest: string; fields: AutopilotEmployeeImportApplyRequestFieldsItem[] }>();
  const employees = useQuery({
    queryKey: ["managed-agent-employee-sources", workspaceId, ownerId],
    queryFn: ({ signal }) => listEmployeeSources(workspaceId, ownerId, signal),
    enabled: !!workspaceId && !!ownerId,
    retry: false,
  });
  const agentId = draft.id || undefined;
  const expectedDraftRevision = agentId ? draft.revision : undefined;
  const request = { workspaceId, employeeId, agentId, expectedDraftRevision };
  const preview = useQuery({
    queryKey: ["managed-agent-employee-import", workspaceId, ownerId, employeeId, agentId, expectedDraftRevision],
    queryFn: async ({ signal }) => (await autopilotEmployeeImportPreview(request, { signal })).data,
    enabled: !!employeeId && !!ownerId,
    retry: false,
    staleTime: 0,
  });
  const apply = useImportEmployee(workspaceId);
  const data = preview.data;
  const digest = data?.configurationDigest;
  const selected = selection && selection.digest === digest
    ? selection.fields
    : data?.fields.filter(({ status }) => status === "available" || status === "sourceChanged").map(({ field }) => field) ?? [];
  const options = (employees.data ?? []).map((employee) => ({ value: employee.id, label: employee.name, description: employee.responsibility }));
  const chosenLabel = options.find((option) => option.value === employeeId)?.label;
  const lockedSource = Boolean(draft.employeeSource);
  const error = preview.error ?? apply.error ?? employees.error ?? identity.error;

  return (
    <Dialog open title={t(lockedSource ? "autopilot.import.refresh" : "autopilot.import.title")}
      description={t("autopilot.import.description")} busy={apply.isPending} closeDisabled={apply.isPending} onClose={onClose}
      footer={<>
        <Button type="button" variant="outline" disabled={apply.isPending} onClick={onClose}>{t("agents.action.cancel")}</Button>
        <Button type="button" disabled={!data || !selected.length || apply.isPending || preview.isFetching || apply.isError}
          onClick={() => {
            if (!data) return;
            apply.mutate({
              ...request,
              revision: data.revision,
              configurationDigest: data.configurationDigest,
              fields: selected,
              ...(draft.slug ? { slug: draft.slug } : {}),
            }, { onSuccess: onImported });
          }}>{t("autopilot.import.confirm")}</Button>
      </>}>
      <div className="grid gap-4">
        {lockedSource ? (
          <p className="text-sm">{chosenLabel ?? employeeId}</p>
        ) : (
          <PageFormField label={t("autopilot.import.employee")}>
            <SelectControl ariaLabel={t("autopilot.import.employee")} value={employeeId} options={options}
              placeholder={t("autopilot.import.selectEmployee")} disabled={apply.isPending || employees.isPending}
              onChange={(value) => { setEmployeeId(value); setSelection(undefined); apply.reset(); }} />
          </PageFormField>
        )}
        {!options.length && employees.isSuccess && !lockedSource && <p role="status" className="text-xs text-muted-foreground">{t("autopilot.import.empty")}</p>}
        {(employees.isFetching || preview.isFetching || identity.isPending) && <p role="status" className="text-xs text-muted-foreground">{t("common.loading")}</p>}
        {error && <div role="alert" className="grid gap-2 text-xs text-destructive">
          {describeError(error, { t }).message}
          <Button type="button" variant="outline" size="sm" className="justify-self-start" onClick={() => {
            apply.reset();
            setSelection(undefined);
            if (identity.isError) void identity.refetch();
            if (employees.isError) void employees.refetch();
            if (employeeId) void preview.refetch();
          }}>{t("common.retry")}</Button>
        </div>}
        {data && <ImportFields preview={data} selected={selected} onSelect={(field, checked) => {
          setSelection({ digest: data.configurationDigest, fields: checked ? [...selected, field] : selected.filter((item) => item !== field) });
        }} />}
      </div>
    </Dialog>
  );
}
