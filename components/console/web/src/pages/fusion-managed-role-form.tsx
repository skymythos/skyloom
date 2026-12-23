import { EmployeeDefinitionAvatarField } from "./employee-definition-avatar";
import { useI18n } from "../components/use-i18n";
import { FusionManagedRoleModels } from "./fusion-managed-role-models";
import { AgentRoleFields } from "./agent-role-fields";
import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { parseDocument } from "yaml";
import { Button } from "../components/ui/button";
import { AssistantTextarea } from "../components/assistant-textarea";
import { Disclosure } from "../components/ui/disclosure";
import { Input } from "../components/ui/input";
import { Textarea } from "../components/ui/textarea";
import { listCapabilities } from "../lib/http-api";
import { parseAgentDefinition, stringifyAgentDefinition } from "../lib/agent-definition-format";
import type { Capability, CapabilityKind } from "../lib/types";
import { emptyFusionManagedRole, readFusionManagedRole, referenceFor, type FusionManagedRole } from "./fusion-managed-role";

export function FusionManagedRoleForm({ workspaceId, value, onChange, section, showHeading = true, fallbackDisplayName }: { fallbackDisplayName?: string; section?: "basic" | "models" | "capabilities"; showHeading?: boolean; workspaceId: string; value: string; onChange: (value: string) => void }) { const { t } = useI18n();
  const role = useMemo(() => { try { return readFusionManagedRole(parseAgentDefinition(value)) ?? emptyFusionManagedRole(); } catch { return emptyFusionManagedRole(); } }, [value]);
  const update = (next: FusionManagedRole) => onChange(stringifyAgentDefinition(next));
  return <div className="grid min-w-0 gap-5" data-testid="fusion-managed-role-form">
    {(!section || section === "basic") && <section className="grid gap-3">{showHeading && <div><h3 className="text-sm font-semibold">{t("catalog.fusionManagedRoleForm.managedRole")}</h3><p className="mt-1 text-xs leading-5 text-muted-foreground">{t("catalog.fusionManagedRoleForm.executedWithinSessionsByFusionHarnessWithOnlyThe")}</p></div>}<EmployeeDefinitionAvatarField value={role.avatarPreset} onChange={avatarPreset => update({ ...role, avatarPreset })} /><label className="grid gap-1.5 text-xs font-medium">{t("catalog.fusionManagedRoleForm.roleName")}<Input aria-label={t("catalog.fusionManagedRoleForm.managedRoleName")} value={role.displayName ?? fallbackDisplayName ?? role.name} onChange={(event) => update({ ...role, displayName: event.target.value })} /></label><label className="grid gap-1.5 text-xs font-medium">{t("catalog.fusionManagedRoleForm.description")}<Textarea aria-label={t("catalog.fusionManagedRoleForm.managedRoleDescription")} value={role.description} onChange={(event) => update({ ...role, description: event.target.value })} /></label><div className="grid gap-1.5 text-xs font-medium"><label htmlFor="managed-role-instructions">{t("catalog.fusionManagedRoleForm.roleInstructions")}</label><AssistantTextarea id="managed-role-instructions" aria-label={t("catalog.fusionManagedRoleForm.managedRoleInstructions")} className="min-h-32" value={role.instructions} onValueChange={(instructions) => update({ ...role, instructions })} assistanceLabel={t("catalog.fusionManagedRoleForm.roleInstructions")} purpose="instructions" /></div><AgentRoleFields workspaceId={workspaceId} value={role.roles ?? []} onChange={roles => update({ ...role, roles })} /></section>}
    {(!section || section === "models") && <FusionManagedRoleModels workspaceId={workspaceId} role={role} onChange={update} showHeading={showHeading} />}
    {(!section || section === "capabilities") && <CapabilityReferences workspaceId={workspaceId} role={role} onChange={update} showHeading={showHeading} />}
  </div>;
}

type CapabilityCandidate = { capability: Capability; releases: Capability["releases"] };

function CapabilityReferences({ workspaceId, role, onChange, showHeading }: { workspaceId: string; role: FusionManagedRole; onChange: (value: FusionManagedRole) => void; showHeading: boolean }) { const { t } = useI18n();
  const query = useQuery({ queryKey: ["capabilities", workspaceId, "managed-role"], queryFn: async () => (await Promise.all([listCapabilities({ workspaceId, kind: "skill" }), listCapabilities({ workspaceId, kind: "mcp" })])).flat(), enabled: Boolean(workspaceId), retry: false });
  const candidates = useMemo(() => (query.data ?? []).map((capability) => ({ capability, releases: capability.releases.filter((release) => !release.deprecatedAt && !release.yankedAt && managedReleaseSupported(capability, release.manifest.raw)) })).filter((item) => item.releases.length), [query.data]);
  return <section className="grid min-w-0 gap-3" aria-label={t("catalog.fusionManagedRoleForm.optionalCapabilities")}>
    {showHeading && <h3 className="text-sm font-semibold">{t("catalog.fusionManagedRoleForm.optionalCapabilities")}</h3>}
    {(["skill", "mcp"] as const).map((kind) => <CapabilityGroup key={kind} kind={kind} candidates={candidates.filter((item) => item.capability.kind === kind)} role={role} onChange={onChange} loading={query.isPending} failed={query.isError} />)}
  </section>;
}

function CapabilityGroup({ kind, candidates, role, onChange, loading, failed }: { kind: CapabilityKind; candidates: CapabilityCandidate[]; role: FusionManagedRole; onChange: (value: FusionManagedRole) => void; loading: boolean; failed: boolean }) { const { t } = useI18n();
  const [search, setSearch] = useState("");
  const label = kind === "skill" ? "Skill" : "MCP";
  const refs = role.capabilityRefs.filter((ref) => ref.kind === kind);
  const available = candidates.filter((item) => !refs.some((ref) => ref.name === item.capability.name) && `${item.capability.name} ${item.capability.displayName}`.toLocaleLowerCase().includes(search.trim().toLocaleLowerCase()));
  function defaultRelease(candidate: CapabilityCandidate) {
    return candidate.releases.find((release) => release.version === candidate.capability.tags.latest) ?? candidate.releases[0];
  }
  function select(name: string, version?: string) {
    const candidate = candidates.find((item) => item.capability.name === name);
    const release = candidate && (version ? candidate.releases.find((item) => item.version === version) : defaultRelease(candidate));
    if (!candidate || !release) return;
    onChange({ ...role, capabilityRefs: [...role.capabilityRefs.filter((ref) => ref.kind !== kind || ref.name !== name), referenceFor(candidate.capability, release)] });
  }
  return <Disclosure title={label} meta={<span className="text-xs">{t("catalog.sentences.fusion_managed_role_form.value33", { value0: refs.length })}</span>} defaultOpen>
    <div className="grid min-w-0 gap-3">
      <div className="grid min-w-0 gap-2" role="list" aria-label={t("catalog.fusionManagedRoleForm.linkedText", { value0: label })}>
        {refs.length === 0 && <p className="m-0 text-xs text-muted-foreground">{t("catalog.sentences.fusion_managed_role_form.no34", { value0: label })}</p>}
        {refs.map((ref) => {
          const candidate = candidates.find((item) => item.capability.name === ref.name);
          const pinned = candidate?.releases.some((release) => release.version === ref.version && referenceFor(candidate.capability, release).digest === ref.digest);
          return <div role="listitem" key={ref.name} className="grid min-w-0 gap-2 rounded-lg border border-border p-2.5 grid-cols-[minmax(0,1fr)_auto] items-center">
            <span className="min-w-0"><strong className="block truncate text-xs" title={candidate?.capability.displayName ?? ref.name}>{candidate?.capability.displayName ?? ref.name}</strong><code className="block truncate text-3xs text-muted-foreground">{ref.name}</code>{!pinned && <span className="block text-3xs text-warning">{t("catalog.fusionManagedRoleForm.thePinnedVersionIsCurrentlyUnavailableItsExistingReference")}</span>}</span>
            <Button type="button" variant="ghost" size="sm" aria-label={t("catalog.fusionManagedRoleForm.remove", { value0: label, value1: ref.name })} onClick={() => onChange({ ...role, capabilityRefs: role.capabilityRefs.filter((item) => item.kind !== kind || item.name !== ref.name) })}>{t("catalog.fusionManagedRoleForm.removeText")}</Button>
          </div>;
        })}
      </div>
      <div className="border-t border-border pt-3"><strong className="text-xs font-medium">{t("catalog.sentences.fusion_managed_role_form.search35", { value0: label })}</strong></div>
      <div className="flex min-w-0 flex-wrap items-center gap-2">
        <Input className="min-w-0 flex-1 basis-40" aria-label={t("catalog.fusionManagedRoleForm.search", { value0: label })} placeholder={t("catalog.fusionManagedRoleForm.searchText", { value0: label })} value={search} onChange={(event) => setSearch(event.target.value)} />
        <Button type="button" variant="ghost" size="sm" aria-label={t("catalog.fusionManagedRoleForm.selectAllSearchResults", { value0: label })} disabled={loading || failed || !available.length} onClick={() => onChange({ ...role, capabilityRefs: [...role.capabilityRefs, ...available.map((candidate) => referenceFor(candidate.capability, defaultRelease(candidate)))] })}>{t("catalog.fusionManagedRoleForm.selectAll")}</Button>
      </div>
      {loading && <p role="status" className="text-xs text-muted-foreground">{t("catalog.sentences.fusion_managed_role_form.loading36", { value0: label })}</p>}
      {failed && <p role="alert" className="text-xs text-destructive">{t("catalog.sentences.fusion_managed_role_form.unable37", { value0: label })}</p>}
      {!loading && !failed && !available.length && <p className="text-xs text-muted-foreground">{search ? t("catalog.fusionManagedRoleForm.noMatchingAvailableToAdd", { value0: label }) : kind === "mcp" ? t("catalog.fusionManagedRoleForm.noMcpToLink") : t("catalog.fusionManagedRoleForm.noPublishedSkillsAvailableToAdd")}</p>}
      <div className="grid max-h-60 min-w-0 gap-1 overflow-y-auto overscroll-contain" role="list" aria-label={t("catalog.fusionManagedRoleForm.add", { value0: label })}>
        {available.map((candidate) => <div className="flex min-w-0 items-center justify-between gap-2 border-b border-border/60 py-2 last:border-0" role="listitem" key={candidate.capability.name}>
          <span className="min-w-0"><strong className="block truncate text-xs font-medium">{candidate.capability.displayName}</strong><span className="block truncate text-2xs text-muted-foreground">{candidate.capability.name}</span></span>
          <Button type="button" variant="outline" size="sm" aria-label={t("catalog.fusionManagedRoleForm.link", { value0: label, value1: candidate.capability.name })} onClick={() => select(candidate.capability.name)}>{t("catalog.fusionManagedRoleForm.addText")}</Button>
        </div>)}
      </div>
    </div>
  </Disclosure>;
}

export function managedReleaseSupported(capability: Capability, rawManifest: string) {
  if (capability.kind !== "mcp") return true;
  try { const manifest = parseDocument(rawManifest).toJS() as { spec?: { type?: unknown; url?: unknown; connectorSlots?: unknown; credentialHeaders?: unknown } } | undefined; const spec = manifest?.spec; return spec?.type === "remote" && remoteMCPURL(spec.url) && emptyCredentialDeclaration(spec.connectorSlots) && emptyCredentialDeclaration(spec.credentialHeaders); } catch { return false; }
}

function emptyCredentialDeclaration(value: unknown) { return value === undefined || Array.isArray(value) && value.length === 0; }

// 地址是否可用由服务端的 MCP 地址策略决定；这里只排除不是 HTTP(S) 或带凭据的地址。
function remoteMCPURL(value: unknown) {
  if (typeof value !== "string") return false;
  try {
    const url = new URL(value);
    return (url.protocol === "https:" || url.protocol === "http:") && !url.username && !url.password;
  } catch { return false; }
}
