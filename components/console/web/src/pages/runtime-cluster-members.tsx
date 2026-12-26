import { useI18n } from "../components/use-i18n";
import { useState } from "react";
import { ArrowUpRight, Check, Plus, Search, Trash2, X } from "lucide-react";
import { Button } from "../components/ui/button";
import { Badge } from "../components/ui/badge";
import { Checkbox } from "../components/ui/checkbox";
import {
  Drawer,
  DrawerClose,
  DrawerContent,
  DrawerDescription,
  DrawerTitle,
} from "../components/ui/drawer";
import { Input } from "../components/ui/input";
import {
  Table,
  TableActionButton,
  TableActions,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../components/ui/table";
import type {
  SandboxProviderInstance,
  SandboxRuntimeCatalog,
} from "../lib/types";
import {
  allocationLabels,
  binding,
  bindingReason,
  capabilityReason,
  clusterName,
  connectionLabel,
  runtimeKindLabel,
  setBinding,
  type RuntimeKind,
} from "./runtime-environment-model";

export function RuntimeClusterMembers({
  kind,
  catalog,
  clusters,
  editing,
  pending,
  onBeginEdit,
  onChange,
  onCluster,
}: {
  kind: RuntimeKind;
  catalog: SandboxRuntimeCatalog;
  clusters: SandboxProviderInstance[];
  editing: boolean;
  pending: boolean;
  onBeginEdit: () => void;
  onChange: (value: SandboxRuntimeCatalog) => void;
  onCluster: (cluster: SandboxProviderInstance) => void;
}) {
  const { t } = useI18n();
  const [picker, setPicker] = useState(false);
  const { clusterIds, clusterId } = binding(catalog, kind);
  const label = runtimeKindLabel(kind, t);
  const update = (ids: string[], id: string) =>
    onChange(setBinding(catalog, kind, { clusterIds: ids, clusterId: id }));
  return (
    <section className="min-w-0" aria-label={t("runtime.runtimeClusterMembers.valueClusterScope", { value1: label })}>
      <header className="mb-3 flex items-center justify-between gap-3">
        <h2 className="text-sm font-semibold">
          {t("runtime.runtimeClusterMembers.availableClusters")}{" "}
          <span className="ml-1 text-xs font-normal text-muted-foreground">
            {clusterIds.length}
          </span>
        </h2>
      </header>
      <div className="[&>[data-slot=table-container]]:max-h-80 [&>[data-slot=table-container]]:overflow-auto">
        <Table
          tabIndex={0}
          aria-label={t("runtime.runtimeClusterMembers.availableValueClusters", { value1: label })}
          className="min-w-168 border-y border-border text-xs"
        >
          <TableHeader className="sticky top-0 z-10 bg-surface-subtle">
            <TableRow>
              <TableHead>{t("runtime.runtimeClusterMembers.cluster")}</TableHead>
              <TableHead>{t("environment.environmentDetail.platform")}</TableHead>
              <TableHead>{t("workflow.worknodeInspector.status")}</TableHead>
              <TableHead>{t("runtime.runtimeClusterMembers.default")}</TableHead>
              {editing && <TableHead className="w-24 text-right">{t("cowork.agentCoworkPage.actions")}</TableHead>}
            </TableRow>
          </TableHeader>
          <TableBody>
            {clusterIds.map((id) => {
              const cluster = clusters.find((item) => item.id === id);
              const name = cluster ? clusterName(cluster) : id;
              const reason = bindingReason(cluster, kind, t);
              return (
                <TableRow key={id}>
                  <TableCell className="py-3">
                    {cluster ? (
                      <Button
                        variant="link"
                        className="max-w-72 whitespace-normal text-left"
                        onClick={() => onCluster(cluster)}
                      >
                        {name}
                        <ArrowUpRight size={12} />
                      </Button>
                    ) : (
                      <span>{name}</span>
                    )}
                    <code
                      className="mt-1 block max-w-72 truncate text-xs text-muted-foreground"
                      title={id}
                    >
                      {id}
                    </code>
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {cluster?.platforms.join(", ") || t("observe.analytics.unknown")}
                  </TableCell>
                  <TableCell>
                    <span>
                      {cluster ? connectionLabel(cluster, t) : t("runtime.runtimeClusterMembers.catalogEntryMissing")}
                    </span>
                    <p className="mt-1 text-xs text-muted-foreground">
                      {reason ??
                        (cluster
                          ? allocationLabels(t)[cluster.state]
                          : t("runtime.runtimeClusterMembers.notAllocatable"))}
                    </p>
                  </TableCell>
                  <TableCell>
                    {id === clusterId ? (
                      <Badge>
                        <Check size={12} />
                        {t("runtime.runtimeClusterMembers.default")}</Badge>
                    ) : editing ? (
                      <TableActionButton
                        disabled={pending || Boolean(reason)}
                        aria-label={t("runtime.runtimeClusterMembers.setValueAsDefault", { value1: name })}
                        onClick={() => update(clusterIds, id)}
                      >
                        <Check aria-hidden="true" />
                        {t("runtime.runtimeClusterMembers.setAsDefault")}
                      </TableActionButton>
                    ) : (
                      "—"
                    )}
                  </TableCell>
                    <Button
          variant="outline"
          className="mt-3"
          size="sm"
          disabled={pending}
          onClick={() => {
            if (!editing) onBeginEdit();
            setPicker(true);
          }}
        >
          <Plus size={14} />
          {t("runtime.runtimeClusterMembers.addCluster")}</Button>
      {editing && (
                    <TableCell className="text-right">
                      <TableActions>
                        <TableActionButton
                          variant="destructive-ghost"
                          disabled={pending || id === clusterId}
                          title={
                            id === clusterId ? t("runtime.runtimeClusterMembers.setAnotherDefaultClusterFirst") : undefined
                          }
                          aria-label={t("runtime.runtimeClusterMembers.removeValueFromValue", { value1: label, value2: name })}
                          onClick={() =>
                            update(
                              clusterIds.filter((item) => item !== id),
                              clusterId,
                            )
                          }
                        >
                          <Trash2 aria-hidden="true" />
                          {t("runtime.runtimeClusterMembers.remove")}
                        </TableActionButton>
                      </TableActions>
                    </TableCell>
                  )}
                </TableRow>
              );
            })}
            {!clusterIds.length && (
              <TableRow>
                <TableCell
                  colSpan={editing ? 5 : 4}
                  className="py-8 text-center text-muted-foreground"
                >
                  {t("runtime.runtimeClusterMembers.noClustersAddedYetSelectFromThe")}</TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </div>
      {editing && (
        <p className="mt-3 text-xs text-muted-foreground">
          {t("runtime.runtimeClusterMembers.additionsAndRemovalsTakeEffectWhenSaving")}</p>
      )}
      <ExistingClusterPicker
        key={`${kind}:${picker}`}
        open={picker}
        kind={kind}
        clusters={clusters}
        memberIds={clusterIds}
        onClose={() => setPicker(false)}
        onAdd={(ids) => {
          update([...new Set([...clusterIds, ...ids])], clusterId);
          setPicker(false);
        }}
      />
    </section>
  );
}

function ExistingClusterPicker({
  open,
  kind,
  clusters,
  memberIds,
  onClose,
  onAdd,
}: {
  open: boolean;
  kind: RuntimeKind;
  clusters: SandboxProviderInstance[];
  memberIds: string[];
  onClose: () => void;
  onAdd: (ids: string[]) => void;
}) {
  const { t } = useI18n();
  const [search, setSearch] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const candidates = clusters.filter(
    (cluster) =>
      !memberIds.includes(cluster.id) && !capabilityReason(cluster, kind, t),
  );
  const visible = candidates.filter((cluster) =>
    `${clusterName(cluster)} ${cluster.id}`
      .toLowerCase()
      .includes(search.trim().toLowerCase()),
  );
  const additions = selected.filter((id) =>
    candidates.some(
      (cluster) => cluster.id === id && !bindingReason(cluster, kind, t),
    ),
  );
  const label = runtimeKindLabel(kind, t);
  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose();
      }}
    >
      <DrawerContent className="flex w-[min(44rem,calc(100vw-3rem))] flex-col">
        <header className="flex shrink-0 items-start justify-between gap-4 border-b border-border p-6">
          <div>
            <DrawerTitle className="text-base font-semibold">
              {t("task.createTaskPage.add")}{label}{t("runtime.runtimeClusterMembers.cluster")}</DrawerTitle>
            <DrawerDescription className="mt-2 text-xs leading-5 text-muted-foreground">
              {t("runtime.runtimeClusterMembers.selectAnExistingClusterSupporting")}{label}{t("runtime.runtimeClusterMembers.theCurrentDefaultIsPreservedAfterAdding")}</DrawerDescription>
          </div>
          <DrawerClose asChild>
            <Button variant="ghost" size="icon" aria-label={t("runtime.runtimeClusterMembers.closeClusterSelector")}>
              <X size={17} />
            </Button>
          </DrawerClose>
        </header>
        <div className="min-h-0 flex-1 overflow-y-auto p-6">
          <div className="relative mb-4">
            <Search
              size={15}
              className="pointer-events-none absolute top-3 left-3 text-muted-foreground"
            />
            <Input
              className="pl-9"
              aria-label={t("runtime.runtimeClusterMembers.searchValueClustersToAdd", { value1: label })}
              placeholder={t("runtime.runtimeClusterMembers.searchClusterNameOrId")}
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </div>
          <p className="mb-3 text-xs text-muted-foreground">
            {candidates.length} {t("runtime.runtimeClusterMembers.candidateClustersAdded")}{" "}{memberIds.length} {t("observe.traceExplorer.items")}</p>
          <Table
            tabIndex={0}
            aria-label={t("runtime.runtimeClusterMembers.valueClusterCandidates", { value1: label })}
            className="text-xs"
          >
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">{t("runtime.runtimeClusterMembers.select")}</TableHead>
                <TableHead>{t("runtime.runtimeClusterMembers.cluster")}</TableHead>
                <TableHead>{t("workflow.worknodeInspector.status")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {visible.map((cluster) => {
                const reason = bindingReason(cluster, kind, t);
                return (
                  <TableRow
                    key={cluster.id}
                    data-state={
                      selected.includes(cluster.id) ? "selected" : undefined
                    }
                  >
                    <TableCell>
                      <Checkbox
                        aria-label={t("runtime.runtimeClusterMembers.selectValue", { value1: clusterName(cluster) })}
                        disabled={Boolean(reason)}
                        checked={selected.includes(cluster.id)}
                        onCheckedChange={(checked) =>
                          setSelected((ids) =>
                            checked === true
                              ? [...new Set([...ids, cluster.id])]
                              : ids.filter((id) => id !== cluster.id),
                          )
                        }
                      />
                    </TableCell>
                    <TableCell className="py-4">
                      <strong>{clusterName(cluster)}</strong>
                      <code className="mt-1 block break-all text-xs text-muted-foreground">
                        {cluster.id}
                      </code>
                    </TableCell>
                    <TableCell>
                      {connectionLabel(cluster, t)}
                      <p className="mt-1 text-xs text-muted-foreground">
                        {reason ?? allocationLabels(t)[cluster.state]}
                      </p>
                    </TableCell>
                  </TableRow>
                );
              })}
              {!visible.length && (
                <TableRow>
                  <TableCell
                    colSpan={3}
                    className="whitespace-normal py-10 text-center text-muted-foreground"
                  >
                    {search
                      ? t("runtime.runtimeClusterMembers.noMatchingClusters")
                      : t("runtime.runtimeClusterMembers.noSupportedClustersRemainAvailableToAdd")}
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </Table>
          <p className="mt-4 text-xs leading-5 text-muted-foreground">
            {t("runtime.runtimeClusterMembers.registeredClustersCanBeAddedToConfiguration")}</p>
        </div>
        <footer className="flex shrink-0 items-center justify-between gap-3 border-t border-border p-4">
          <span role="status" className="text-xs text-muted-foreground">
            {t("runtime.runtimeClusterMembers.selected")}{" "}{additions.length} {t("runtime.runtimeClusterMembers.clusters")}</span>
          <div className="flex gap-2">
            <Button variant="outline" onClick={onClose}>
              {t("runtime.runtimeClusterMembers.cancelAdding")}</Button>
            <Button
              disabled={!additions.length}
              onClick={() => onAdd(additions)}
            >
              {t("runtime.runtimeClusterMembers.addSelectedClusters")}</Button>
          </div>
        </footer>
      </DrawerContent>
    </Drawer>
  );
}
