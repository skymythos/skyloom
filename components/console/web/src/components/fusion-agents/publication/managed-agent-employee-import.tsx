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
import { useAgentCapabilityCatalog } from "../../../pages/agent-capability-data";
import { ComboboxControl } from "../../ui/combobox";
import { Dialog } from "../../ui/dialog";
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
    items.push(...result.items.filter((employee) =>
      employee.kind === "specialist" &&
      employee.lifecycle === "active" &&
      (!employee.authoringWorkspaceId || employee.authoringWorkspaceId === workspaceId) &&
      (employee.ownerUserId === ownerId || (employee.authoringWorkspaceId === workspaceId && !employee.readOnly)),
    ));
    if (!result.items.length || page * 100 >= result.total) return items;
  }
}

function formatCapabilityRefLabel(ref: string, lookup: Map<string, string>) {
  const at = ref.lastIndexOf("@");
  const base = at > 0 ? ref.slice(0, at) : ref;
  const version = at > 0 ? ref.slice(at + 1) : "";
  const label = lookup.get(base) ?? lookup.get(ref) ?? base.replace(/^(skill|mcp)\//, "");
  return version ? `${label} · ${version}` : label;
}

function PreviewFieldValue({ field, value, capabilityLabels, t }: {
  field: string;
  value: unknown;
  capabilityLabels: Map<string, string>;
  t: (key: MessageKey) => string;
}) {
  if (typeof value === "string") return <>{value || "—"}</>;
  if (value == null) return <>—</>;
  if (field === "skills" && Array.isArray(value)) {
    if (!value.length) return <>—</>;
    return (
      <ul className="flex flex-wrap gap-1.5">
        {value.map((item) => (
          <li key={String(item)} className="rounded bg-muted px-2 py-0.5 text-xs">
            {formatCapabilityRefLabel(String(item), capabilityLabels)}
          </li>
        ))}
      </ul>
    );
  }
  if (field === "mcpBindings" && Array.isArray(value)) {
    if (!value.length) return <>—</>;
    return (
      <ul className="grid gap-1">
        {value.map((item) => {
          const binding = item as { mcpId?: string; credentialMode?: string };
          const id = binding.mcpId ?? "";
          const modeKey = binding.credentialMode === "bot"
            ? "autopilot.editor.credBot"
            : binding.credentialMode === "obo"
              ? "autopilot.editor.credOBO"
              : "autopilot.editor.credWorkspace";
          return (
            <li key={id} className="flex flex-wrap items-center gap-2 rounded bg-muted px-2 py-1 text-xs">
              <span>{formatCapabilityRefLabel(id, capabilityLabels)}</span>
              <span className="text-muted-foreground">{t(modeKey)}</span>
            </li>
          );
        })}
      </ul>
    );
  }
  return <>{JSON.stringify(value, null, 2)}</>;
}

function ImportFields({ preview, selected, capabilityLabels, onSelect }: {
  preview: AutopilotEmployeeImportPreview;
  selected: AutopilotEmployeeImportApplyRequestFieldsItem[];
  capabilityLabels: Map<string, string>;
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
                <div><dt className="text-muted-foreground">{t("autopilot.import.baseline")}</dt><dd className="whitespace-pre-wrap break-words"><PreviewFieldValue field={field} value={baseline} capabilityLabels={capabilityLabels} t={t} /></dd></div>
                <div><dt className="text-muted-foreground">{t("autopilot.import.current")}</dt><dd className="whitespace-pre-wrap break-words"><PreviewFieldValue field={field} value={current} capabilityLabels={capabilityLabels} t={t} /></dd></div>
              </>
            )}
            <div><dt className="text-muted-foreground">{t("autopilot.import.incoming")}</dt><dd className="whitespace-pre-wrap break-words"><PreviewFieldValue field={field} value={incoming} capabilityLabels={capabilityLabels} t={t} /></dd></div>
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

export function ManagedAgentImportAction({ workspaceId, draft, busy, hasUnsavedFields, onOpen }: {
  workspaceId: string;
  draft: AutopilotManagedAgent;
  busy: boolean;
  hasUnsavedFields: boolean;
  onOpen: () => void;
}) {
  const { t } = useI18n();
  const identity = useCurrentIdentity();
  const ownerId = identity.data?.userId ?? "";
  const sourceEmployeeId = (draft.employeeSource?.employeeId || (draft.sourceMode === "employee" ? draft.employeeRefId : "") || "").trim();
  const employeeNamesQuery = useQuery({
    queryKey: ["managed-agents-employee-names", workspaceId, ownerId],
    queryFn: ({ signal }) => colleagueApi.list({ ownerId, workspaceId, page: 1, size: 100, kind: "professional" }, signal),
    enabled: Boolean(workspaceId && ownerId && sourceEmployeeId),
    staleTime: 60_000,
    retry: false,
  });
  const matchedName = employeeNamesQuery.data?.items?.find((item) => item.id === sourceEmployeeId)?.name
    || sourceEmployeeId.slice(0, 8);
  return (
    <div className="flex flex-wrap items-center gap-3">
      <Button type="button" variant="outline" disabled={busy || hasUnsavedFields} onClick={onOpen}>
        {t(sourceEmployeeId ? "autopilot.import.refresh" : "autopilot.import.title")}
      </Button>
      {sourceEmployeeId && (
        <span className="text-xs text-muted-foreground">
          {t("autopilot.agents.sourceEmployee", { id: matchedName })}
          {draft.employeeSource ? ` · ${t("autopilot.import.sourceRevision", { revision: draft.employeeSource.revision })}` : ""}
        </span>
      )}
      {hasUnsavedFields && <span className="text-xs text-muted-foreground">{t("autopilot.import.saveFirst")}</span>}
    </div>
  );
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
  const catalog = useAgentCapabilityCatalog(workspaceId);
  const capabilityLabels = new Map<string, string>();
  for (const option of catalog.data ?? []) {
    const label = option.displayName || option.name;
    const id = option.reference?.assetId;
    if (id) capabilityLabels.set(`${option.kind}/${id}`, label);
    if (id && option.reference?.version) capabilityLabels.set(`${option.kind}/${id}@${option.reference.version}`, label);
    capabilityLabels.set(`${option.kind}/${option.name}`, label);
  }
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
            <ComboboxControl ariaLabel={t("autopilot.import.employee")} value={employeeId} options={options}
              placeholder={t("autopilot.import.selectEmployee")} searchPlaceholder={t("autopilot.import.selectEmployee")} emptyText={t("autopilot.import.empty")} disabled={apply.isPending || employees.isPending}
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
        {data && <ImportFields preview={data} selected={selected} capabilityLabels={capabilityLabels} onSelect={(field, checked) => {
          setSelection({ digest: data.configurationDigest, fields: checked ? [...selected, field] : selected.filter((item) => item !== field) });
        }} />}
      </div>
    </Dialog>
  );
}
