import { useState } from "react";
import { useParams } from "react-router-dom";
import { useQuery } from "@tanstack/react-query";
import { getSandboxRuntimeOptions } from "../../lib/http-api";
import { useCurrentIdentity } from "../../lib/auth-api";
import { EnvironmentVariableEditor } from "../../components/fusion-agents/environment-variable-editor";
import { EnvironmentCapabilityEditor, environmentDependencies } from "../../components/fusion-agents/environment-capability-editor";
import { environmentVariableDrafts, resolveVariableDraft } from "../../lib/environment-variable-draft";
import { AlertCircle } from "lucide-react";
import { SavedValue } from "../../components/fusion-agents/environment-values-editor";
import { PageField, PageSection } from "../../components/product/page";
import { TraceIdButton } from "../../components/trace-id-button";
import { Button } from "../../components/ui/button";
import { SaveButton } from "../../components/ui/save-button";
import { SelectControl } from "../../components/ui/select";
import { Dialog } from "../../components/ui/dialog";
import { useModalOverlay } from "../../components/ui/overlay-layer-context";
import { Input } from "../../components/ui/input";
import { useI18n } from "../../components/use-i18n";
import { useSettledCapabilities, useEnvironments } from "../../lib/fusion-agents/api-context";
import type { Capability, EnvironmentInput, RunEnvironment } from "../../lib/fusion-agents/contract";
import { affectedFlows, capabilityName, environmentIssues, type EnvironmentIssue } from "../../lib/fusion-agents/environment-rules";
import { EnvironmentConflictError, EnvironmentSaveIncompleteError } from "../../lib/fusion-agents/http-environments";
import { useSaveEnvironment } from "../../lib/fusion-agents/mutations";
import type { MessageKey } from "../../lib/i18n";
import { formatTranslatedError } from "../../lib/i18n-errors";

/** 弹窗里显示的问题：保存前检查的结果，或保存失败的错误。 */
type Problem = EnvironmentIssue | { error: unknown };

function mergeAddedCapabilities(
  existing: EnvironmentInput["capabilities"],
  addCapabilities: string[],
  workspaceId: string | undefined,
): EnvironmentInput["capabilities"] {
  if (!addCapabilities.length) return existing;
  const list = [...(existing ?? [])];
  for (const ref of addCapabilities) {
    const kind = ref.startsWith("skill/") ? "skill" : "mcp";
    const at = ref.indexOf("@");
    const prefix = at > 0 ? ref.slice(0, at + 1) : "";
    const filtered = list.filter((item) => item.ref !== ref && (!prefix || !item.ref.startsWith(prefix)));
    list.splice(0, list.length, ...filtered, { kind, ref, workspaceId });
  }
  return list;
}

function toInput(env: RunEnvironment | null, addKeys: string[], addCapabilities: string[]): EnvironmentInput {
  const variables = environmentVariableDrafts(
    env?.variables ??
      (env?.values ?? []).map((variable) => ({
        key: variable.key,
        binding: { kind: "literal" },
        secret: true,
        configured: true,
        revision: 0,
        resolution: { status: "resolved", secret: true, missingKeys: [] },
      })),
  );
  const extra = addKeys.filter((key) => !variables.some((variable) => variable.key === key));
  const baseCapabilities = env?.availableCapabilities?.map(({ kind, ref, workspaceId }) => ({ kind, ref, workspaceId })) ?? (env ? undefined : []);
  return {
    name: env?.name ?? "",
    description: env?.description ?? "",
    ...(env?.runtimeImageId ? { runtimeImageId: env.runtimeImageId } : {}),
    values: [],
    assetValues: env?.assetValues.map(({ capabilityId, key }) => ({ capabilityId, key })) ?? [],
    capabilities: mergeAddedCapabilities(baseCapabilities, addCapabilities, env?.workspaceId),
    variables: [
      ...variables,
      ...environmentVariableDrafts(
        extra.map((key) => ({
          key,
          binding: { kind: "literal", value: "" },
          secret: true,
          configured: false,
          revision: 0,
          resolution: { status: "missing", secret: true, missingKeys: [key] },
        })),
      ),
    ],
  };
}

/**
 * 环境编辑弹窗。环境页的新建、修改，和编排里的快速编辑共用。
 * scope="values"：只改环境变量和资产配置，不改名称和说明（在编排里使用）。
 * addKeys：预先加入的新键；addCapabilities：预先加入或同步的能力；include：一定列出的资产（例如当前步骤用到的）。
 * onSaved 返回新加入的环境变量键，调用方可以直接选上。
 * 保存按环境版本号提交；版本冲突时由调用方重新读取。
 */
export function EnvironmentDialog({
  env,
  scope = "full",
  addKeys = [],
  addCapabilities = [],
  include = [],
  notice,
  onClose,
  onSaved,
  onConflict,
}: {
  env: RunEnvironment | null;
  scope?: "full" | "values";
  addKeys?: string[];
  addCapabilities?: string[];
  include?: string[];
  notice?: MessageKey;
  onClose: () => void;
  onSaved?: (newKeys: string[], saved: RunEnvironment) => void;
  onConflict?: () => void;
}) {
  const { t } = useI18n();
  const nested = useModalOverlay();
  const [baseEnv, setBaseEnv] = useState(env);
  const { workspaceId = "" } = useParams();
  const identity = useCurrentIdentity();
  const runtimeOptions = useQuery({
    queryKey: ["sandbox-runtime-options", workspaceId],
    queryFn: () => getSandboxRuntimeOptions(workspaceId || undefined),
    enabled: scope === "full",
    retry: false,
    staleTime: 60_000,
  });
  const saveEnvironment = useSaveEnvironment(env !== null);

  const others = (useEnvironments().data ?? []).filter((e) => e.id !== env?.id);
  const [form, setForm] = useState<EnvironmentInput>(() => toInput(env, addKeys, addCapabilities));
  const selectedRefs = [...new Set([...include, ...addCapabilities, ...(form.capabilities ?? []).map((item) => item.ref)])];
  const capabilities = useSettledCapabilities(selectedRefs);
  const catalog = capabilities.data?.capabilities ?? [];
  const unavailableRefs = capabilities.data?.unavailableRefs ?? [];
  const knownCapabilityNames = Object.fromEntries(
    (env?.availableCapabilities ?? [])
      .filter((item) => item.name)
      .map((item) => [item.ref, item.name]),
  );
  const missing = environmentDependencies(form.capabilities ?? [], catalog).flatMap(
    (dependency) => resolveVariableDraft(dependency.key, form.variables ?? []).missing,
  );
  const [issues, setIssues] = useState<Problem[]>(notice ? [{ key: notice }] : []);
  const busy = saveEnvironment.isPending;
  const set = (patch: Partial<EnvironmentInput>) => {
    setIssues([]);
    setForm((f) => ({ ...f, ...patch }));
  };
  const agentImages = (runtimeOptions.data?.images ?? []).filter((img) => img.enabled && img.uses.includes("agents"));
  const selectedRuntimeImageId = form.runtimeImageId?.trim() ?? "";
  const matchedRuntimeImage = (runtimeOptions.data?.images ?? []).find((img) => img.id === selectedRuntimeImageId);
  const selectedImageUnavailable = Boolean(
    selectedRuntimeImageId && runtimeOptions.isSuccess && (!matchedRuntimeImage || !matchedRuntimeImage.enabled || !matchedRuntimeImage.uses.includes("agents")),
  );
  const runtimeImageSelectOptions = [
    { value: "", label: t("agents.environments.dialog.runtimeImageDefaultOption") },
    ...agentImages.map((img) => ({ value: img.id, label: `${img.name} (${img.id})` })),
    ...(selectedImageUnavailable ? [{ value: selectedRuntimeImageId, label: selectedRuntimeImageId }] : []),
  ];
  const affected = baseEnv ? affectedFlows(baseEnv, form, catalog) : [];
  const separator = t("agents.ui.listSeparator");
  const title =
    scope === "values" && env
      ? t("agents.environments.dialog.valuesTitle", { name: env.name })
      : env
        ? t("agents.environments.dialog.editTitle", { name: env.name })
        : t("agents.environments.dialog.newTitle");
  const save = () => {
    const input: EnvironmentInput = {
      ...form,
      values: [],
      variables: form.variables?.map((variable) => ({ ...variable, key: variable.key.trim() })),
      assetValues: form.assetValues.map((v) => ({ ...v, value: v.value || undefined })),
    };
    const found = environmentIssues(input, baseEnv, others, catalog);
    setIssues(found);
    if (found.length) return;
    saveEnvironment.mutate(
      { id: baseEnv?.id ?? null, input },
      {
        onSuccess: (saved) => {
          onSaved?.((input.variables ?? []).map((v) => v.key).filter((k) => !env?.values.some((v) => v.key === k)), saved);
          onClose();
        },
        onError: (error) => {
          setIssues([{ error }]);
          if (error instanceof EnvironmentSaveIncompleteError) {
            setBaseEnv(error.environment);
            setForm((current) => ({
              ...current,
              variables: current.variables?.map((variable) => ({
                ...variable,
                revision: error.written.find((written) => written.key === variable.key)?.revision ?? variable.revision,
              })),
            }));
          } else if (error instanceof EnvironmentConflictError) onConflict?.();
        },
      },
    );
  };
  return (
    <Dialog
      open
      title={title}
      layer={nested ? "nested" : "default"}
      onClose={onClose}
      busy={busy}
      className="w-[min(52rem,92vw)]"
      bodyClassName="max-h-[70vh] overflow-y-auto"
      footer={
        <div className="flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            {t("agents.action.cancel")}
          </Button>
          <SaveButton type="button" pending={busy} disabled={capabilities.isFetching} onClick={save}>
            {t(env ? "agents.action.save" : "agents.environments.dialog.create")}
          </SaveButton>
        </div>
      }
    >
      <div className="grid gap-5">
        {scope === "values" && env ? (
          <p className="text-sm text-muted-foreground">{t("agents.environments.dialog.valuesNote")}</p>
        ) : (
          <div className="@container">
            <PageField label={t("agents.environments.dialog.name")} htmlFor="env-name">
              <Input
                id="env-name"
                autoComplete="off"
                data-1p-ignore
                data-lpignore="true"
                value={form.name}
                placeholder={t("agents.environments.dialog.namePlaceholder")}
                onChange={(e) => set({ name: e.target.value })}
              />
            </PageField>
            <PageField label={t("agents.environments.dialog.description")} htmlFor="env-description">
              <Input
                id="env-description"
                autoComplete="off"
                data-1p-ignore
                data-lpignore="true"
                value={form.description}
                placeholder={t("agents.environments.dialog.descriptionPlaceholder")}
                onChange={(e) => set({ description: e.target.value })}
              />
            </PageField>
            <PageField label={t("agents.environments.dialog.runtimeImage")}>
              <SelectControl
                ariaLabel={t("agents.environments.dialog.runtimeImage")}
                placeholder={t("agents.environments.dialog.runtimeImageDefaultOption")}
                value={selectedRuntimeImageId}
                options={runtimeImageSelectOptions}
                onChange={(value) => set({ runtimeImageId: value || (env?.runtimeImageId ? "" : undefined) })}
              />
              <p className="mt-1 text-xs text-muted-foreground">{t("agents.environments.dialog.runtimeImageHint")}</p>
              {matchedRuntimeImage && (
                <p className="mt-1.5 break-all rounded-md bg-muted/60 px-2.5 py-1.5 font-mono text-xs text-muted-foreground">
                  {t("agents.environments.dialog.runtimeImageDigest")}
                  {matchedRuntimeImage.image}
                </p>
              )}
              {selectedImageUnavailable && (
                <p role="alert" className="mt-1.5 text-xs text-destructive">
                  {t("agents.environments.dialog.runtimeImageUnavailable", { id: selectedRuntimeImageId })}
                </p>
              )}
              {env && env.usedBy.length > 0 && (
                <p className="mt-1.5 text-xs text-muted-foreground">
                  {t("agents.environments.dialog.runtimeImageImpact")}
                </p>
              )}
            </PageField>
          </div>
        )}
        <EnvironmentVariableEditor variables={form.variables ?? []} onChange={(variables) => set({ variables })} suggested={missing} />
        <EnvironmentCapabilityEditor
          workspaceId={workspaceId}
          userId={identity.data?.userId}
          selected={form.capabilities ?? []}
          catalog={catalog}
          knownNames={knownCapabilityNames}
          unavailableRefs={unavailableRefs}
          variables={form.variables ?? []}
          onChange={(capabilities) => set({ capabilities })}
        />
        {capabilities.isError && (
          <p role="alert" className="text-xs text-destructive">
            {formatTranslatedError(t, capabilities.error, "environment.bindings.loadFailed")}
          </p>
        )}
        {include.length > 0 && (
          <AssetConfigEditor env={env} catalog={catalog} form={form} onChange={(assetValues) => set({ assetValues })} />
        )}
        {affected.length > 0 && (
          <p role="status" className="rounded-lg bg-warning-soft p-3 text-sm text-foreground">
            {t("agents.environments.dialog.affected", {
              list: affected
                .map((a) => t("agents.environments.dialog.affectedItem", { name: a.name, lost: a.lost.join(separator) }))
                .join(t("agents.environments.dialog.affectedSeparator")),
            })}
          </p>
        )}
        {issues.length > 0 && (
          <div role="alert" className="flex gap-2 text-sm text-destructive">
            <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
            <ul className="grid gap-0.5">
              {issues.map((issue, i) => (
                <li key={i}>
                  {"error" in issue ? (
                    <>
                      {formatTranslatedError(t, issue.error, "agents.environments.dialog.saveFailed")}
                      <TraceIdButton error={issue.error} inline />
                    </>
                  ) : (
                    t(issue.key, issue.values)
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
      </div>
    </Dialog>
  );
}

type AssetDraft = EnvironmentInput["assetValues"][number];

/** 只列出当前 Agent 使用的资产配置，不在这里选择或管理能力。 */
function AssetConfigEditor({
  env,
  catalog,
  form,
  onChange,
}: {
  env: RunEnvironment | null;
  catalog: Capability[];
  form: EnvironmentInput;
  onChange: (next: AssetDraft[]) => void;
}) {
  const { t } = useI18n();
  const shown = catalog.filter((c) => c.template?.ownKeys.length);
  if (!shown.length) return null;
  return (
    <PageSection title={t("agents.environments.tools.title")}>
      <div className="divide-y divide-border">
        {shown.map((c) => (
          <AssetRows key={c.id} capability={c} env={env} form={form} onChange={onChange} />
        ))}
      </div>
    </PageSection>
  );
}

function AssetRows({
  capability,
  env,
  form,
  onChange,
}: {
  capability: Capability;
  env: RunEnvironment | null;
  form: EnvironmentInput;
  onChange: (next: AssetDraft[]) => void;
}) {
  const { t } = useI18n();
  const [replacing, setReplacing] = useState<string[]>([]);
  const own = capability.template?.ownKeys ?? [];
  const platform = capability.template?.platformKeys ?? [];
  const draft = (key: string) => form.assetValues.find((v) => v.capabilityId === capability.id && v.key === key);
  const saved = (key: string) => env?.assetValues.find((v) => v.capabilityId === capability.id && v.key === key);
  const write = (key: string, value: string) => {
    const rest = form.assetValues.filter((v) => !(v.capabilityId === capability.id && v.key === key));
    onChange([...rest, { capabilityId: capability.id, key, value }]);
  };
  return (
    <div className="grid gap-2 py-3">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <strong className="text-sm">
          {capability.name}
          {capability.kind === "cli" && (
            <>
              {" "}
              <span className="font-normal text-muted-foreground">{capability.version}</span>
            </>
          )}
        </strong>
        {capability.kind === "cli" && <code className="font-mono text-xs text-muted-foreground">{capability.ref}</code>}
      </div>
      {own.map((key) => {
        const stored = saved(key);
        const editing = !stored || replacing.includes(key) || !draft(key);
        return (
          <div key={key} className="grid grid-cols-[minmax(0,10rem)_minmax(0,1fr)] items-center gap-2">
            <code className="truncate font-mono text-xs">{key}</code>
            {editing ? (
              <Input
                type="text"
                className="[-webkit-text-security:disc]"
                aria-label={t("agents.environments.tools.valueLabel", { name: capability.name, key })}
                autoComplete="off"
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                data-1p-ignore
                data-lpignore="true"
                placeholder={t(stored ? "agents.environments.values.newValue" : "agents.environments.values.value")}
                value={draft(key)?.value ?? ""}
                onChange={(e) => write(key, e.target.value)}
              />
            ) : (
              <SavedValue at={stored.updatedAt} onReplace={() => setReplacing([...replacing, key])} />
            )}
          </div>
        );
      })}
      {platform.length > 0 && (
        <p className="text-xs text-muted-foreground">
          {t("agents.environments.tools.alsoUses", {
            list: platform
              .map((k) => (form.values.some((v) => v.key === k) ? k : t("agents.environments.tools.missingKey", { key: k })))
              .join(t("agents.ui.listSeparator")),
          })}
        </p>
      )}
    </div>
  );
}
