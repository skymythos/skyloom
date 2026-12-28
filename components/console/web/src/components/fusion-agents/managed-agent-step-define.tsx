import type { ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import type { AutopilotMCPBinding, AutopilotManagedAgent } from "../../api/generated/models";
import { listManagedRoleModels } from "../../lib/http-api";
import { useAgentCapabilityCatalog, type AgentCapabilityOption } from "../../pages/agent-capability-data";
import type { FusionManagedCapabilityRef } from "../../pages/fusion-managed-role";
import { sameCapabilityReference } from "../capability-multi-select";
import { EmployeeTeachEditor } from "../employee/employee-teach-editor";
import { PageFormField, PageFormGrid, PageSection } from "../product/page";
import { Input } from "../ui/input";
import { useI18n } from "../use-i18n";

function parseStoredCapabilityRef(kind: "skill" | "mcp", raw: string): FusionManagedCapabilityRef {
  const trimmed = raw.trim();
  const prefix = `${kind}/`;
  if (trimmed.startsWith(prefix)) {
    const rest = trimmed.slice(prefix.length);
    const at = rest.indexOf("@");
    if (at > 0) {
      const assetId = rest.slice(0, at);
      const version = rest.slice(at + 1);
      return { kind, name: assetId, version, digest: "", assetId };
    }
  }
  return { kind, name: trimmed, version: "", digest: "" };
}

export function serializeCapabilityRef(ref: FusionManagedCapabilityRef): string {
  if (ref.assetId && ref.version) {
    return `${ref.kind}/${ref.assetId}@${ref.version}`;
  }
  return ref.name;
}

export function normalizeManagedAgentSkillRefs(
  skills: string[] | undefined,
  options: AgentCapabilityOption[] = [],
): string[] {
  if (!skills?.length) return [];
  if (!options.length) return skills;
  return skills.map((raw) => {
    const parsed = parseStoredCapabilityRef("skill", raw);
    if (parsed.assetId && parsed.version) return raw.trim();
    const matched =
      options.find(
        (o) =>
          o.kind === "skill" &&
          o.projectedAssetId &&
          o.reference?.version &&
          (o.name === parsed.name || o.key === parsed.name),
      ) ??
      options.find(
        (o) =>
          o.kind === "skill" &&
          o.reference?.assetId &&
          o.reference.version &&
          o.name === parsed.name,
      );
    if (matched?.projectedAssetId && matched.reference?.version) {
      return serializeCapabilityRef({
        kind: "skill",
        name: matched.name,
        assetId: matched.projectedAssetId,
        version: parsed.version || matched.reference.version,
        digest: matched.reference.digest,
      });
    }
    if (matched?.reference?.assetId && matched.reference.version) {
      return serializeCapabilityRef(matched.reference);
    }
    return raw.trim();
  });
}

export function toManagedAgentCapabilities(draft: AutopilotManagedAgent, options: AgentCapabilityOption[] = []): FusionManagedCapabilityRef[] {
  const skillRefs = (draft.skills ?? []).map((s) => {
    const parsed = parseStoredCapabilityRef("skill", s);
    if (!parsed.assetId) {
      const byName =
        options.find(
          (o) =>
            o.kind === "skill" &&
            o.reference &&
            (o.name === parsed.name || o.key === parsed.name) &&
            (!parsed.version || o.reference.version === parsed.version),
        ) ?? options.find((o) => o.kind === "skill" && o.reference && (o.name === parsed.name || o.key === parsed.name));
      return byName?.reference ?? parsed;
    }
    const exact = options.find(
      (o) => o.kind === "skill" && (o.projectedAssetId === parsed.assetId || o.reference?.assetId === parsed.assetId) && o.reference?.version === parsed.version,
    );
    if (exact?.reference) return exact.reference;
    const sameAsset = options.find((o) => o.kind === "skill" && (o.projectedAssetId === parsed.assetId || o.reference?.assetId === parsed.assetId));
    return sameAsset ? { ...parsed, name: sameAsset.name } : parsed;
  });
  const mcpRefs = (draft.mcpBindings ?? []).map((b) => ({ ...parseStoredCapabilityRef("mcp", b.mcpId), toolPolicies: b.toolPolicies }));
  return [...skillRefs, ...mcpRefs];
}

export function defaultMcpCredentialMode(ref: FusionManagedCapabilityRef, options: AgentCapabilityOption[]): "bot" | "obo" | "workspace" {
  const matched = options.find((opt) => opt.reference && sameCapabilityReference(opt.reference, ref))
    ?? options.find((opt) => opt.kind === "mcp" && opt.name === ref.name)
    ?? options.find((opt) => opt.kind === "mcp" && ref.assetId && opt.reference?.assetId === ref.assetId);
  const name = (matched?.name || ref.name).trim().toLowerCase();
  const authType = matched?.authType?.trim().toLowerCase();
  if (name === "lark" || authType === "enterprise_connector") {
    return "bot";
  }
  if (authType === "oauth") {
    return "obo";
  }
  return "workspace";
}

export function normalizeMcpBindingsForCatalog(
  bindings: AutopilotMCPBinding[] | undefined,
  options: AgentCapabilityOption[],
): AutopilotMCPBinding[] {
  if (!bindings?.length) return [];
  return bindings.map((binding) => {
    const parsed = parseStoredCapabilityRef("mcp", binding.mcpId);
    const required = defaultMcpCredentialMode(parsed, options);
    if (required === "bot" && binding.credentialMode !== "bot") {
      return { ...binding, credentialMode: "bot" };
    }
    if (required === "obo" && binding.credentialMode !== "obo") {
      return { ...binding, credentialMode: "obo" };
    }
    return binding;
  });
}

function resolveBindingCredentialMode(
  ref: FusionManagedCapabilityRef,
  options: AgentCapabilityOption[],
  prev?: AutopilotMCPBinding,
): "bot" | "obo" | "workspace" {
  const required = defaultMcpCredentialMode(ref, options);
  if (required === "bot") {
    return "bot";
  }
  if (!prev) {
    return required;
  }
  if (prev.credentialMode === "bot") {
    return "bot";
  }
  return prev.credentialMode === "obo" ? "obo" : "workspace";
}

export function applyCapabilitiesToDraft(
  draft: AutopilotManagedAgent,
  next: FusionManagedCapabilityRef[],
  options: AgentCapabilityOption[] = [],
): Pick<AutopilotManagedAgent, "skills" | "mcpBindings"> {
  const existingMap = new Map((draft.mcpBindings ?? []).map((b) => [b.mcpId, b]));
  const skills = next.filter((r) => r.kind === "skill").map((r) => {
    if (!r.assetId && r.version) {
      const matched =
        options.find((o) => o.kind === "skill" && o.projectedAssetId && o.name === r.name && o.reference?.version === r.version) ??
        options.find((o) => o.kind === "skill" && o.projectedAssetId && o.name === r.name);
      if (matched?.projectedAssetId) return serializeCapabilityRef({ ...r, assetId: matched.projectedAssetId });
    }
    return serializeCapabilityRef(r);
  });
  const seenMcp = new Set<string>();
  const mcpBindings: AutopilotMCPBinding[] = next
    .filter((r) => r.kind === "mcp")
    .flatMap((r) => {
      const mcpId = serializeCapabilityRef(r);
      if (seenMcp.has(mcpId)) return [];
      seenMcp.add(mcpId);
      const prev = existingMap.get(mcpId) ?? existingMap.get(r.name);
      return [{
        mcpId,
        credentialMode: resolveBindingCredentialMode(r, options, prev),
        toolPolicies: r.toolPolicies ?? prev?.toolPolicies ?? {},
      }];
    });
  return { skills, mcpBindings };
}

export function ManagedAgentStepDefine({
  workspaceId,
  draft,
  onPatch,
  detail,
}: {
  detail?: { actions: ReactNode; mcp: ReactNode };
  workspaceId: string;
  draft: AutopilotManagedAgent;
  onPatch: (patch: Partial<AutopilotManagedAgent>) => void;
}) {
  const { t } = useI18n();
  const capabilityCatalog = useAgentCapabilityCatalog(workspaceId);
  const modelsQuery = useQuery({
    queryKey: ["managed-role-default-models", workspaceId],
    queryFn: () => listManagedRoleModels(workspaceId),
    enabled: Boolean(workspaceId),
    retry: false,
  });

  const capabilities = toManagedAgentCapabilities(draft, capabilityCatalog.data ?? []);
  const matchingModels = (modelsQuery.data?.models ?? []).filter(
    ({ modelRef }) => `${modelRef.gatewayId}::${modelRef.model}` === draft.model,
  );
  const matchedModel = matchingModels[0];

  const identity = (
    <PageFormGrid>
      <PageFormField label={t("autopilot.editor.name")} htmlFor="ma-name">
        <Input
          id="ma-name"
          value={draft.name}
          placeholder={t("autopilot.editor.namePlaceholder")}
          onChange={(e) => onPatch({ name: e.target.value })}
        />
      </PageFormField>
      <PageFormField label={t("autopilot.editor.responsibility")} htmlFor="ma-responsibility">
        <Input
          id="ma-responsibility"
          value={draft.responsibility ?? ""}
          placeholder={t("autopilot.editor.responsibilityPlaceholder")}
          onChange={(e) => onPatch({ responsibility: e.target.value })}
        />
      </PageFormField>
    </PageFormGrid>
  );
  const modelWarning = draft.model && !matchedModel && modelsQuery.isSuccess && (
    <p role="status" className="text-xs text-warning">{t("autopilot.editor.selectExactModel", { model: draft.model })}</p>
  );

  return (
    <div className="grid gap-6">
      {!detail && identity}
      <EmployeeTeachEditor
        renderSections={detail ? ({ prompt, skills, model }) => (
          <div className="grid min-w-0 items-start gap-8 @4xl:grid-cols-2 @4xl:gap-10">
            <PageSection variant="plain" title={t("managedDetail.basic")} actions={detail.actions}>
              <div className="grid gap-5">{identity}{prompt}</div>
            </PageSection>
            <PageSection variant="plain" title={t("managedDetail.abilities")}>
              <div className="grid min-w-0 gap-5">
                {model}
                {modelWarning}
                {skills}
                <PageSection variant="plain" title={t("managedDetail.mcp")}>{detail.mcp}</PageSection>
              </div>
            </PageSection>
          </div>
        ) : undefined}
        workspaceId={workspaceId}
        showIdentity={false}
        showModelGateway
        stretchPrompt={false}
        value={{
          name: draft.name,
          responsibility: draft.responsibility ?? "",
          instructions: draft.instructions ?? "",
          capabilities,
          model: matchedModel?.modelRef,
        }}
        onChange={(patch) => {
          const next: Partial<AutopilotManagedAgent> = {};
          if (patch.name !== undefined) next.name = patch.name;
          if (patch.responsibility !== undefined) next.responsibility = patch.responsibility;
          if (patch.instructions !== undefined) next.instructions = patch.instructions;
          if (patch.capabilities !== undefined) {
            Object.assign(next, applyCapabilitiesToDraft(draft, patch.capabilities, capabilityCatalog.data ?? []));
          }
          if (patch.model !== undefined) {
            next.model = patch.model ? `${patch.model.gatewayId}::${patch.model.model}` : "";
          }
          onPatch(next);
        }}
      />

      {!detail && modelWarning}
    </div>
  );
}
