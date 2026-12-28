import { useEffect } from "react";
import { AlertTriangle, Trash2 } from "lucide-react";
import type { AutopilotMCPBinding, AutopilotManagedAgent } from "../../api/generated/models";
import { useSettledCapabilities } from "../../lib/fusion-agents/api-context";
import type { RunEnvironment } from "../../lib/fusion-agents/contract";
import { environmentVariableDrafts, resolveVariableDraft } from "../../lib/environment-variable-draft";
import { McpToolPolicyEditor } from "../mcp-governance/mcp-tool-policy-editor";
import { useAgentCapabilityCatalog } from "../../pages/agent-capability-data";
import { CapabilityPicker } from "../capabilities/capability-picker";
import { sameCapabilityReference } from "../capability-multi-select";
import { Button } from "../ui/button";
import { SelectControl } from "../ui/select";
import { useI18n } from "../use-i18n";
import { environmentDependencies } from "./environment-capability-editor";
import { applyCapabilitiesToDraft, defaultMcpCredentialMode, normalizeMcpBindingsForCatalog, serializeCapabilityRef, toManagedAgentCapabilities } from "./managed-agent-step-define";

function parseMcpBindingRef(mcpId: string): { assetId?: string; version?: string } {
  const trimmed = mcpId.trim();
  const body = trimmed.startsWith("mcp/") ? trimmed.slice(4) : trimmed;
  const at = body.lastIndexOf("@");
  const id = at > 0 ? body.slice(0, at) : body;
  const version = at > 0 ? body.slice(at + 1) : "current";
  if (!id) return {};
  return { assetId: id, version };
}

export function ManagedAgentStepMcp({
  workspaceId,
  draft,
  selectedEnv,
  environments = [],
  onPatch,
  onConfigureEnvironment,
  mcpOnly = false,
}: {
  mcpOnly?: boolean;
  workspaceId: string;
  draft: AutopilotManagedAgent;
  selectedEnv: RunEnvironment | null;
  environments?: RunEnvironment[];
  onPatch: (patch: Partial<AutopilotManagedAgent>) => void;
  onConfigureEnvironment: (mode: "create" | "edit", addKeys?: string[]) => void;
}) {
  const { t } = useI18n();
  const catalog = useAgentCapabilityCatalog(workspaceId);
  const capabilities = toManagedAgentCapabilities(draft, catalog.data ?? []);
  const environmentId = selectedEnv?.id || "default";
  const selectedMcps = capabilities.filter((ref) => ref.kind === "mcp");
  const bindings = draft.mcpBindings ?? [];
  useEffect(() => {
    const options = catalog.data;
    if (!options?.length || !bindings.length) return;
    const normalized = normalizeMcpBindingsForCatalog(bindings, options);
    if (normalized.some((b, i) => b.credentialMode !== bindings[i]?.credentialMode)) {
      onPatch({ mcpBindings: normalized });
    }
  }, [bindings, catalog.data, onPatch]);
  const workspaceMcpRefStrings = bindings
    .filter((b) => b.credentialMode !== "obo" && b.credentialMode !== "bot")
    .map((b) => b.mcpId.trim())
    .filter((ref) => ref.startsWith("mcp/"));
  const hasLarkBotBinding = (draft.channels?.imBindings ?? []).some(
    (item) => item.enabled && (item.provider === "feishu" || item.provider === "lark"),
  );
  const settled = useSettledCapabilities(workspaceMcpRefStrings);

  const requiredDeps = environmentDependencies(
    workspaceMcpRefStrings.map((ref) => ({ kind: "mcp" as const, ref })),
    settled.data?.capabilities ?? [],
  );
  const missingEnvKeys = requiredDeps
    .filter((dep) => {
      if (!selectedEnv) return true;
      const inValues = selectedEnv.values.some((v) => v.key === dep.key);
      if (inValues) return false;
      return resolveVariableDraft(dep.key, environmentVariableDrafts(selectedEnv.variables ?? [])).missing.length > 0;
    })
    .map((dep) => dep.key);

  const updateBinding = (index: number, patch: Partial<AutopilotMCPBinding>) => {
    const next = bindings.map((b, i) => (i === index ? { ...b, ...patch } : b));
    onPatch({ mcpBindings: next });
  };

  return (
    <div className="grid gap-6">
      <p className="text-sm text-muted-foreground">{t(mcpOnly ? "managedDetail.mcpHint" : "autopilot.editor.mcpCatalogHint")}</p>

      {workspaceMcpRefStrings.length > 0 && !selectedEnv && (
        <div role="status" className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-warning/40 bg-warning-soft p-3.5 text-sm">
          <div className="flex items-start gap-2.5">
            <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
            <div className="grid gap-0.5">
              <p className="font-medium text-foreground">{t("autopilot.editor.mcpEnvSelectTitle")}</p>
              <p className="text-xs text-muted-foreground">
                {missingEnvKeys.length > 0
                  ? t("autopilot.editor.mcpEnvWarningBody", { keys: missingEnvKeys.join(", ") })
                  : t("autopilot.editor.mcpEnvSelectBody")}
              </p>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {environments.length > 0 && (
              <SelectControl
                width="auto"
                ariaLabel={t("autopilot.editor.mcpEnvSelectPlaceholder")}
                placeholder={t("autopilot.editor.mcpEnvSelectPlaceholder")}
                value={draft.environmentId ?? ""}
                options={environments.map((env) => ({ value: env.id, label: env.name }))}
                onChange={(value) => onPatch({ environmentId: value })}
              />
            )}
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => onConfigureEnvironment("create", missingEnvKeys)}
            >
              {t("autopilot.editor.mcpEnvCreate")}
            </Button>
          </div>
        </div>
      )}

      {selectedEnv && missingEnvKeys.length > 0 && (
        <div role="status" className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-warning/40 bg-warning-soft p-3.5 text-sm">
          <div className="flex items-start gap-2.5">
            <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />
            <div className="grid gap-0.5">
              <p className="font-medium text-foreground">{t("autopilot.editor.mcpEnvWarningTitle")}</p>
              <p className="text-xs text-muted-foreground">
                {t("autopilot.editor.mcpEnvWarningBody", { keys: missingEnvKeys.join(", ") })}
              </p>
            </div>
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => onConfigureEnvironment("edit", missingEnvKeys)}
          >
            {t("autopilot.editor.mcpEnvConfigure")}
          </Button>
        </div>
      )}

      <CapabilityPicker
        kinds={mcpOnly ? ["mcp"] : undefined}
        initialKind="mcp"
        options={catalog.data ?? []}
        loading={catalog.isPending}
        failed={catalog.isError}
        onRetry={() => void catalog.refetch()}
        value={capabilities}
        onChange={(next) => onPatch(applyCapabilitiesToDraft(draft, next, catalog.data ?? []))}
        renderMcpTools={(ref, update) => {
          const serialized = serializeCapabilityRef(ref);
          const matchedBinding = bindings.find((b) => b.mcpId === serialized || b.mcpId === ref.name);
          const mode = (matchedBinding?.credentialMode as "workspace" | "obo" | "bot" | undefined) ?? defaultMcpCredentialMode(ref, catalog.data ?? []);
          return (
            <McpToolPolicyEditor
              workspaceId={workspaceId}
              environmentId={environmentId}
              credentialMode={mode}
              environmentMissing={mode === "workspace" && !selectedEnv}
              reference={ref}
              onChange={toolPolicies => update({ ...ref, toolPolicies })}
            />
          );
        }}
      />

      {bindings.length > 0 && (
        <div className="grid gap-3 border-t border-border pt-5">
          <h3 className="text-sm font-medium text-foreground">{t("autopilot.editor.mcpPolicyTitle")}</h3>
          {bindings.map((binding, idx) => {
            const matched = catalog.data?.find(option => option.reference && sameCapabilityReference(option.reference, selectedMcps[idx]));
            return (
              <ManagedAgentBindingPolicyCard
                key={binding.mcpId}
                workspaceId={workspaceId}
                environmentId={environmentId}
                hasSelectedEnvironment={Boolean(selectedEnv)}
                displayName={matched?.displayName}
                authType={matched?.authType}
                binding={binding}
                hasLarkBotBinding={hasLarkBotBinding}
                onUpdate={(patch) => updateBinding(idx, patch)}
                onRemove={() => onPatch({ mcpBindings: bindings.filter((_, i) => i !== idx) })}
              />
            );
          })}
        </div>
      )}
    </div>
  );
}

function ManagedAgentBindingPolicyCard({
  workspaceId,
  environmentId,
  hasSelectedEnvironment,
  displayName,
  authType,
  binding,
  hasLarkBotBinding,
  onUpdate,
  onRemove,
}: {
  workspaceId: string;
  environmentId: string;
  hasSelectedEnvironment: boolean;
  displayName?: string;
  authType?: string;
  binding: AutopilotMCPBinding;
  hasLarkBotBinding: boolean;
  onUpdate: (patch: Partial<AutopilotMCPBinding>) => void;
  onRemove: () => void;
}) {
  const { t } = useI18n();
  const { assetId, version } = parseMcpBindingRef(binding.mcpId);
  const requiresBot = authType === "enterprise_connector" || binding.credentialMode === "bot";
  const requiresOBO = !requiresBot && authType === "oauth";
  const selectValue: "workspace" | "obo" | "bot" = requiresBot ? "bot" : requiresOBO ? "obo" : (binding.credentialMode === "obo" ? "obo" : "workspace");
  const selectOptions = requiresBot
    ? [{ value: "bot", label: t("autopilot.editor.credBot") }]
    : requiresOBO
      ? [{ value: "obo", label: t("autopilot.editor.credOBO") }]
      : [
          { value: "workspace", label: t("autopilot.editor.credWorkspace") },
          { value: "obo", label: t("autopilot.editor.credOBO") },
        ];
  return (
    <div className="grid min-w-0 gap-2 rounded-lg border border-border p-3" data-mcp-binding={binding.mcpId}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-baseline gap-2" title={binding.mcpId}>
          <span className="min-w-0 break-all text-sm font-medium">{displayName || assetId || binding.mcpId}</span>
          {version && <span className="text-xs text-muted-foreground">{version}</span>}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <SelectControl
            width="auto"
            ariaLabel={t("autopilot.editor.mcpCredentialMode")}
            placeholder={t("autopilot.editor.mcpCredentialMode")}
            value={selectValue}
            options={selectOptions}
            onChange={(v) => {
              if (requiresBot) {
                onUpdate({ credentialMode: "bot" });
                return;
              }
              onUpdate({ credentialMode: requiresOBO || v === "obo" ? "obo" : "workspace" });
            }}
          />
          <Button type="button" variant="ghost" size="sm" aria-label={t("agentCreate.removeCapability", { kind: "MCP", name: binding.mcpId })} onClick={onRemove}>
            <Trash2 className="size-3.5" aria-hidden="true" />
          </Button>
        </div>
      </div>
      {requiresBot && (
        <p
          role="status"
          className={hasLarkBotBinding ? "text-xs text-muted-foreground" : "text-xs text-warning"}
        >
          {t(hasLarkBotBinding ? "autopilot.editor.larkBotCollabHint" : "autopilot.editor.larkBotBindingMissingHint")}
        </p>
      )}
      <McpToolPolicyEditor
        workspaceId={workspaceId}
        environmentId={environmentId}
        credentialMode={selectValue}
        environmentMissing={selectValue === "workspace" && !hasSelectedEnvironment}
        reference={{ assetId, version: version ?? "current", toolPolicies: binding.toolPolicies }}
        onChange={toolPolicies => onUpdate({ toolPolicies })}
      />
    </div>
  );
}
