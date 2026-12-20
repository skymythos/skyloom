import { Checkbox } from "../components/ui/checkbox";
import { Input } from "../components/ui/input";
import { SelectControl } from "../components/ui/select";
import { useI18n } from "../components/use-i18n";
import type { SandboxE2BClusterConfig } from "../lib/types";

export type E2BClusterDraft = {
  sandboxDomain: string;
  dataProxyAddr: string;
  dataScheme: "" | "http" | "https";
  defaultTemplate: string;
  isolationRuntime: string;
  supportsPauseResume: boolean;
  supportsTemplateBuildV2: boolean;
  supportsEgressHeaderInjection: boolean;
};

export function e2bDraftFrom(cfg?: SandboxE2BClusterConfig): E2BClusterDraft {
  return {
    sandboxDomain: cfg?.sandboxDomain ?? "",
    dataProxyAddr: cfg?.dataProxyAddr ?? "",
    dataScheme: cfg?.dataScheme === "http" || cfg?.dataScheme === "https" ? cfg.dataScheme : "",
    defaultTemplate: cfg?.defaultTemplate ?? "",
    isolationRuntime: cfg?.isolationRuntime ?? "",
    supportsPauseResume: Boolean(cfg?.supportsPauseResume),
    supportsTemplateBuildV2: Boolean(cfg?.supportsTemplateBuildV2),
    supportsEgressHeaderInjection: Boolean(cfg?.supportsEgressHeaderInjection),
  };
}

export function toE2BClusterConfig(draft: E2BClusterDraft): SandboxE2BClusterConfig | undefined {
  const next: SandboxE2BClusterConfig = {
    sandboxDomain: draft.sandboxDomain.trim() || undefined,
    dataProxyAddr: draft.dataProxyAddr.trim() || undefined,
    dataScheme: draft.dataScheme || undefined,
    defaultTemplate: draft.defaultTemplate.trim() || undefined,
    isolationRuntime: draft.isolationRuntime.trim() || undefined,
    supportsPauseResume: draft.supportsPauseResume || undefined,
    supportsTemplateBuildV2: draft.supportsTemplateBuildV2 || undefined,
    supportsEgressHeaderInjection: draft.supportsEgressHeaderInjection || undefined,
  };
  return Object.values(next).some((value) => value !== undefined) ? next : undefined;
}

function validHTTPURL(trimmed: string): boolean {
  try {
    const parsed = new URL(trimmed);
    return (
      (parsed.protocol === "http:" || parsed.protocol === "https:") &&
      Boolean(parsed.host) &&
      !parsed.username &&
      !parsed.password &&
      !parsed.search &&
      !parsed.hash
    );
  } catch {
    return false;
  }
}

export function validClusterEndpoint(providerId: string, endpoint: string): boolean {
  const trimmed = endpoint.trim();
  if (trimmed.startsWith("builtin://")) {
    return trimmed.length > "builtin://".length && !/\s/.test(trimmed);
  }
  if (providerId === "e2b") {
    return validHTTPURL(trimmed);
  }
  return /^unix:\/\/\/[^\s]+$/.test(trimmed) || validHTTPURL(trimmed);
}

function validE2BAddr(value: string, maxLen: number): boolean {
  const v = value.trim();
  return v === "" || (v.length <= maxLen && !/\s/.test(v) && !v.includes("://") && !v.includes("/"));
}

function validE2BToken(value: string, maxLen: number): boolean {
  const v = value.trim();
  return v === "" || (v.length <= maxLen && !/\s/.test(v));
}

export function validE2BDraft(draft: E2BClusterDraft): boolean {
  return (
    validE2BAddr(draft.sandboxDomain, 253) &&
    validE2BAddr(draft.dataProxyAddr, 253) &&
    validE2BToken(draft.defaultTemplate, 128) &&
    validE2BToken(draft.isolationRuntime, 64)
  );
}

export function E2BClusterEditFields({
  draft,
  disabled,
  onChange,
}: {
  draft: E2BClusterDraft;
  disabled: boolean;
  onChange: (next: Partial<E2BClusterDraft>) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="grid gap-4 border-t border-border pt-4">
      <p className="text-xs leading-5 text-muted-foreground">
        {t("runtime.runtimeProviderCatalog.e2bAdvancedNote")}
      </p>
      <div className="grid grid-cols-2 gap-4">
        <label className="grid min-w-0 gap-2 text-xs font-medium">
          <span>{t("runtime.runtimeProviderCatalog.sandboxDomain")}</span>
          <Input
            aria-label={t("runtime.runtimeProviderCatalog.sandboxDomain")}
            placeholder="e2b.local"
            value={draft.sandboxDomain}
            onChange={(event) => onChange({ sandboxDomain: event.target.value })}
          />
        </label>
        <label className="grid min-w-0 gap-2 text-xs font-medium">
          <span>{t("runtime.runtimeProviderCatalog.dataProxyAddress")}</span>
          <Input
            aria-label={t("runtime.runtimeProviderCatalog.dataProxyAddress")}
            placeholder={t("runtime.runtimeProviderCatalog.dataProxyPlaceholder")}
            value={draft.dataProxyAddr}
            onChange={(event) => onChange({ dataProxyAddr: event.target.value })}
          />
        </label>
      </div>
      <div className="grid grid-cols-2 gap-4">
        <label className="grid min-w-0 gap-2 text-xs font-medium">
          <span>{t("runtime.runtimeProviderCatalog.dataScheme")}</span>
          <SelectControl
            ariaLabel={t("runtime.runtimeProviderCatalog.dataScheme")}
            value={draft.dataScheme || "auto"}
            placeholder={t("runtime.runtimeProviderCatalog.dataScheme")}
            disabled={disabled}
            options={[
              { value: "auto", label: t("runtime.runtimeProviderCatalog.dataSchemeAuto") },
              { value: "http", label: "HTTP" },
              { value: "https", label: "HTTPS" },
            ]}
            onChange={(value) =>
              onChange({ dataScheme: value === "auto" ? "" : (value as "http" | "https") })
            }
          />
        </label>
        <label className="grid min-w-0 gap-2 text-xs font-medium">
          <span>{t("runtime.runtimeProviderCatalog.defaultTemplate")}</span>
          <Input
            aria-label={t("runtime.runtimeProviderCatalog.defaultTemplate")}
            placeholder="fusion-task-e2b"
            value={draft.defaultTemplate}
            onChange={(event) => onChange({ defaultTemplate: event.target.value })}
          />
        </label>
      </div>
      <label className="grid min-w-0 gap-2 text-xs font-medium">
        <span>{t("runtime.runtimeProviderCatalog.isolationRuntime")}</span>
        <Input
          aria-label={t("runtime.runtimeProviderCatalog.isolationRuntime")}
          placeholder={t("runtime.runtimeProviderCatalog.isolationRuntimePlaceholder")}
          value={draft.isolationRuntime}
          onChange={(event) => onChange({ isolationRuntime: event.target.value })}
        />
      </label>
      <div className="grid gap-2">
        <span className="text-xs font-medium">
          {t("runtime.runtimeProviderCatalog.e2bCapabilities")}
        </span>
        {(
          [
            ["supportsPauseResume", t("runtime.runtimeProviderCatalog.supportsPauseResume")],
            ["supportsTemplateBuildV2", t("runtime.runtimeProviderCatalog.supportsTemplateBuildV2")],
            [
              "supportsEgressHeaderInjection",
              t("runtime.runtimeProviderCatalog.supportsEgressHeaderInjection"),
            ],
          ] as const
        ).map(([key, label]) => (
          <label key={key} className="flex cursor-pointer items-center gap-2 text-xs">
            <Checkbox
              aria-label={label}
              disabled={disabled}
              checked={draft[key]}
              onCheckedChange={(checked) => onChange({ [key]: checked === true })}
            />
            <span>{label}</span>
          </label>
        ))}
      </div>
    </div>
  );
}

export function E2BClusterInfoRows({ config }: { config?: SandboxE2BClusterConfig }) {
  const { t } = useI18n();
  if (!config) return null;
  const capabilities = [
    config.supportsPauseResume && t("runtime.runtimeProviderCatalog.supportsPauseResume"),
    config.supportsTemplateBuildV2 && t("runtime.runtimeProviderCatalog.supportsTemplateBuildV2"),
    config.supportsEgressHeaderInjection &&
      t("runtime.runtimeProviderCatalog.supportsEgressHeaderInjection"),
  ].filter(Boolean) as string[];
  const rows: Array<[string, string]> = [
    [t("runtime.runtimeProviderCatalog.sandboxDomain"), config.sandboxDomain ?? ""],
    [t("runtime.runtimeProviderCatalog.dataProxyAddress"), config.dataProxyAddr ?? ""],
    [
      t("runtime.runtimeProviderCatalog.dataScheme"),
      config.dataScheme ? config.dataScheme.toUpperCase() : "",
    ],
    [t("runtime.runtimeProviderCatalog.defaultTemplate"), config.defaultTemplate ?? ""],
    [t("runtime.runtimeProviderCatalog.isolationRuntime"), config.isolationRuntime ?? ""],
    [t("runtime.runtimeProviderCatalog.e2bCapabilities"), capabilities.join(", ")],
  ].filter(([, value]) => Boolean(value)) as Array<[string, string]>;
  return (
    <>
      {rows.map(([label, value]) => (
        <div key={label} className="grid min-w-0 grid-cols-[6rem_minmax(0,1fr)] gap-3">
          <dt className="text-muted-foreground">{label}</dt>
          <dd className="break-all">{value}</dd>
        </div>
      ))}
    </>
  );
}
