import { formatTranslatedError, LocalizedError } from "../lib/i18n-errors";
import { useI18n } from "../components/use-i18n";
import { useEffect, useRef, useState, type RefObject } from "react";
import { useMutation } from "@tanstack/react-query";
import { useSettingsMutation } from "../lib/settings-mutation";
import { SaveButton } from "../components/ui/save-button";
import { ChevronLeft, ChevronRight, Pencil, Search, X } from "lucide-react";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerTitle,
} from "../components/ui/drawer";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { Disclosure } from "../components/ui/disclosure";
import {
  Table, TableActionButton, TableActions,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../components/ui/table";
import { useSettingsDraftGuard } from "../components/settings-draft-guard";
import {
  listSandboxProviderInstances,
  saveSandboxProviderInstance,
} from "../lib/http-api";
import type {
  SandboxProviderDefinition,
  SandboxProviderInstance,
  SandboxRuntimeCatalog,
} from "../lib/types";
import {
  allocationLabels,
  clusterName,
  clusterUses,
  connectionLabel,
  resourceNumber,
  runtimeKindLabel,
  runtimeKinds,
  type RuntimeKind,
} from "./runtime-environment-model";
import {
  E2BClusterEditFields,
  E2BClusterInfoRows,
  e2bDraftFrom,
  toE2BClusterConfig,
  validClusterEndpoint,
  validE2BDraft,
  type E2BClusterDraft,
} from "./runtime-e2b-cluster-fields";

export function RuntimeProviderCatalog({
  clusters,
  definitions,
  catalog,
  onCluster,
  onRuntime,
}: {
  clusters: SandboxProviderInstance[];
  definitions: SandboxProviderDefinition[];
  catalog: SandboxRuntimeCatalog;
  onCluster: (cluster: SandboxProviderInstance, editing?: boolean) => void;
  onRuntime: (kind: RuntimeKind) => void;
}) {
  const { t, locale } = useI18n();
  const [search, setSearch] = useState("");
  const [provider, setProvider] = useState("all");
  const [state, setState] = useState("all");
  const [usage, setUsage] = useState("all");
  const [page, setPage] = useState(0);
  const [pageSize, setPageSize] = useState(10);
  const filtered = clusters.filter((cluster) => {
    const uses = clusterUses(catalog, cluster.id);
    const matchesUsage =
      usage === "all" ||
      (usage === "none"
        ? uses.length === 0
        : uses.includes(usage as RuntimeKind));
    return (
      `${clusterName(cluster)} ${cluster.id}`
        .toLowerCase()
        .includes(search.trim().toLowerCase()) &&
      (provider === "all" || cluster.providerId === provider) &&
      (state === "all" || cluster.state === state) &&
      matchesUsage
    );
  });
  const pages = Math.max(1, Math.ceil(filtered.length / pageSize));
  const currentPage = Math.min(page, pages - 1);
  const rows = filtered.slice(
    currentPage * pageSize,
    (currentPage + 1) * pageSize,
  );
  const filter = (setter: (value: string) => void) => (value: string) => {
    setter(value);
    setPage(0);
  };
  return (
    <section data-slot="runtime-provider-catalog" className="min-w-0">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="relative w-64">
          <Search
            size={15}
            className="pointer-events-none absolute top-3 left-3 text-muted-foreground"
          />
          <Input
            aria-label={t("runtime.runtimeClusterMembers.searchClusterNameOrId")}
            placeholder={t("runtime.runtimeClusterMembers.searchClusterNameOrId")}
            className="pl-9"
            value={search}
            onChange={(event) => filter(setSearch)(event.target.value)}
          />
        </div>
        <div className="w-48">
          <SelectControl
            ariaLabel={t("runtime.runtimeProviderCatalog.providerFilter")}
            value={provider}
            placeholder={t("runtime.runtimeProviderCatalog.allProviders")}
            options={[
              { value: "all", label: t("runtime.runtimeProviderCatalog.allProviders") },
              ...definitions.map((item) => ({
                value: item.id,
                label: item.name,
              })),
            ]}
            onChange={filter(setProvider)}
          />
        </div>
        <div className="w-40">
          <SelectControl
            ariaLabel={t("runtime.runtimeProviderCatalog.allocationStatusFilter")}
            value={state}
            placeholder={t("runtime.runtimeProviderCatalog.allAllocationStatuses")}
            options={[
              { value: "all", label: t("runtime.runtimeProviderCatalog.allAllocationStatuses") },
              ...Object.entries(allocationLabels(t)).map(([value, label]) => ({
                value,
                label,
              })),
            ]}
            onChange={filter(setState)}
          />
        </div>
        <div className="w-44">
          <SelectControl
            ariaLabel={t("runtime.runtimeProviderCatalog.purposeFilter")}
            value={usage}
            placeholder={t("runtime.runtimeProviderCatalog.allPurposes")}
            options={[
              { value: "all", label: t("runtime.runtimeProviderCatalog.allPurposes") },
              ...runtimeKinds.map((value) => ({
                value,
                label: runtimeKindLabel(value, t),
              })),
              { value: "none", label: t("runtime.runtimeProviderCatalog.noBoundPurpose") },
            ]}
            onChange={filter(setUsage)}
          />
        </div>
        <span className="ml-auto text-xs text-muted-foreground">
          {filtered.length} {t("runtime.runtimeClusterMembers.clusters")}</span>
      </div>
      <Table
        aria-label={t("runtime.runtimeProviderCatalog.providerClusterCatalog")}
        tabIndex={0}
        className="w-full min-w-224 table-fixed border-y border-border text-xs"
      >
        <TableHeader className="bg-surface-subtle">
          <TableRow>
            <TableHead className="w-2/12 whitespace-normal">{t("runtime.runtimeClusterMembers.cluster")}</TableHead>
            <TableHead className="w-2/12 whitespace-normal">{t("runtime.runtimeProviderCatalog.providerPlatform")}</TableHead>
            <TableHead className="w-32 whitespace-normal">{t("workflow.worknodeInspector.status")}</TableHead>
            <TableHead className="w-5/12 whitespace-normal">{t("runtime.runtimeProviderCatalog.resourceAllocationAllocatedTotal")}</TableHead>
            <TableHead className="w-36 whitespace-normal">{t("runtime.runtimeProviderCatalog.boundPurposes")}</TableHead>
            <TableHead className="w-24 text-right">{t("cowork.agentCoworkPage.actions")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((cluster) => {
            const uses = clusterUses(catalog, cluster.id);
            const providerLabel = definitions.find((item) => item.id === cluster.providerId)?.name ?? cluster.providerId;
            const platformLabel = cluster.platforms.join(", ") || t("runtime.runtimeProviderCatalog.platformNotDeclared");
            const connLabel = connectionLabel(cluster, t);
            const allocLabel = allocationLabels(t)[cluster.state];
            return (
              <TableRow key={cluster.id}>
                <TableCell className="min-w-0 overflow-hidden py-2.5">
                  <Button variant="link" className="h-auto max-w-full whitespace-normal p-0 text-left" onClick={() => onCluster(cluster)}>{clusterName(cluster)}</Button>
                  <code className="mt-1 block max-w-full truncate text-xs text-muted-foreground" title={cluster.id}>{cluster.id}</code>
                </TableCell>
                <TableCell className="min-w-0 overflow-hidden whitespace-normal">
                  <span className="block truncate" title={providerLabel}>{providerLabel}</span>
                  <p className="mt-1 truncate font-mono text-xs text-muted-foreground" title={platformLabel}>{platformLabel}</p>
                </TableCell>
                <TableCell className="min-w-0 overflow-hidden whitespace-normal">
                  <span className="block truncate" title={connLabel}>{connLabel}</span>
                  <p className="mt-1 truncate text-xs text-muted-foreground" title={allocLabel}>{allocLabel}</p>
                </TableCell>
                <TableCell className="min-w-0 overflow-hidden"><ResourceWatermarks cluster={cluster} compact /></TableCell>
                <TableCell className="min-w-0 overflow-hidden">
                  <div className="flex min-w-0 flex-col items-start gap-1">
                    {uses.length ? uses.map((kind) => (
                      <Button key={kind} variant="link" size="sm" className="max-w-full truncate text-left" onClick={() => onRuntime(kind)}>{runtimeKindLabel(kind, t)}</Button>
                    )) : <span className="text-muted-foreground">{t("runtime.runtimeProviderCatalog.noBoundPurpose")}</span>}
                  </div>
                </TableCell>
                <TableCell className="text-right">
                  <TableActions><TableActionButton aria-label={t("cowork.agentCoworkPage.editValue", { value1: clusterName(cluster) })} onClick={() => onCluster(cluster, true)}><Pencil aria-hidden="true" />{t("environment.environmentManagementPage.edit")}</TableActionButton></TableActions>
                </TableCell>
              </TableRow>
            );
          })}
          {!rows.length && (
            <TableRow>
              <TableCell
                colSpan={6}
                className="py-10 text-center text-muted-foreground"
              >
                {clusters.length ? t("runtime.runtimeClusterMembers.noMatchingClusters") : t("runtime.runtimeProviderCatalog.noProviderClustersConnectedYet")}
              </TableCell>
            </TableRow>
          )}
        </TableBody>
      </Table>
      <footer className="flex items-center justify-between gap-4 border-b border-border py-4 text-xs text-muted-foreground">
        <span>
          {filtered.length
            ? `${currentPage * pageSize + 1}–${Math.min((currentPage + 1) * pageSize, filtered.length)}`
            : "0"}{" "}
          / {filtered.length} {t("runtime.runtimeClusterMembers.clusters")}</span>
        <div className="flex items-center gap-3">
          <SelectControl
            width="auto"
            ariaLabel={t("runtime.runtimeProviderCatalog.clustersPerPage")}
              value={String(pageSize)}
              placeholder={t("runtime.runtimeProviderCatalog.rowsPerPage")}
              options={[10, 20, 50].map((value) => ({
                value: String(value),
                label: t("runtime.runtimeProviderCatalog.valueRowsPage", { value1: value }),
              }))}
              onChange={(value) => {
                setPageSize(Number(value));
                setPage(0);
              }}
            />
          <Button
            size="icon"
            variant="ghost"
            disabled={currentPage === 0}
            aria-label={t("runtime.runtimeProviderCatalog.previousClusterPage")}
            onClick={() => setPage(currentPage - 1)}
          >
            <ChevronLeft size={16} />
          </Button>
          <span>
            {currentPage + 1} / {pages}
          </span>
          <Button
            size="icon"
            variant="ghost"
            disabled={currentPage >= pages - 1}
            aria-label={t("runtime.runtimeProviderCatalog.nextClusterPage")}
            onClick={() => setPage(currentPage + 1)}
          >
            <ChevronRight size={16} />
          </Button>
        </div>
      </footer>
    </section>
  );
}

type ClusterDraft = {
  name: string;
  providerId: string;
  endpoint: string;
  token: string;
  cpu: string;
  memory: string;
  state: SandboxProviderInstance["state"];
  capacity: SandboxProviderInstance["capacity"];
} & E2BClusterDraft;
function draftFrom(cluster: SandboxProviderInstance | null): ClusterDraft {
  return {
    name: cluster?.name ?? "",
    providerId: cluster?.providerId ?? "",
    endpoint: cluster?.endpoint ?? "",
    token: "",
    cpu: cluster?.cpuBudgetMillis ? String(cluster.cpuBudgetMillis / 1000) : "",
    memory: cluster?.memoryBudgetMiB
      ? String(cluster.memoryBudgetMiB / 1024)
      : "",
    state: cluster?.state ?? "enabled",
    capacity: cluster?.capacity ?? "unknown",
    ...e2bDraftFrom(cluster?.e2bConfig),
  };
}

/** 查看、编辑和接入在同一个受控 Drawer 中；Token 只驻留内存，关闭或保存后清空。 */
export function ProviderClusterDrawer({
  cluster,
  definitions,
  editingInitially = false,
  fallbackFocusRef,
  onClose,
  onSaved,
}: {
  cluster: SandboxProviderInstance | null;
  definitions: SandboxProviderDefinition[];
  editingInitially?: boolean;
  fallbackFocusRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
  onSaved: (cluster: SandboxProviderInstance) => void;
}) {
  const { t, locale } = useI18n();
  const [editing, setEditing] = useState(editingInitially || !cluster);
  const [saved, setSaved] = useState(cluster);
  const [draft, setDraft] = useState(() => draftFrom(cluster));
  const [baseline, setBaseline] = useState(() => draftFrom(cluster));
  const nameInput = useRef<HTMLInputElement>(null);
  const mounted = useRef(false);
  useEffect(() => {
    if (mounted.current && editing) nameInput.current?.focus();
    mounted.current = true;
  }, [editing]);
  const update = (next: Partial<ClusterDraft>) =>
    setDraft((value) => ({ ...value, ...next }));
  const definition = definitions.find((value) => value.id === draft.providerId);
  const builtin = draft.endpoint.trim().startsWith("builtin://");
  const isE2B = draft.providerId === "e2b";
  const cpu = Math.round(Number(draft.cpu) * 1000);
  const memory = Math.round(Number(draft.memory) * 1024);
  const valid = Boolean(
    draft.name.trim() &&
    definition &&
    validClusterEndpoint(draft.providerId, draft.endpoint) &&
    (!isE2B || validE2BDraft(draft)) &&
    Number.isSafeInteger(cpu) &&
    cpu > 0 &&
    Number.isSafeInteger(memory) &&
    memory > 0 &&
    (builtin || draft.token.trim() || saved?.connectionTokenConfigured),
  );
  const save = useSettingsMutation({
    meta: { feedback: { error: "inline" } },
    mutationFn: () => {
      if (!valid || !definition) throw new LocalizedError("runtime.runtimeProviderCatalog.completeConnectionSettingsAndResourceBudgets");
      const instance = saved
        ? { ...saved }
        : {
            id: "",
            providerId: definition.id,
            protocolVersions: definition.protocolVersions,
            features: definition.features,
            artifactKinds: definition.artifactKinds,
            platforms: definition.platforms,
            runnerAccessModes: (builtin || definition.id === "e2b"
              ? ["direct"]
              : [
                  "provider-relay",
                ]) as SandboxProviderInstance["runnerAccessModes"],
          };
      const {
        revision: _revision,
        updatedAt: _updatedAt,
        updatedBy: _updatedBy,
        connectionTokenConfigured: _configured,
        connectionStatus: _status,
        supportsPersistentWorkspace: _persistent,
        allocationStatus: _allocation,
        allocatedCpuMillis: _cpu,
        allocatedMemoryMiB: _memory,
        credentialRef: _credential,
        region: _region,
        ...editable
      } = instance as SandboxProviderInstance;
      return saveSandboxProviderInstance({
        instance: {
          ...editable,
          name: draft.name.trim(),
          providerId: definition.id,
          endpoint: draft.endpoint.trim(),
          state: draft.state,
          capacity: draft.capacity,
          cpuBudgetMillis: cpu,
          memoryBudgetMiB: memory,
          e2bConfig: definition.id === "e2b" ? toE2BClusterConfig(draft) : undefined,
        },
        expectedRevision: saved?.revision ?? 0,
        connectionToken: draft.token.trim() || undefined,
      });
    },
    onSuccess: (value) => {
      setSaved(value);
      const clean = draftFrom(value);
      setDraft(clean);
      setBaseline(clean);
      setEditing(false);
      onSaved(value);
    },
  });
  const reload = useMutation({
    mutationFn: async () => {
      const latest = (await listSandboxProviderInstances()).find(
        (value) => value.id === saved?.id,
      );
      if (!latest) throw new LocalizedError("runtime.runtimeProviderCatalog.theClusterNoLongerExistsCloseDetails");
      return latest;
    },
    onSuccess: (value) => {
      setSaved(value);
      const clean = draftFrom(value);
      setDraft(clean);
      setBaseline(clean);
      save.reset();
      onSaved(value);
    },
  });
  const busy = save.isPending || reload.isPending;
  const close = () => {
    setDraft(draftFrom(saved));
    save.reset();
    reload.reset();
    onClose();
  };
  const dirty = editing && JSON.stringify(draft) !== JSON.stringify(baseline);
  const guard = useSettingsDraftGuard(dirty, busy, close);
  const cancelEditing = () => {
    setDraft(draftFrom(saved));
    setBaseline(draftFrom(saved));
    save.reset();
    reload.reset();
    if (saved) setEditing(false);
    else close();
  };
  return (
    <>
      <Drawer
        open
        onOpenChange={(open) => {
          if (!open) guard.requestClose();
        }}
      >
        <DrawerContent
          fallbackFocusRef={fallbackFocusRef}
          className="flex w-[min(44rem,calc(100vw-3rem))] flex-col"
          onOpenAutoFocus={(event) => {
            if (editing && nameInput.current) {
              event.preventDefault();
              nameInput.current.focus();
            }
          }}
          onEscapeKeyDown={(event) => {
            if (busy) event.preventDefault();
          }}
        >
          <header className="flex shrink-0 items-start justify-between gap-4 border-b border-border p-6">
            <div className="min-w-0">
              <DrawerTitle className="break-words text-base font-semibold">
                {saved ? clusterName(saved) : t("runtime.runtimeProviderCatalog.connectProviderCluster")}
              </DrawerTitle>
              <DrawerDescription className="mt-2 text-xs text-muted-foreground">
                {saved
                  ? t("runtime.runtimeProviderCatalog.clusterIdValue", { value1: saved.id })
                  : t("runtime.runtimeProviderCatalog.configureConnectionSettingsAndTotalAllocatableResources")}
              </DrawerDescription>
            </div>
            <div className="flex items-center gap-1">
              {saved && !editing && (
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => {
                    setEditing(true);
                    setDraft(draftFrom(saved));
                    setBaseline(draftFrom(saved));
                  }}
                >
                  <Pencil size={14} />
                  {t("environment.environmentManagementPage.edit")}</Button>
              )}
              <Button
                variant="ghost"
                size="icon"
                aria-label={t("runtime.runtimeProviderCatalog.closeClusterDetails")}
                disabled={busy}
                onClick={guard.requestClose}
              >
                <X size={17} />
              </Button>
            </div>
          </header>
          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-6">
            {editing ? (
              <fieldset disabled={busy} className="grid gap-5">
                <Field label={t("runtime.runtimeProviderCatalog.clusterName")}>
                  <Input
                    ref={nameInput}
                    aria-label={t("runtime.runtimeProviderCatalog.clusterName")}
                    value={draft.name}
                    onChange={(event) => update({ name: event.target.value })}
                  />
                </Field>
                <Field label={t("runtime.runtimeProviderCatalog.clusterId")}>
                  <Input
                    aria-label={t("runtime.runtimeProviderCatalog.clusterId")}
                    readOnly
                    value={saved?.id ?? t("runtime.runtimeProviderCatalog.generatedAutomaticallyAfterSaving")}
                  />
                </Field>
                <Field label="Provider">
                  <SelectControl
                    ariaLabel="Provider"
                    value={draft.providerId}
                    disabled={Boolean(saved) || busy}
                    placeholder={t("runtime.runtimeProviderCatalog.selectProvider")}
                    options={definitions.map((item) => ({
                      value: item.id,
                      label: item.name,
                    }))}
                    onChange={(providerId) =>
                      update({
                        providerId,
                        endpoint:
                          providerId === "fusion-agent-sandbox"
                            ? "builtin://agent-sandbox"
                            : "",
                        token: "",
                      })
                    }
                  />
                </Field>
                <Field label={t("runtime.runtimeProviderCatalog.connectionAddress")}>
                  <Input
                    aria-label={t("runtime.runtimeProviderCatalog.connectionAddress")}
                    placeholder={
                      isE2B
                        ? "http://sandbox-manager.sandbox-system.svc.cluster.local:8080"
                        : "unix:///run/provider.sock"
                    }
                    value={draft.endpoint}
                    onChange={(event) =>
                      update({ endpoint: event.target.value })
                    }
                  />
                </Field>
                {!builtin && (
                  <Field label={t("runtime.runtimeProviderCatalog.connectionToken")}>
                    <Input
                      aria-label={t("runtime.runtimeProviderCatalog.connectionToken")}
                      type="password"
                      autoComplete="new-password"
                      value={draft.token}
                      onChange={(event) =>
                        update({ token: event.target.value })
                      }
                      placeholder={
                        saved?.connectionTokenConfigured
                          ? t("runtime.runtimeProviderCatalog.leaveBlankToKeepTheExistingToken")
                          : t("runtime.runtimeProviderCatalog.enterProviderConnectionToken")
                      }
                    />
                    <p className="text-xs font-normal leading-5 text-muted-foreground">
                      {t("runtime.runtimeProviderCatalog.tokensAreWriteOnlyLeaveBlankWhen")}</p>
                  </Field>
                )}
                <div className="grid grid-cols-2 gap-4">
                  <Field label={t("runtime.runtimeProviderCatalog.totalCpuCores")}>
                    <Input
                      aria-label={t("runtime.runtimeProviderCatalog.totalCpuCores")}
                      type="number"
                      step="0.001"
                      min="0.001"
                      value={draft.cpu}
                      onChange={(event) => update({ cpu: event.target.value })}
                    />
                  </Field>
                  <Field label={t("runtime.runtimeProviderCatalog.totalMemoryGib")}>
                    <Input
                      aria-label={t("runtime.runtimeProviderCatalog.totalMemoryGib")}
                      type="number"
                      step="0.001"
                      min="0.001"
                      value={draft.memory}
                      onChange={(event) =>
                        update({ memory: event.target.value })
                      }
                    />
                  </Field>
                </div>
                <p className="text-xs text-muted-foreground">
                  {t("runtime.runtimeProviderCatalog.totalsDefineThePlatformAllocationBudgetChanging")}</p>
                <div className="grid grid-cols-2 gap-4">
                  <Field label={t("runtime.runtimeProviderCatalog.allocationStatus")}>
                    <SelectControl
                      ariaLabel={t("runtime.runtimeProviderCatalog.allocationStatus")}
                      value={draft.state}
                      placeholder={t("runtime.runtimeProviderCatalog.allocationStatus")}
                      disabled={busy}
                      options={Object.entries(allocationLabels(t)).map(
                        ([value, label]) => ({ value, label }),
                      )}
                      onChange={(state) =>
                        update({ state: state as ClusterDraft["state"] })
                      }
                    />
                  </Field>
                  <Field label={t("runtime.runtimeProviderCatalog.capacityDeclaration")}>
                    <SelectControl
                      ariaLabel={t("runtime.runtimeProviderCatalog.capacityDeclaration")}
                      value={draft.capacity}
                      placeholder={t("runtime.runtimeProviderCatalog.capacityDeclaration")}
                      disabled={busy}
                      options={[
                        { value: "unknown", label: t("observe.analytics.unknown") },
                        { value: "available", label: t("observe.observabilityRunsPage.available") },
                        { value: "constrained", label: t("runtime.runtimeProviderCatalog.constrained") },
                        { value: "exhausted", label: t("runtime.runtimeProviderCatalog.exhausted") },
                      ]}
                      onChange={(capacity) =>
                        update({
                          capacity: capacity as ClusterDraft["capacity"],
                        })
                      }
                    />
                  </Field>
                </div>
                {isE2B && (
                  <E2BClusterEditFields
                    draft={draft}
                    disabled={busy}
                    onChange={update}
                  />
                )}
              </fieldset>
            ) : saved ? (
              <div className="grid gap-6">
                <dl className="grid gap-4 text-sm">
                  <Info
                    label="Provider"
                    value={
                      definitions.find((item) => item.id === saved.providerId)
                        ?.name ?? saved.providerId
                    }
                  />
                  <Info label={t("runtime.runtimeProviderCatalog.connectionAddress")} value={saved.endpoint} />
                  <Info label={t("runtime.runtimeProviderCatalog.assemblyStatus")} value={connectionLabel(saved, t)} />
                  <Info
                    label={t("runtime.runtimeProviderCatalog.allocationStatus")}
                    value={allocationLabels(t)[saved.state]}
                  />
                  <Info
                    label={t("runtime.runtimeProviderCatalog.connectionToken")}
                    value={
                      saved.endpoint.startsWith("builtin://")
                        ? t("runtime.runtimeProviderCatalog.builtInInProcessCalls")
                        : saved.connectionTokenConfigured
                          ? t("environment.environmentManagementPage.configured")
                          : t("environment.environmentDetail.notConfigured")
                    }
                  />
                  <Info label={t("environment.environmentDetail.platform")} value={saved.platforms.join(", ")} />
                  {saved.providerId === "e2b" && (
                    <E2BClusterInfoRows config={saved.e2bConfig} />
                  )}
                </dl>
                <div>
                  <h3 className="mb-4 text-sm font-semibold">{t("runtime.runtimeProviderCatalog.resourceAllocation")}</h3>
                  <ResourceWatermarks cluster={saved} />
                </div>
                {saved.connectionStatus !== "mounted" && (
                  <p className="text-xs leading-5 text-muted-foreground">
                    {t("runtime.runtimeProviderCatalog.clusterRegisteredUseThisClusterIdFor")}</p>
                )}
              </div>
            ) : null}
            {(saved || definition) && (
              <Disclosure className="mt-6" title={t("runtime.runtimeProviderCatalog.protocolsAndCapabilities")}>
                <dl className="grid gap-4 text-xs">
                  <Info
                    label={t("runtime.runtimeProviderCatalog.protocols")}
                    value={(
                      saved?.protocolVersions ??
                      definition?.protocolVersions ??
                      []
                    ).join(", ")}
                  />
                  <Info
                    label={t("runtime.runtimeProviderCatalog.declaredCapabilities")}
                    value={(saved?.features ?? definition?.features ?? [])
                      .map((item) => `${item.name}@${item.version}`)
                      .join(", ")}
                  />
                  <Info
                    label={t("runtime.runtimeProviderCatalog.artifacts")}
                    value={(
                      saved?.artifactKinds ??
                      definition?.artifactKinds ??
                      []
                    ).join(", ")}
                  />
                </dl>
              </Disclosure>
            )}
            {save.isError && (
              <div className="mt-4 grid gap-3">
                <p
                  role="alert"
                  className="break-words text-sm text-destructive"
                >
                  {t("runtime.runtimeProviderCatalog.unableToSave")}{formatTranslatedError(t, save.error, "runtime.runtimeProviderCatalog.checkConfigurationAndRetry")}
                  {t("runtime.runtimeProviderCatalog.yourInputIsPreserved")}</p>
                {saved && (
                  <Button
                    variant="outline"
                    className="justify-self-start"
                    disabled={busy}
                    onClick={() => reload.mutate()}
                  >
                    {reload.isPending ? t("runtime.runtimeProviderCatalog.loading") : t("runtime.runtimeProviderCatalog.discardInputAndLoadLatestCluster")}
                  </Button>
                )}
              </div>
            )}
            {reload.isError && (
              <p
                role="alert"
                className="mt-3 break-words text-sm text-destructive"
              >
                {t("runtime.runtimeProviderCatalog.unableToLoad")}{formatTranslatedError(t, reload.error, "runtime.runtimeProviderCatalog.tryAgain")}
                {t("runtime.runtimeProviderCatalog.yourInputIsPreserved")}</p>
            )}
          </div>
          <footer className="flex shrink-0 items-center justify-between gap-3 border-t border-border p-4">
            <span className="text-xs text-muted-foreground">
              {saved ? t("workflow.detail.revisionValue1", { value1: String(saved.revision) }) : t("runtime.runtimeProviderCatalog.registerClusterAfterSaving")}
            </span>
            <div className="flex gap-2">
              {editing ? (
                <>
                  <Button
                    variant="outline"
                    disabled={busy}
                    onClick={cancelEditing}
                  >
                    {t("workflow.flowsPage.cancelEditing")}</Button>
                  <SaveButton
                    pending={save.isPending}
                    disabled={reload.isPending || !valid || !dirty}
                    onClick={() => {
                      reload.reset();
                      save.mutate();
                    }}
                  >
                    {t(saved ? "runtime.runtimeProviderCatalog.saveCluster" : "runtime.runtimeProviderCatalog.connectCluster")}
                  </SaveButton>
                </>
              ) : (
                <Button variant="outline" onClick={close}>
                  {t("environment.developmentEnvironmentUpgradeDialog.close")}</Button>
              )}
            </div>
          </footer>
        </DrawerContent>
      </Drawer>
      {guard.confirmation}
    </>
  );
}

function Field({
  label,
  children,
}: {
  label: string;
  children: React.ReactNode;
}) {
  return (
    <label className="grid min-w-0 gap-2 text-xs font-medium">
      <span>{label}</span>
      {children}
    </label>
  );
}
function Info({ label, value }: { label: string; value: string }) {
  const { t, locale } = useI18n();
  return (
    <div className="grid min-w-0 grid-cols-[6rem_minmax(0,1fr)] gap-3">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="break-all">{value || t("runtime.runtimeInstancesPage.notDeclared")}</dd>
    </div>
  );
}
export function ResourceWatermarks({
  cluster,
  compact = false,
}: {
  cluster: SandboxProviderInstance;
  compact?: boolean;
}) {
  const { t, locale } = useI18n();
  return (
    <div className={compact ? "grid min-w-0 grid-cols-2 gap-4" : "grid gap-5"}>
      {(
        [
          [
            "CPU",
            t("runtime.runtimeConfiguration.cores"),
            cluster.cpuBudgetMillis,
            cluster.allocatedCpuMillis,
            1000,
          ],
          [
            t("runtime.runtimeProviderCatalog.memory"),
            "GiB",
            cluster.memoryBudgetMiB,
            cluster.allocatedMemoryMiB,
            1024,
          ],
        ] as const
      ).map(([label, unit, budget, allocated, scale]) => {
        const total = budget && budget > 0 ? budget / scale : null;
        const amount =
          cluster.allocationStatus === "recorded" &&
          allocated !== undefined &&
          Number.isFinite(allocated) &&
          allocated >= 0
            ? allocated / scale
            : null;
        const ratio =
          total !== null && amount !== null ? (amount / total) * 100 : null;
        const value = `${amount === null ? "—" : resourceNumber(locale).format(amount)} / ${total === null ? "—" : resourceNumber(locale).format(total)} ${unit}`;
        const status =
          ratio === null
            ? t("observe.analytics.unknown")
            : ratio > 100
              ? t("runtime.runtimeProviderCatalog.overallocated")
              : ratio === 100
                ? t("runtime.runtimeProviderCatalog.exhausted")
                : ratio >= 80
                  ? t("runtime.runtimeProviderCatalog.high")
                  : t("runtime.runtimeProviderCatalog.normal");
        return (
          <div key={label} data-slot="resource-watermark" data-status={status} className="min-w-0">
            <div className="flex min-w-0 items-center justify-between gap-2 text-xs tabular-nums">
              <span className="min-w-0 truncate" title={`${label} ${value}`}>
                <span className="mr-1.5 text-muted-foreground">{label}</span>
                {value}
              </span>
              <span
                className={`shrink-0 whitespace-nowrap ${
                  ratio !== null && ratio >= 100
                    ? "text-destructive"
                    : ratio !== null && ratio >= 80
                      ? "text-warning"
                      : "text-muted-foreground"
                }`}
              >
                {ratio === null ? t("observe.analytics.unknown") : `${resourceNumber(locale).format(ratio)}%`}
              </span>
            </div>
            {ratio === null ? (
              <div className={`${compact ? "mt-1.5" : "mt-2"} h-1.5 bg-muted`} aria-hidden="true" />
            ) : (
              <div
                className={compact ? "mt-1.5" : "mt-2"}
                role="meter"
                aria-label={t("runtime.runtimeProviderCatalog.valueValueAllocationLevel", { value1: clusterName(cluster), value2: label })}
                aria-valuemin={0}
                aria-valuemax={100}
                aria-valuenow={Math.min(ratio, 100)}
                aria-valuetext={`${value}，${resourceNumber(locale).format(ratio)}%，${status}`}
              >
                <svg
                  viewBox="0 0 100 3"
                  preserveAspectRatio="none"
                  className="block h-1.5 w-full"
                  aria-hidden="true"
                >
                  <rect width="100" height="3" className="fill-muted" />
                  <rect
                    width={Math.min(ratio, 100)}
                    height="3"
                    className={
                      ratio >= 100
                        ? "fill-destructive"
                        : ratio >= 80
                          ? "fill-warning"
                          : "fill-foreground"
                    }
                  />
                </svg>
              </div>
            )}
            {!compact && (
              <p className="mt-2 text-xs text-muted-foreground">
                {total === null
                  ? t("runtime.runtimeProviderCatalog.totalNotConfiguredYet")
                  : amount === null
                    ? t("runtime.runtimeProviderCatalog.completeAllocationDataAndRemainingCapacityAre")
                    : t("runtime.runtimeProviderCatalog.valueValueRemaining", { value1: resourceNumber(locale).format(Math.max(0, total - amount)), value2: unit })}
              </p>
            )}
          </div>
        );
      })}
    </div>
  );
}
