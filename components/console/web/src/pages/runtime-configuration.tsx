import { useSearchParams } from "react-router-dom";
import { Plus, Trash2 } from "lucide-react";
import { PageFormField, PageFormGrid, PageSection } from "../components/product/page";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { RadioGroup, RadioGroupItem } from "../components/ui/radio-group";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { useI18n } from "../components/use-i18n";
import { createRequestId } from "../lib/request-id";
import type { SandboxResourceTemplate, SandboxRuntimeCatalog } from "../lib/types";
import { resourceNumber, runtimeKindLabel, validDevelopmentComputeSize, type RuntimeKind } from "./runtime-environment-model";
import { RuntimeImageDefaults } from "./runtime-image-defaults";
import { defaultDiskId, runtimeDisks, type RuntimeDisk, type RuntimeSettingsCatalog } from "./runtime-settings-model";

type Props = { kind: RuntimeKind; value: SandboxRuntimeCatalog; editing: boolean; pending: boolean; onChange: (catalog: SandboxRuntimeCatalog) => void; onImages?: () => void };

export function RuntimeConfiguration(props: Props) {
  const { t } = useI18n();
  const [params, setParams] = useSearchParams();
  const tab = params.get("runtimeProfileTab") === "disk" ? "disk" : "compute";
  const setTab = (value: string) => {
    const next = new URLSearchParams(params);
    next.set("runtimeProfileTab", value);
    setParams(next, { replace: true });
  };
  return <div data-slot="runtime-configuration" className="@container grid min-w-0 gap-6">
    <fieldset disabled={props.pending} className="grid min-w-0 gap-6">
      <RuntimeImageDefaults {...props} />
      {props.kind === "development" ? <PageSection title={t("settings.runtime.resources")}>
        <Tabs value={tab} onValueChange={setTab}>
          <TabsList variant="underline" aria-label={t("settings.runtime.resources")}>
            <TabsTrigger variant="underline" value="compute">{t("settings.runtime.compute")}</TabsTrigger>
            <TabsTrigger variant="underline" value="disk">{t("settings.runtime.disk")}</TabsTrigger>
          </TabsList>
          <TabsContent value="compute" className="pt-4"><ComputeProfiles {...props} /></TabsContent>
          <TabsContent value="disk" className="pt-4"><DiskProfiles {...props} /></TabsContent>
        </Tabs>
      </PageSection> : <FixedResources {...props} />}
      <Lifecycle {...props} />
    </fieldset>
  </div>;
}

function ComputeProfiles({ value, editing, onChange }: Props) {
  const { t } = useI18n();
  const bot = value.development;
  const setSizes = (sizes: SandboxResourceTemplate[]) => onChange({ ...value, development: { ...bot, sizes } });
  const add = () => {
    const id = `size-${createRequestId()}`;
    setSizes([...bot.sizes, { id, name: "", cpuRequestMillis: 2000, memoryRequestMiB: 4096, cpuLimitMillis: 2000, memoryLimitMiB: 4096 }]);
    requestAnimationFrame(() => document.getElementById(`${id}-name`)?.focus());
  };
  return <div className="grid min-w-0 gap-3">
    <p className="text-xs leading-5 text-muted-foreground">{t("settings.runtime.computeHint")}</p>
    <RadioGroup aria-label={t("settings.runtime.defaultCompute")} value={bot.defaultSizeId} onValueChange={defaultSizeId => onChange({ ...value, development: { ...bot, defaultSizeId } })} className="gap-0">
      {bot.sizes.map((resource, index) => <ComputeProfile key={resource.id} resource={resource} index={index} editing={editing}
        isDefault={resource.id === bot.defaultSizeId} duplicate={bot.sizes.some(other => other.id !== resource.id && other.name.trim() === resource.name.trim())}
        onChange={next => setSizes(bot.sizes.map(item => item.id === resource.id ? next : item))}
        onRemove={() => setSizes(bot.sizes.filter(item => item.id !== resource.id))} />)}
    </RadioGroup>
    {editing && <Button variant="outline" size="sm" className="justify-self-start" onClick={add}><Plus size={13} />{t("settings.runtime.addCompute")}</Button>}
    <p className="text-xs leading-5 text-muted-foreground">{t("settings.runtime.defaultRemoval")}</p>
  </div>;
}

function ComputeProfile({ resource, index, editing, isDefault, duplicate, onChange, onRemove }: {
  resource: SandboxResourceTemplate; index: number; editing: boolean; isDefault: boolean; duplicate: boolean;
  onChange: (value: SandboxResourceTemplate) => void; onRemove: () => void;
}) {
  const { t } = useI18n();
  const invalid = !validDevelopmentComputeSize(resource) || duplicate;
  return <div className="min-w-0 border-t border-border py-4 first:border-t-0 first:pt-0">
    <div className="mb-2 flex max-w-2xl items-center justify-between gap-3">
      <label className="flex items-center gap-2 text-xs"><RadioGroupItem disabled={!editing} value={resource.id} aria-label={t("settings.runtime.defaultProfileFor", { name: resource.name || index + 1 })} />{t(isDefault ? "settings.runtime.defaultCompute" : "runtime.runtimeClusterMembers.setAsDefault")}{resource.tier === "companion" && <span className="rounded-full bg-muted px-2 py-0.5 text-2xs text-muted-foreground">{t("skybot.localConnector.tierCompanionBadge")}</span>}</label>
      {editing && <Button variant="ghost" size="icon" disabled={isDefault} aria-label={t("settings.runtime.deleteProfile", { name: resource.name || index + 1 })} onClick={onRemove}><Trash2 size={14} /></Button>}
    </div>
    <PageFormGrid columns={3} className="max-w-2xl">
      <PageFormField label={t("settings.runtime.profileName")} htmlFor={`${resource.id}-name`}>
        {editing ? <Input id={`${resource.id}-name`} aria-label={t("runtime.runtimeConfiguration.resourceSizeValueName", { value1: index + 1 })} value={resource.name} maxLength={60} onChange={event => onChange({ ...resource, name: event.target.value })} /> : <span className="text-sm">{resource.name}</span>}
      </PageFormField>
      <LimitField resource={resource} editing={editing} name={resource.name || String(index + 1)} metric="cpu" onChange={onChange} />
      <LimitField resource={resource} editing={editing} name={resource.name || String(index + 1)} metric="memory" onChange={onChange} />
    </PageFormGrid>
    {editing && invalid && <p role="alert" className="mt-2 text-xs text-destructive">{t("settings.runtime.computeError")}</p>}
  </div>;
}

function LimitField({ resource, editing, name, metric, onChange }: { resource: SandboxResourceTemplate; editing: boolean; name: string; metric: "cpu" | "memory"; onChange: (value: SandboxResourceTemplate) => void }) {
  const { t, locale } = useI18n();
  const cpu = metric === "cpu";
  const key = cpu ? "cpuLimitMillis" : "memoryLimitMiB";
  const scale = cpu ? 1000 : 1024;
  const label = t(cpu ? "runtime.runtimeConfiguration.cpuLimitCores" : "runtime.runtimeConfiguration.memoryLimitGib");
  return <PageFormField label={label} htmlFor={`${resource.id}-${metric}`}>
    {editing ? <Input id={`${resource.id}-${metric}`} aria-label={t(cpu ? "runtime.runtimeConfiguration.valueCpuLimitCores" : "runtime.runtimeConfiguration.valueMemoryLimitGib", { value1: name })}
      type="number" min={resource.tier === "companion" ? (cpu ? Math.max(0.15, resource.cpuRequestMillis / 1000) : Math.max(0.5, resource.memoryRequestMiB / 1024)) : (cpu ? 2 : 4)} max={cpu ? 32 : 128} step={cpu ? 0.001 : 0.125}
      value={Number.isNaN(resource[key]) ? "" : resource[key] / scale}
      onChange={event => onChange({ ...resource, [key]: event.target.value === "" ? Number.NaN : Math.round(Number(event.target.value) * scale) })} />
      : <span className="text-sm">{resourceNumber(locale).format(resource[key] / scale)}</span>}
  </PageFormField>;
}

function DiskProfiles({ value, editing, onChange }: Props) {
  const { t } = useI18n();
  const disks = runtimeDisks(value);
  const defaultId = defaultDiskId(value);
  const update = (next: RuntimeDisk[], selected = defaultId) => onChange({ ...value, development: { ...value.development, disks: next, defaultDiskId: selected } } as RuntimeSettingsCatalog);
  const add = () => {
    const id = `disk-${createRequestId()}`;
    update([...disks, { id, name: "", capacityGiB: 50 }]);
    requestAnimationFrame(() => document.getElementById(`${id}-name`)?.focus());
  };
  return <div className="grid min-w-0 gap-3">
    <p className="text-xs leading-5 text-muted-foreground">{t("settings.runtime.diskHint")}</p>
    <RadioGroup aria-label={t("settings.runtime.defaultDisk")} value={defaultId} onValueChange={id => update(disks, id)} className="gap-0">
      {disks.map((disk, index) => <DiskProfile key={disk.id} disk={disk} index={index} editing={editing} isDefault={disk.id === defaultId}
        duplicate={disks.some(other => other.id !== disk.id && other.name.trim() === disk.name.trim())}
        onChange={next => update(disks.map(item => item.id === disk.id ? next : item))} onRemove={() => update(disks.filter(item => item.id !== disk.id))} />)}
    </RadioGroup>
    {editing && <Button variant="outline" size="sm" className="justify-self-start" onClick={add}><Plus size={13} />{t("settings.runtime.addDisk")}</Button>}
  </div>;
}

function DiskProfile({ disk, index, editing, isDefault, duplicate, onChange, onRemove }: { disk: RuntimeDisk; index: number; editing: boolean; isDefault: boolean; duplicate: boolean; onChange: (value: RuntimeDisk) => void; onRemove: () => void }) {
  const { t } = useI18n();
  const invalid = !disk.name.trim() || duplicate || !Number.isSafeInteger(disk.capacityGiB) || disk.capacityGiB < 1 || disk.capacityGiB > 65536;
  return <div className="min-w-0 border-t border-border py-4 first:border-t-0 first:pt-0">
    <div className="mb-2 flex max-w-lg items-center justify-between gap-3">
      <label className="flex items-center gap-2 text-xs"><RadioGroupItem disabled={!editing} value={disk.id} aria-label={t("settings.runtime.defaultDiskFor", { name: disk.name || index + 1 })} />{t(isDefault ? "settings.runtime.defaultDisk" : "runtime.runtimeClusterMembers.setAsDefault")}</label>
      {editing && <Button variant="ghost" size="icon" disabled={isDefault} aria-label={t("settings.runtime.deleteDisk", { name: disk.name || index + 1 })} onClick={onRemove}><Trash2 size={14} /></Button>}
    </div>
    <PageFormGrid columns={2} className="max-w-lg">
      <PageFormField label={t("settings.runtime.diskName")} htmlFor={`${disk.id}-name`}>
        {editing ? <Input id={`${disk.id}-name`} value={disk.name} maxLength={60} onChange={event => onChange({ ...disk, name: event.target.value })} /> : <span className="text-sm">{disk.name}</span>}
      </PageFormField>
      <PageFormField label={t("settings.runtime.diskCapacity")} htmlFor={`${disk.id}-capacity`}>
        {editing ? <Input id={`${disk.id}-capacity`} type="number" min={1} max={65536} step={1} value={Number.isNaN(disk.capacityGiB) ? "" : disk.capacityGiB} onChange={event => onChange({ ...disk, capacityGiB: event.target.value === "" ? Number.NaN : Number(event.target.value) })} /> : <span className="text-sm">{disk.capacityGiB} GiB</span>}
      </PageFormField>
    </PageFormGrid>
    {editing && invalid && <p role="alert" className="mt-2 text-xs text-destructive">{t("settings.runtime.diskError")}</p>}
  </div>;
}

function FixedResources({ kind, value, editing, onChange }: Props) {
  const { t } = useI18n();
  if (kind === "development") return null;
  const fixed = value[kind];
  if (!fixed) return null;
  return <PageSection title={t("runtime.runtimeConfiguration.computeResources")}>
    <PageFormGrid columns={2} className="max-w-lg">
      <LimitField resource={fixed.resources} editing={editing} name={runtimeKindLabel(kind, t)} metric="cpu" onChange={resources => onChange({ ...value, [kind]: { ...fixed, resources: { ...resources, cpuRequestMillis: 2000, memoryRequestMiB: 4096 } } })} />
      <LimitField resource={fixed.resources} editing={editing} name={runtimeKindLabel(kind, t)} metric="memory" onChange={resources => onChange({ ...value, [kind]: { ...fixed, resources: { ...resources, cpuRequestMillis: 2000, memoryRequestMiB: 4096 } } })} />
    </PageFormGrid>
  </PageSection>;
}

function Lifecycle({ kind, value, editing, onChange }: Props) {
  const { t, locale } = useI18n();
  if (kind === "development") return <PageSection title={t("runtime.runtimeConfiguration.storageAndLifecycle")}>
    <dl className="grid max-w-3xl grid-cols-3 gap-5 text-sm">
      <div><dt className="mb-2 text-xs text-muted-foreground">{t("settings.runtime.persistence")}</dt><dd>{t("settings.runtime.persistent")}</dd></div>
      <div><dt className="mb-2 text-xs text-muted-foreground">{t("runtime.runtimeConfiguration.instanceOwnership")}</dt><dd>{t("runtime.runtimeConfiguration.onePersonalEnvironmentPerUser")}</dd></div>
      <div><dt className="mb-2 text-xs text-muted-foreground">{t("runtime.runtimeConfiguration.afterStopping")}</dt><dd>{t("runtime.runtimeConfiguration.dataPreservedRecoverable")}</dd></div>
    </dl>
  </PageSection>;
  const fixed = value[kind];
  if (!fixed) return null;
  return <PageSection title={t("runtime.runtimeConfiguration.lifecycle")}>
    <PageFormField className="max-w-xs" label={t("runtime.runtimeConfiguration.terminalRetentionHours")} htmlFor={`${kind}-retention`} hint={t("runtime.runtimeConfiguration.retentionIs1720HoursAndApplies")}>
      {editing ? <Input id={`${kind}-retention`} aria-label={t("runtime.runtimeConfiguration.valueTerminalRetentionHours", { value1: runtimeKindLabel(kind, t) })} type="number" min={1} max={720} step={1} value={Number.isNaN(fixed.maxRetentionSeconds) ? "" : fixed.maxRetentionSeconds / 3600} onChange={event => onChange({ ...value, [kind]: { ...fixed, maxRetentionSeconds: event.target.value === "" ? Number.NaN : Math.round(Number(event.target.value) * 3600) } })} />
        : <span className="text-sm">{t("cowork.agentCoworkDashboardPage.valueHours", { value1: resourceNumber(locale).format(fixed.maxRetentionSeconds / 3600), count: fixed.maxRetentionSeconds / 3600 })}</span>}
    </PageFormField>
  </PageSection>;
}
