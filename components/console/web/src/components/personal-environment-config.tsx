import { useI18n } from "./use-i18n";
import { translate, type Translator } from "../lib/i18n";
import { useId, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { getSandboxRuntimeOptions } from "../lib/http-api";
import type { SandboxRuntimeCatalog } from "../lib/types";
import { Button } from "./ui/button";
import { SaveButton } from "./ui/save-button";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { SelectControl } from "./ui/select";
import {
  PersonalEnvironmentTierSelector,
  applyPersonalEnvironmentTier,
  defaultPersonalDiskCapacityGiB,
  personalEnvironmentTierChoices,
  selectedPersonalEnvironmentDiskGiB,
} from "./personal-environment-tier-selector";

export { defaultPersonalDiskCapacityGiB };

/** 配置草稿对应创建开发机的用户输入；应用草稿不会创建开发机。 */
export type PersonalEnvironmentConfigValue = {
  name: string;
  imageTemplateId: string;
  size: string;
  tier?: "companion" | "workstation";
  idleTimeoutMinutes: number | null;
};

export function defaultPersonalEnvironmentConfig(t: Translator = (key, values) => translate("zh-CN", key, values)) { return {
  name: t("environment.personalEnvironmentConfig.myPersonalEnvironment"), imageTemplateId: "", size: "", idleTimeoutMinutes: 60,
}; }

function idleOptions(t: Translator = (key, values) => translate("zh-CN", key, values)) { return [
  { value: "15", label: t("environment.personalEnvironmentConfig.15Minutes") },
  { value: "30", label: t("environment.personalEnvironmentConfig.30Minutes") },
  { value: "60", label: t("environment.personalEnvironmentConfig.1HourDefault") },
  { value: "240", label: t("environment.personalEnvironmentConfig.4Hours") },
  { value: "720", label: t("environment.personalEnvironmentConfig.12Hours") },
  { value: "1440", label: t("environment.personalEnvironmentConfig.24Hours") },
  { value: "never", label: t("environment.personalEnvironmentConfig.neverStop") },
]; }

function normalizeName(name: string) {
  // 与服务端 strings.TrimSpace 的 Unicode White_Space 语义一致。
  return name.replace(/^\p{White_Space}+|\p{White_Space}+$/gu, "");
}

function nameError(name: string, t: Translator = (key, values) => translate("zh-CN", key, values)) {
  if (!name) return t("environment.personalEnvironmentConfig.enterAnEnvironmentName");
  if (Array.from(name).length > 63) return t("environment.personalEnvironmentConfig.environmentNamesCannotExceed63Characters");
  if (/[\p{Cc}\p{Cs}\u2028\u2029]/u.test(name)) return t("environment.personalEnvironmentConfig.environmentNamesCannotContainControlCharactersOr");
  return "";
}

/** 仅为空选择应用平台默认值；显式选择已失效时返回 null，调用方不可悄悄替换。 */
export function resolvePersonalEnvironmentConfig(value: PersonalEnvironmentConfigValue, catalog: SandboxRuntimeCatalog): PersonalEnvironmentConfigValue | null {
  const images = catalog.development.images;
  const sizes = catalog.development.sizes;
  if (value.imageTemplateId && !images.some((item) => item.id === value.imageTemplateId)) return null;
  if (value.size && !sizes.some((item) => item.id === value.size)) return null;
  const companionDefault = value.tier === "companion" ? sizes.find((item) => item.tier === "companion")?.id : undefined;
  const nextSizeId = value.size
    ? value.size
    : companionDefault
      ? companionDefault
      : sizes.some((item) => item.id === catalog.development.defaultSizeId) ? catalog.development.defaultSizeId : "";
  const selectedSize = sizes.find((item) => item.id === nextSizeId);
  const resolvedTier = selectedSize?.tier === "companion"
    ? "companion"
    : selectedSize?.tier === "workstation"
      ? "workstation"
      : value.tier === "companion"
        ? undefined
        : value.tier;
  return {
    ...value,
    imageTemplateId: value.imageTemplateId
      ? value.imageTemplateId
      : images.some((item) => item.id === catalog.development.defaultImageId) ? catalog.development.defaultImageId : "",
    size: nextSizeId,
    ...(resolvedTier !== undefined ? { tier: resolvedTier } : {}),
  };
}

/** 返回首个拒绝原因。 */
export function validatePersonalEnvironmentConfig(value: PersonalEnvironmentConfigValue, catalog: SandboxRuntimeCatalog | undefined, t: Translator = (key, values) => translate("zh-CN", key, values)): string | null {
  const invalidName = nameError(normalizeName(value.name), t);
  if (invalidName) return invalidName;
  if (!catalog) return t("environment.personalEnvironmentConfig.runtimeConfigurationHasNotLoadedYet");
  if (!catalog.development.images.some((item) => item.id === value.imageTemplateId)) return t("environment.personalEnvironmentConfig.selectAnAvailableOperatingSystem");
  if (!catalog.development.sizes.some((item) => item.id === value.size)) return t("environment.personalEnvironmentConfig.selectAnAvailableResourceSize");
  if (!idleOptions(t).some((option) => option.value === String(value.idleTimeoutMinutes ?? "never"))) return t("environment.personalEnvironmentConfig.selectAnIdlePolicy");
  return null;
}

function formatCPU(value: number) { return value % 1000 === 0 ? `${value / 1000} vCPU` : `${value}m CPU`; }
function formatMemory(value: number) { return value % 1024 === 0 ? `${value / 1024} GiB` : `${value} MiB`; }

/** 编辑独立草稿；onApply 仅提交已校验配置，创建及提交失败归调用方负责。 */
export function PersonalEnvironmentConfigDialog({ value, onApply, onClose, pending = false, error, title, applyLabel, description }: {
  value: PersonalEnvironmentConfigValue;
  onApply: (value: PersonalEnvironmentConfigValue) => void;
  onClose: () => void;
  pending?: boolean;
  error?: string;
  title?: string;
  applyLabel?: string;
  description?: string;
}) {
  const { t } = useI18n();
  description ??= t("environment.personalEnvironmentConfig.chooseAConfigurationForYourPersistentDevelopment");
  applyLabel ??= t("environment.personalEnvironmentConfig.applyConfiguration");
  title ??= t("environment.personalEnvironmentConfig.configurePersonalDevelopmentMachine");
  const templates = useQuery({ queryKey: ["sandbox-runtime-options"], queryFn: () => getSandboxRuntimeOptions() });
  const [draft, setDraft] = useState(value);
  const [nameTouched, setNameTouched] = useState(false);
  const nameFeedbackID = useId();
  const resolved = templates.data ? resolvePersonalEnvironmentConfig(draft, templates.data) : draft;
  const current = resolved;
  const { hasTierChoice } = personalEnvironmentTierChoices(templates.data);
  const selectedSizeTemplate = templates.data?.development.sizes.find((item) => item.id === current?.size);
  const selectedTier = selectedSizeTemplate?.tier === "companion" || (!selectedSizeTemplate && draft.tier === "companion") ? "companion" : "workstation";
  const diskGiB = selectedPersonalEnvironmentDiskGiB(current?.size, templates.data, draft.tier);
  const validationError = current ? validatePersonalEnvironmentConfig(current, templates.data, t) : t("environment.personalEnvironmentConfig.thePreviouslySelectedImageOrSizeIs");
  const visibleNameError = nameError(normalizeName(draft.name), t);
  const showNameError = Boolean(visibleNameError && (nameTouched || draft.name.length > 0));
  const apply = () => {
    if (pending || templates.isError || validationError || !current) return;
    onApply({ ...current, name: normalizeName(current.name) });
  };

  return <Dialog open title={title} eyebrow={t("workflow.interface.personalDevelopmentEnvironment")} className={hasTierChoice ? "w-full max-w-2xl" : undefined} onClose={onClose} busy={pending} closeDisabled={pending} footer={<><Button type="button" variant="ghost" disabled={pending} onClick={onClose}>{t("environment.environmentDetail.cancel")}</Button><SaveButton type="button" pending={pending} disabled={templates.isPending || templates.isError || Boolean(validationError)} onClick={apply}>{applyLabel}</SaveButton></>}>
    <p className="m-0 text-sm leading-relaxed text-muted-foreground">{description}</p>
    {hasTierChoice && (
      <div className="mt-4 grid gap-3 border-t border-border pt-4">
        <PersonalEnvironmentTierSelector
          value={selectedTier}
          disabled={pending}
          showGuide={false}
          onChange={(tier) => setDraft(applyPersonalEnvironmentTier(current ?? draft, tier, templates.data))}
        />
      </div>
    )}
    <div className="mt-4 grid grid-cols-2 gap-3 border-y border-border py-3 text-sm"><div><span className="block text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.storage")}</span><strong className="mt-1 block font-semibold">{diskGiB !== undefined ? t("environment.developmentEnvironmentsPage.valueGibPersistentVolume", { value1: diskGiB }) : t("environment.developmentEnvironmentsPage.persistentVolume")}</strong></div><div><span className="block text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.storagePolicy")}</span><strong className="mt-1 block font-semibold">{t("environment.personalEnvironmentConfig.keepDataAfterStopping")}</strong></div></div>
    <label className="mt-4 grid gap-2"><span className="text-sm font-semibold">{t("environment.personalEnvironmentConfig.environmentName")}</span><Input aria-label={t("environment.personalEnvironmentConfig.environmentName")} aria-invalid={showNameError} aria-describedby={nameFeedbackID} value={draft.name} placeholder={t("environment.personalEnvironmentConfig.forExampleMyClouddev")} disabled={pending} onChange={(event) => setDraft({ ...draft, name: event.target.value })} onBlur={() => setNameTouched(true)} /><span id={nameFeedbackID} role={showNameError ? "alert" : undefined} className={showNameError ? "text-xs leading-relaxed text-destructive" : "text-xs leading-relaxed text-muted-foreground"}>{showNameError ? visibleNameError : t("environment.personalEnvironmentConfig.chineseAndSpacesAreSupportedUse1")}</span></label>
    <label className="mt-4 grid gap-2"><span className="text-sm font-semibold">{t("environment.personalEnvironmentConfig.operatingSystem")}</span><SelectControl ariaLabel={t("environment.personalEnvironmentConfig.operatingSystem")} value={resolved?.imageTemplateId ?? ""} placeholder={t("environment.personalEnvironmentConfig.selectOperatingSystem")} disabled={pending || !templates.data} options={(templates.data?.development.images ?? []).map((item) => ({ value: item.id, label: `${item.name} · ${item.operatingSystem}` }))} onChange={(imageTemplateId) => setDraft({ ...draft, imageTemplateId })} /></label>
    <label className="mt-4 grid gap-2"><span className="text-sm font-semibold">{t("environment.personalEnvironmentConfig.resourceSize")}</span><SelectControl ariaLabel={t("environment.personalEnvironmentConfig.resourceSize")} value={resolved?.size ?? ""} placeholder={t("environment.personalEnvironmentConfig.selectResourceSize")} disabled={pending || !templates.data} options={(templates.data?.development.sizes ?? []).map((item) => ({ value: item.id, label: `${item.name} · ${formatCPU(item.cpuLimitMillis)} / ${formatMemory(item.memoryLimitMiB)}${item.tier === "companion" ? t("skybot.localConnector.sizeOptionCompanionTag") : ""}` }))} onChange={(size) => {
      const picked = templates.data?.development.sizes.find((item) => item.id === size);
      const nextIdle = picked?.tier === "companion" && draft.idleTimeoutMinutes === 60
        ? 30
        : picked?.tier !== "companion" && draft.idleTimeoutMinutes === 30
          ? 60
          : draft.idleTimeoutMinutes;
      setDraft({ ...draft, size, tier: picked?.tier, idleTimeoutMinutes: nextIdle });
    }} /></label>
    {templates.isPending ? <p role="status" className="mt-2 text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.loadingRuntimeConfiguration")}</p> : templates.isError ? <div role="alert" className="mt-2 text-sm text-destructive">{t("environment.personalEnvironmentConfig.unableToLoadRuntimeConfiguration")}<Button type="button" variant="ghost" size="sm" onClick={() => void templates.refetch()}>{t("environment.personalEnvironmentConfig.retryRuntimeConfiguration")}</Button></div> : (!templates.data?.development.images.length || !templates.data?.development.sizes.length) ? <p role="status" className="mt-2 text-xs text-muted-foreground">{t("environment.personalEnvironmentConfig.thePlatformHasNoAvailableDefaultImage")}</p> : !resolved ? <p role="alert" className="mt-2 text-xs text-destructive">{t("environment.personalEnvironmentConfig.thePreviouslySelectedImageOrSizeIs")}</p> : null}
    <label className="mt-4 grid gap-2"><span className="text-sm font-semibold">{t("environment.personalEnvironmentConfig.automaticIdleShutdown")}</span><SelectControl ariaLabel={t("environment.personalEnvironmentConfig.automaticIdleShutdown")} value={draft.idleTimeoutMinutes === null ? "never" : String(draft.idleTimeoutMinutes)} placeholder={t("environment.personalEnvironmentConfig.selectIdlePolicy")} disabled={pending} options={idleOptions(t)} onChange={(idle) => setDraft({ ...draft, idleTimeoutMinutes: idle === "never" ? null : Number(idle) })} /></label>
    {error && <p role="alert" className="mt-4 mb-0 text-sm text-destructive">{error}</p>}
  </Dialog>;
}
