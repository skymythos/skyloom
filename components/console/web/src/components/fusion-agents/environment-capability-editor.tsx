import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Plus, X } from "lucide-react";
import { listMarketplaceAssets } from "../../lib/http-api";
import type { EnvironmentCapabilityInput, EnvironmentVariableDraft } from "../../lib/environment-config-api";
import type { Capability } from "../../lib/fusion-agents/contract";
import { parseCapabilityRef } from "../../lib/fusion-agents/capability-ref";
import { resolveVariableDraft, environmentVariableReference } from "../../lib/environment-variable-draft";
import { PageSection } from "../product/page";
import { QueryState } from "../query-state";
import { Badge } from "../ui/badge";
import { Button } from "../ui/button";
import { Dialog } from "../ui/dialog";
import { MultiSelect } from "../ui/multi-select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "../ui/table";
import { useI18n } from "../use-i18n";

type Props = {
  workspaceId: string;
  userId?: string;
  selected: EnvironmentCapabilityInput[];
  catalog: Capability[];
  knownNames?: Record<string, string>;
  unavailableRefs?: string[];
  variables: EnvironmentVariableDraft[];
  onChange: (selected: EnvironmentCapabilityInput[]) => void;
};

function isInternalSaveVersion(version: string): boolean {
  return /^0\.0\.0-save(?:d)?\./.test(version);
}

function capabilityDisplayName(
  ref: string,
  catalog: Capability[],
  knownNames?: Record<string, string>,
  available?: { value: string; label: string }[],
): string {
  const fromCatalog = catalog.find((item) => item.id === ref)?.name;
  if (fromCatalog) return fromCatalog;
  const fromKnown = knownNames?.[ref];
  if (fromKnown) return fromKnown;
  const parsed = parseCapabilityRef(ref);
  if (!parsed) return ref;
  const fromAvailable = available?.find((option) => {
    const candidate = parseCapabilityRef(option.value);
    return candidate?.kind === parsed.kind && candidate.assetId === parsed.assetId;
  });
  if (fromAvailable) return fromAvailable.label.split(" · ")[0] || fromAvailable.label;
  return isInternalSaveVersion(parsed.version) ? parsed.assetId : `${parsed.assetId}@${parsed.version}`;
}

export function EnvironmentCapabilityEditor(props: Props) {
  const { t } = useI18n();
  const [picker, setPicker] = useState(false);
  const unavailable = new Set(props.unavailableRefs ?? []);
  const available = useQuery({
    queryKey: ["environment-config", "capability-catalog", props.workspaceId, props.userId],
    queryFn: () => environmentCapabilityOptions(props.workspaceId),
    enabled: props.selected.length > 0,
    retry: false,
    staleTime: 30_000,
  });
  const updates = props.selected.flatMap((selected) => {
    const current = parseCapabilityRef(selected.ref);
    const latest = available.data?.find((option) => {
      const candidate = parseCapabilityRef(option.value);
      return candidate?.assetId === current?.assetId && candidate?.kind === current?.kind;
    });
    return latest && latest.value !== selected.ref
      ? [{ current: selected, latest, version: parseCapabilityRef(latest.value)!.version }]
      : [];
  });
  return (
    <>
      <PageSection
        title={t("environment.bindings.availableCapabilities")}
        description={t("environment.bindings.capabilityHelp")}
        actions={
          <Button size="sm" variant="outline" onClick={() => setPicker(true)}>
            <Plus className="size-3.5" />
            {t("environment.bindings.chooseCapabilities")}
          </Button>
        }
      >
        <div className="flex flex-wrap gap-2">
          {props.selected.map((capability) => {
            const displayName = capabilityDisplayName(capability.ref, props.catalog, props.knownNames, available.data);
            const isUnavailable = unavailable.has(capability.ref);
            return (
              <Badge key={capability.ref} tone={isUnavailable ? "destructive" : "muted"}>
                <span>{displayName}</span>
                <span className="ml-1 opacity-75">{capability.kind}</span>
                {isUnavailable && (
                  <Button
                    type="button"
                    variant="destructive-ghost"
                    size="icon"
                    className="ml-0.5 size-4 min-h-4 rounded-full p-0 hover:bg-destructive/15"
                    aria-label={t("environment.bindings.removeUnavailable", { name: displayName })}
                    onClick={() => props.onChange(props.selected.filter((item) => item.ref !== capability.ref))}
                  >
                    <X className="size-3" aria-hidden="true" />
                  </Button>
                )}
              </Badge>
            );
          })}
        </div>
        {props.selected.some((item) => unavailable.has(item.ref)) && (
          <p role="status" className="mt-2 text-xs text-destructive">
            {t("environment.bindings.unavailableCapabilityHint")}
          </p>
        )}
        <p className="mt-3 text-xs text-muted-foreground">{t("environment.bindings.capabilityVersions")}</p>
        <div className="mt-3 grid gap-2">
          {updates.map((update) => (
            <div key={update.current.ref} className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <span>{capabilityDisplayName(update.current.ref, props.catalog, props.knownNames, available.data)}</span>
              <Button
                size="sm"
                variant="outline"
                onClick={() =>
                  props.onChange(
                    props.selected.map((item) => (item.ref === update.current.ref ? { ...item, ref: update.latest.value } : item)),
                  )
                }
              >
                {/^0\.0\.0-save\.\d+$/.test(update.version)
                  ? t("environment.bindings.updateCapabilityLatest")
                  : t("environment.bindings.updateCapability", { version: update.version })}
              </Button>
            </div>
          ))}
        </div>
        {available.isError && (
          <p role="alert" className="mt-3 text-xs text-destructive">
            {t("environment.bindings.loadFailed")}
          </p>
        )}
      </PageSection>
      <EnvironmentDependencyTable selected={props.selected} catalog={props.catalog} variables={props.variables} />
      {picker && <EnvironmentCapabilityPicker {...props} onClose={() => setPicker(false)} />}
    </>
  );
}
function EnvironmentCapabilityPicker({ workspaceId, userId, selected, catalog: resolvedCatalog, knownNames, onChange, onClose }: Props & { onClose: () => void }) {
  const { t } = useI18n();
  const [draft, setDraft] = useState(selected.filter((item) => item.kind !== "cli").map((item) => item.ref));
  const catalog = useQuery({
    queryKey: ["environment-config", "capability-catalog", workspaceId, userId],
    queryFn: () => environmentCapabilityOptions(workspaceId),
    staleTime: 30_000,
    retry: false,
  });
  const options = [
    ...(catalog.data ?? []),
    ...selected
      .filter((item) => item.kind !== "cli" && !catalog.data?.some((option) => option.value === item.ref))
      .map((item) => ({ value: item.ref, label: capabilityDisplayName(item.ref, resolvedCatalog, knownNames, catalog.data) })),
  ];
  const save = () => {
    const next = draft.flatMap((ref) => {
      const parsed = parseCapabilityRef(ref);
      return parsed ? [{ kind: parsed.kind, ref, workspaceId }] : [];
    });
    onChange([...selected.filter((item) => item.kind === "cli"), ...next]);
    onClose();
  };
  return (
    <Dialog
      open
      title={t("environment.bindings.chooseCapabilities")}
      onClose={onClose}
      footer={
        <>
          <Button variant="outline" onClick={onClose}>
            {t("agents.action.cancel")}
          </Button>
          <Button disabled={!catalog.data} onClick={save}>
            {t("common.doneSelecting")}
          </Button>
        </>
      }
    >
      <QueryState query={catalog} isEmpty={catalog.data?.length === 0} empty={{ title: t("agents.environments.empty") }}>
        <MultiSelect
          label={t("environment.bindings.chooseCapabilities")}
          placeholder={t("environment.bindings.chooseCapabilities")}
          searchable
          display="tags"
          options={options}
          value={draft}
          onValueChange={setDraft}
        />
      </QueryState>
    </Dialog>
  );
}
async function environmentCapabilityOptions(workspaceId: string) {
  const groups = await Promise.all(
    (["mcp", "skill"] as const).flatMap((kind) =>
      (["workspace", "public"] as const).map((scope) =>
        listMarketplaceAssets({ scope, workspaceId: scope === "workspace" ? workspaceId : undefined, kind }),
      ),
    ),
  );
  const assets = [...new Map(groups.flat().map((asset) => [asset.id, asset])).values()];
  return assets.flatMap((asset) => {
    const version = asset.latestVersion;
    const release = asset.releases.find((item) => item.version === version);
    return asset.status === "active" && version && release
      ? [{
          value: `${asset.kind}/${asset.id}@${version}`,
          label: `${asset.displayName || asset.name} · ${isInternalSaveVersion(version) ? asset.kind : `${asset.kind} · ${version}`}`,
        }]
      : [];
  });
}
export function environmentDependencies(selected: EnvironmentCapabilityInput[], catalog: Capability[]) {
  const dependencies = new Map<string, string[]>();
  for (const selection of selected) {
    const capability = catalog.find((item) => item.id === selection.ref);
    for (const key of capability?.template?.platformKeys ?? [])
      dependencies.set(key, [...new Set([...(dependencies.get(key) ?? []), capability!.name])]);
  }
  return [...dependencies].map(([key, capabilities]) => ({ key, capabilities }));
}
function EnvironmentDependencyTable({ selected, catalog, variables }: Pick<Props, "selected" | "catalog" | "variables">) {
  const { t } = useI18n();
  const dependencies = environmentDependencies(selected, catalog);
  if (!dependencies.length) return null;
  return (
    <PageSection title={t("environment.bindings.dependencies")}>
      <Table className="text-xs">
        <TableHeader>
          <TableRow>
            <TableHead>{t("agents.environments.values.keyLabel")}</TableHead>
            <TableHead>{t("environment.bindings.usedBy")}</TableHead>
            <TableHead>{t("environment.bindings.status")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {dependencies.map((dependency) => {
            const resolution = resolveVariableDraft(dependency.key, variables);
            return (
              <TableRow key={dependency.key}>
                <TableCell>
                  <code>{environmentVariableReference(dependency.key)}</code>
                </TableCell>
                <TableCell>{dependency.capabilities.join("、")}</TableCell>
                <TableCell>
                  {resolution.cycle
                    ? t("environment.bindings.cycle", { keys: resolution.cycle.join(" → ") })
                    : resolution.missing.length
                      ? t("environment.bindings.missing", { keys: resolution.missing.join("、") })
                      : t("environment.bindings.ready")}
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </PageSection>
  );
}
