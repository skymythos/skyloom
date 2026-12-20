import { useI18n } from "./use-i18n";
import { useEffect, useMemo } from "react";
import type { EnvironmentArtifactKind } from "../lib/environment-config-api";
import { Badge } from "./ui/badge";
import { Checkbox } from "./ui/checkbox";
import { Disclosure } from "./ui/disclosure";

export interface ArtifactConfigurationBinding {
  environmentId: string;
  artifacts: Array<{ kind: EnvironmentArtifactKind; id: string; version: string; templateVersion: string }>;
}

export interface EnvironmentArtifactCandidate {
  kind: EnvironmentArtifactKind;
  id: string;
  version: string;
  label: string;
}

const candidateKey = (candidate: Pick<EnvironmentArtifactCandidate, "kind" | "id">) => `${candidate.kind}:${candidate.id}`;

function currentBinding(candidate: EnvironmentArtifactCandidate, installing: boolean): ArtifactConfigurationBinding["artifacts"][number] {
  return { kind: candidate.kind, id: candidate.id, version: candidate.kind === "mcp" ? "current" : candidate.version, templateVersion: installing && candidate.kind === "skill" ? "" : "current" };
}

export function EnvironmentBindingSelect({ candidates, value, onChange, mode = "runtime", title, description, requiredCandidates = false, disabled = false }: { workspaceId: string; candidates: EnvironmentArtifactCandidate[]; value?: ArtifactConfigurationBinding; onChange: (value: ArtifactConfigurationBinding | undefined) => void; mode?: "runtime" | "install"; title?: string; description?: string; requiredCandidates?: boolean; disabled?: boolean }) {
  const { t } = useI18n();
  const installing = mode === "install";
  description ??= t(installing ? "resourceReferences.installDescription" : "resourceReferences.runtimeDescription");
  title ??= t(installing ? "environment.environmentBindingSelect.installSkillsAndMcp" : "resourceReferences.runtimeParameters");
  const uniqueCandidates = useMemo(() => Array.from(new Map(candidates.filter(item => item.version).map(item => [candidateKey(item), item])).values()), [candidates]);
  const selected = new Set((value?.artifacts ?? []).map(candidateKey));
  const enabled = installing || value !== undefined;
  const normalized = uniqueCandidates.filter(candidate => requiredCandidates || selected.has(candidateKey(candidate))).map(candidate => currentBinding(candidate, installing));
  useEffect(() => {
    if (!value || disabled) return;
    if (value.environmentId !== "default" || JSON.stringify(value.artifacts) !== JSON.stringify(normalized)) onChange({ environmentId: "default", artifacts: normalized });
  }, [disabled, normalized, onChange, value]);

  const setEnabled = (next: boolean) => onChange(next ? { environmentId: "default", artifacts: requiredCandidates ? uniqueCandidates.map(candidate => currentBinding(candidate, installing)) : [] } : undefined);
  const setSelected = (candidate: EnvironmentArtifactCandidate, checked: boolean) => {
    const next = (value?.artifacts ?? []).filter(item => candidateKey(item) !== candidateKey(candidate));
    if (checked) next.push(currentBinding(candidate, installing));
    onChange({ environmentId: "default", artifacts: next });
  };

  return <Disclosure className="@container rounded-xl border border-border bg-muted/20" title={title} defaultOpen>
    <div className="grid gap-4"><p className="m-0 text-xs leading-5 text-muted-foreground">{description}</p>
      {!installing && <label className="flex min-w-0 items-start gap-2.5 text-sm text-foreground"><Checkbox aria-label={t("resourceReferences.usePersonalParameters")} checked={enabled} disabled={disabled || uniqueCandidates.length === 0} onCheckedChange={checked => setEnabled(checked === true)} /><span className="font-semibold">{t("resourceReferences.usePersonalParameters")}</span></label>}
      {uniqueCandidates.length === 0 ? <p className="m-0 text-xs leading-5 text-muted-foreground">{t("resourceReferences.noAvailableResources")}</p> : enabled && <div className="grid gap-2" aria-label={t("environment.environmentBindingSelect.bindableAssets")}>
        {uniqueCandidates.map(candidate => <div key={candidateKey(candidate)} className="grid min-w-0 gap-2 rounded-lg border border-border bg-background p-3">
          <label className="flex min-w-0 items-start gap-2.5"><Checkbox aria-label={t("environment.environmentBindingSelect.bindValue", { value1: candidate.label })} checked={selected.has(candidateKey(candidate))} disabled={disabled || requiredCandidates} onCheckedChange={next => setSelected(candidate, next === true)} /><span className="min-w-0"><span className="block truncate text-sm font-medium text-foreground">{candidate.label}</span><span className="mt-1 flex flex-wrap items-center gap-1.5"><Badge className="border-0 bg-muted text-muted-foreground">{candidate.kind.toUpperCase()}</Badge><code className="truncate text-2xs text-muted-foreground">{candidate.id}</code></span></span></label>
        </div>)}
      </div>}
    </div>
  </Disclosure>;
}
