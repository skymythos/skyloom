import { useMemo, useState } from "react";
import { Plug, Search, Sparkles } from "lucide-react";
import { ConnectorBrandIcon } from "../assets/connectors";
import { listCapabilities, listMarketplaceAssets } from "../lib/http-api";
import { marketplaceAssetCardContent } from "../lib/marketplace-catalog-helpers";
import type { SkybotCapabilityKind, SkybotInstalledCapability } from "../lib/skybot-capabilities-api";
import { cn } from "../lib/utils";
import { Badge } from "./ui/badge";
import { Button } from "./ui/button";
import { Checkbox } from "./ui/checkbox";
import { Dialog } from "./ui/dialog";
import { Input } from "./ui/input";
import { Tabs, TabsList, TabsTrigger } from "./ui/tabs";
import { useConsoleStateQuery as useQuery } from "./console-state-provider";
import { useI18n } from "./use-i18n";

export interface InstallCandidate {
  kind: SkybotCapabilityKind;
  id: string;
  slug: string;
  name: string;
  description: string;
  scope: "public" | "workspace";
}

type CandidateFilter = "all" | SkybotCapabilityKind;

const KNOWN_BRAND_PREFIXES = [
  "github",
  "gitlab",
  "linear",
  "jira",
  "notion",
  "context7",
  "wecom",
  "dingtalk",
  "feishu",
  "lark",
  "slack",
] as const;

function resolveCapabilityBrand(name: string, id: string): string | undefined {
  const normalized = `${name} ${id}`.toLowerCase();
  return KNOWN_BRAND_PREFIXES.find((brand) => normalized.includes(brand));
}

export function CapabilityIconTile({
  kind,
  name,
  id,
  size = "md",
  muted = false,
}: {
  kind: SkybotCapabilityKind;
  name: string;
  id: string;
  size?: "sm" | "md";
  muted?: boolean;
}) {
  const provider = kind === "mcp" ? resolveCapabilityBrand(name, id) : undefined;
  const boxSize = size === "sm" ? "size-9" : "size-10";
  const iconSize = size === "sm" ? 16 : 18;
  const imgSize = size === "sm" ? "size-4.5" : "size-5";

  if (provider) {
    return (
      <span
        className={cn(
          "grid shrink-0 place-items-center rounded-lg border border-border-soft bg-surface-subtle transition-opacity",
          boxSize,
          muted && "opacity-60",
        )}
        aria-hidden="true"
      >
        <ConnectorBrandIcon
          provider={provider}
          className={imgSize}
          fallback={<Plug size={iconSize} className="text-console-action" aria-hidden="true" />}
        />
      </span>
    );
  }

  return (
    <span
      className={cn(
        "grid shrink-0 place-items-center rounded-lg transition-opacity",
        boxSize,
        kind === "skill" ? "bg-approval-soft text-approval" : "bg-info-soft text-console-action",
        muted && "opacity-60",
      )}
      aria-hidden="true"
    >
      {kind === "skill" ? <Sparkles size={iconSize} /> : <Plug size={iconSize} />}
    </span>
  );
}

function CandidateRow({
  candidate,
  checked,
  disabled,
  onToggle,
}: {
  candidate: InstallCandidate;
  checked: boolean;
  disabled: boolean;
  onToggle: (next: boolean) => void;
}) {
  const { t } = useI18n();
  return (
    <li>
      <label
        className={cn(
          "flex cursor-pointer items-start gap-3 rounded-lg border px-3 py-2.5 text-xs transition-colors",
          checked
            ? "border-console-action/50 bg-surface-selected/50"
            : "border-border-soft hover:border-border hover:bg-surface-hover",
        )}
      >
        <Checkbox
          className="mt-1"
          checked={checked}
          disabled={disabled}
          onCheckedChange={(value) => onToggle(value === true)}
        />
        <CapabilityIconTile kind={candidate.kind} name={candidate.slug} id={candidate.id} size="sm" />
        <div className="min-w-0 flex-1 space-y-0.5">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-semibold text-foreground">{candidate.name}</span>
            <Badge tone={candidate.kind === "mcp" ? "info" : "muted"}>
              {candidate.kind === "mcp" ? "MCP" : "Skill"}
            </Badge>
            <span className="text-2xs text-muted-foreground">
              {t(candidate.scope === "public" ? "skybot.capabilities.scopePublic" : "skybot.capabilities.scopeWorkspace")}
            </span>
          </div>
          {candidate.description && (
            <p className="m-0 line-clamp-1 leading-5 text-console-secondary">{candidate.description}</p>
          )}
        </div>
      </label>
    </li>
  );
}

export function BatchInstallCapabilitiesDialog({
  workspaceId,
  installed,
  pending,
  onClose,
  onInstall,
}: {
  workspaceId: string;
  installed: SkybotInstalledCapability[];
  pending: boolean;
  onClose: () => void;
  onInstall: (picked: InstallCandidate[]) => Promise<void>;
}) {
  const { t, formatError } = useI18n();
  const [kindFilter, setKindFilter] = useState<CandidateFilter>("all");
  const [search, setSearch] = useState("");
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(() => new Set());
  const [submitError, setSubmitError] = useState<unknown>(null);

  const catalog = useQuery({
    queryKey: ["skybot-install-candidates", workspaceId],
    enabled: Boolean(workspaceId),
    retry: false,
    queryFn: async () => {
      const [skills, mcps, workspaceMcpAssets, publicMcpAssets, workspaceSkillAssets, publicSkillAssets] = await Promise.all([
        listCapabilities({ workspaceId, kind: "skill" }),
        listCapabilities({ workspaceId, kind: "mcp" }),
        listMarketplaceAssets({ scope: "workspace", workspaceId, kind: "mcp" }),
        listMarketplaceAssets({ scope: "public", kind: "mcp" }),
        listMarketplaceAssets({ scope: "workspace", workspaceId, kind: "skill" }),
        listMarketplaceAssets({ scope: "public", kind: "skill" }),
      ]);
      const byKey = new Map<string, InstallCandidate>();
      for (const item of [...skills, ...mcps]) {
        const version = item.tags.latest;
        if (!version || !item.releases.some((r) => r.version === version && !r.yankedAt)) continue;
        byKey.set(`${item.kind}:${item.id}`, {
          kind: item.kind,
          id: item.id,
          slug: item.name,
          name: item.displayName || item.name,
          description: item.tags.description ?? item.tags.summary ?? item.name,
          scope: item.scope === "public" ? "public" : "workspace",
        });
      }
      for (const asset of [...workspaceMcpAssets, ...publicMcpAssets, ...workspaceSkillAssets, ...publicSkillAssets]) {
        if (asset.status !== "active" || !asset.latestVersion) continue;
        const { description } = marketplaceAssetCardContent(t, asset);
        byKey.set(`${asset.kind}:${asset.id}`, {
          kind: asset.kind as SkybotCapabilityKind,
          id: asset.id,
          slug: asset.name,
          name: asset.displayName || asset.name,
          description: description || asset.name,
          scope: asset.scope === "public" ? "public" : "workspace",
        });
      }
      return [...byKey.values()];
    },
  });

  const installedKeys = useMemo(
    () => new Set(installed.map((item) => `${item.kind}:${item.id}`)),
    [installed],
  );
  const candidates = useMemo(
    () => (catalog.data ?? []).filter((c) => !installedKeys.has(`${c.kind}:${c.id}`)),
    [catalog.data, installedKeys],
  );
  const counts = useMemo(
    () => ({
      all: candidates.length,
      skill: candidates.filter((c) => c.kind === "skill").length,
      mcp: candidates.filter((c) => c.kind === "mcp").length,
    }),
    [candidates],
  );
  const available = useMemo(() => {
    const needle = search.trim().toLocaleLowerCase();
    return candidates.filter((c) => {
      if (kindFilter !== "all" && c.kind !== kindFilter) return false;
      if (!needle) return true;
      return `${c.name} ${c.slug} ${c.description} ${c.id}`.toLocaleLowerCase().includes(needle);
    });
  }, [candidates, kindFilter, search]);

  const selectedCandidates = candidates.filter((c) => selectedKeys.has(`${c.kind}:${c.id}`));
  const visibleSelectedCount = available.filter((c) => selectedKeys.has(`${c.kind}:${c.id}`)).length;

  const toggleKey = (key: string, checked: boolean) => {
    setSelectedKeys((prev) => {
      const next = new Set(prev);
      if (checked) next.add(key);
      else next.delete(key);
      return next;
    });
  };

  const submit = async () => {
    setSubmitError(null);
    try {
      await onInstall(selectedCandidates);
    } catch (err) {
      setSubmitError(err);
    }
  };

  return (
    <Dialog
      open
      title={t("skybot.capabilities.dialogTitle")}
      eyebrow={t("product.skybot")}
      className="w-full max-w-xl"
      closeDisabled={pending}
      busy={pending}
      onClose={onClose}
      footer={
        <>
          <Button type="button" variant="ghost" disabled={pending} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button
            type="button"
            disabled={selectedCandidates.length === 0 || pending}
            onClick={() => void submit()}
          >
            {t(pending ? "skybot.capabilities.installing" : "skybot.capabilities.dialogConfirm", {
              count: selectedCandidates.length,
            })}
          </Button>
        </>
      }
    >
      <div className="grid gap-3.5">
        <p className="m-0 text-xs leading-5 text-muted-foreground">{t("skybot.capabilities.dialogDesc")}</p>
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <Tabs value={kindFilter} onValueChange={(next) => setKindFilter(next as CandidateFilter)}>
            <TabsList>
              <TabsTrigger value="all">{t("skybot.capabilities.dialogFilterAll", { count: counts.all })}</TabsTrigger>
              <TabsTrigger value="skill">{t("skybot.capabilities.dialogFilterSkill", { count: counts.skill })}</TabsTrigger>
              <TabsTrigger value="mcp">{t("skybot.capabilities.dialogFilterMcp", { count: counts.mcp })}</TabsTrigger>
            </TabsList>
          </Tabs>
          <div className="relative min-w-48 flex-1">
            <Search size={14} className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
            <Input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              aria-label={t("skybot.capabilities.dialogSearch")}
              placeholder={t("skybot.capabilities.dialogSearch")}
              className="pl-8 text-xs"
            />
          </div>
        </div>
        {catalog.isPending ? (
          <p role="status" className="py-6 text-center text-xs text-muted-foreground">{t("common.loading")}</p>
        ) : available.length === 0 ? (
          <p role="status" className="py-6 text-center text-xs text-muted-foreground">
            {t(candidates.length === 0 ? "skybot.capabilities.dialogEmpty" : "skybot.capabilities.dialogNoMatches")}
          </p>
        ) : (
          <ul className="m-0 grid max-h-80 list-none gap-2 overflow-y-auto p-0">
            {available.map((candidate) => {
              const key = `${candidate.kind}:${candidate.id}`;
              return (
                <CandidateRow
                  key={key}
                  candidate={candidate}
                  checked={selectedKeys.has(key)}
                  disabled={pending}
                  onToggle={(next) => toggleKey(key, next)}
                />
              );
            })}
          </ul>
        )}
        {selectedCandidates.length > visibleSelectedCount && (
          <p className="m-0 text-2xs text-muted-foreground">
            {t("skybot.capabilities.dialogCrossFilterHint", {
              total: selectedCandidates.length,
              hidden: selectedCandidates.length - visibleSelectedCount,
            })}
          </p>
        )}
        {Boolean(submitError) && (
          <p role="alert" className="m-0 text-xs text-destructive">
            {formatError(submitError, "skybot.capabilities.operationFailed")}
          </p>
        )}
      </div>
    </Dialog>
  );
}
