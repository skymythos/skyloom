import type { Translator } from "./i18n";
import type { MessageKey } from "./i18n/catalog-source";
import type { MarketplaceCatalogScope } from "./resource-scope";
import { officialMCPDescription } from "./builtin-mcp-descriptions";
import { marketplacePublisher } from "./marketplace-publisher";
import { currentTranslator } from "./query-feedback";
import type { AuthIdentity, Capability, CapabilityScope, MarketplaceAsset, SkillDraftSummaryView } from "./types";

const UUID_RE = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export type MarketplaceItem = Capability & { skillDraft?: SkillDraftSummaryView };
export type MarketplaceView = "flow" | "worknode" | "skill" | "mcp";
export type MarketplaceFilter = "all" | "mine" | "featured";
export type MarketplaceSort = "updated" | "name";
export type MarketplaceEntry =
  | { source: "asset"; asset: MarketplaceAsset; name: string; updatedAt: number }
  | { source: "capability"; item: MarketplaceItem; name: string; updatedAt: number };

export const MARKETPLACE_VIEW_LABEL_KEYS: Record<MarketplaceView, MessageKey> = {
  flow: "marketplace.flow",
  worknode: "marketplace.worknode",
  skill: "marketplace.skill",
  mcp: "marketplace.mcp",
};

export const MARKETPLACE_VIEW_DESCRIPTION_KEYS: Record<MarketplaceView, MessageKey> = {
  flow: "marketplace.flowDescription",
  worknode: "marketplace.worknodeDescription",
  skill: "marketplace.skillDescription",
  mcp: "marketplace.mcpDescription",
};

export function scopeOptions(t: Translator): Array<{ value: MarketplaceCatalogScope; label: string }> {
  return [
    { value: "all", label: t("marketplace.scopeAll") },
    { value: "workspace", label: t("catalog.marketplacePage.workspace") },
    { value: "public", label: t("catalog.marketplacePage.public") },
  ];
}

export function filterOptions(t: Translator, scope: MarketplaceCatalogScope): Array<{ value: MarketplaceFilter; label: string }> {
  if (scope === "workspace") {
    return [
      { value: "all", label: t("catalog.marketplacePage.all") },
      { value: "mine", label: t("catalog.marketplacePage.maintainedByMe") },
    ];
  }
  return [
    { value: "all", label: t("catalog.marketplacePage.all") },
    { value: "featured", label: t("catalog.marketplacePage.featured") },
    { value: "mine", label: t("catalog.marketplacePage.maintainedByMe") },
  ];
}

export function resolveMarketplaceView(params: URLSearchParams): MarketplaceView {
  const value = params.get("type") ?? "mcp";
  return value === "flow" || value === "worknode" || value === "skill" || value === "mcp" ? value : "mcp";
}

export function resolveMarketplaceFilter(t: Translator, params: URLSearchParams, scope: MarketplaceCatalogScope): MarketplaceFilter {
  const value = params.get("filter") as MarketplaceFilter | null;
  return filterOptions(t, scope).some((item) => item.value === value) ? value! : "all";
}

export function mergeSkillCatalog(capabilities: Capability[], drafts: SkillDraftSummaryView[]): MarketplaceItem[] {
  const activeDrafts = drafts.filter((draft) => !draft.unpublished);
  const draftsByID = new Map(activeDrafts.map((draft) => [draft.capabilityId, draft]));
  const published = capabilities.map((item): MarketplaceItem => {
    const draft = draftsByID.get(item.id);
    return {
      ...item,
      ...(draft
        ? {
            skillDraft: draft,
            workspaceId: item.workspaceId || draft.workspaceId,
            ownerUserId: item.ownerUserId || draft.ownerUserId,
            ownerDisplayName: item.ownerDisplayName || draft.ownerDisplayName,
            updatedByDisplayName: item.updatedByDisplayName || draft.updatedByDisplayName,
          }
        : {}),
    };
  });
  const existing = new Set(capabilities.map((item) => item.id));
  const draftItems = activeDrafts.filter((draft) => !existing.has(draft.capabilityId)).map((draft): MarketplaceItem => ({
    id: draft.capabilityId,
    scope: draft.scope,
    ...(draft.workspaceId ? { workspaceId: draft.workspaceId } : {}),
    ...(draft.createdAt ? { createdAt: draft.createdAt } : {}),
    updatedAt: draft.updatedAt,
    ...(draft.updatedBy ? { updatedBy: draft.updatedBy } : {}),
    ...(draft.updatedByDisplayName ? { updatedByDisplayName: draft.updatedByDisplayName } : {}),
    ownerUserId: draft.ownerUserId,
    ...(draft.ownerDisplayName ? { ownerDisplayName: draft.ownerDisplayName } : {}),
    kind: "skill",
    name: draft.name,
    displayName: draft.displayName,
    owner: draft.owner,
    draft: {
      displayName: draft.displayName,
      revision: draft.revision,
      updatedAt: draft.updatedAt,
      manifest: { apiVersion: "fusion.io/v1alpha1", kind: "skill", name: draft.name, owner: draft.owner, version: draft.version ?? "", raw: "" },
    },
    releases: [],
    tags: {},
    tagRevision: 0,
    skillDraft: draft,
  }));
  return [...published, ...draftItems];
}

export function dedupeCapabilities(items: MarketplaceItem[]): MarketplaceItem[] {
  return [...new Map(items.map((item) => [item.id, item])).values()];
}

const EMPLOYEE_INTERNAL_SKILL_PATTERNS = [
  /^employee-[a-z0-9]+-cultivation-[a-z0-9-]+$/i,
  /^formed-[a-z0-9-]{20,}$/i,
  /^trained-[a-z0-9]{20,}$/i,
];

export function isEmployeeInternalSkillName(name: string): boolean {
  return EMPLOYEE_INTERNAL_SKILL_PATTERNS.some((pattern) => pattern.test(name.trim()));
}

/** 员工训练或经验形成自动产出的内部方法 Skill 不混入能力市场公共目录。 */
export function isEmployeeInternalSkill(item: Pick<Capability, "kind" | "name" | "owner" | "tags" | "releases">): boolean {
  if (item.kind !== "skill") return false;
  if (item.tags?.origin === "employee_internal") return true;
  if (item.releases?.some((release) => /(?:^|\n)\s*origin:\s*employee_internal(?:\s|$)/.test(release.manifest?.raw ?? ""))) {
    return true;
  }
  if (item.owner && /^employee[-:]/i.test(item.owner.trim())) return true;
  return isEmployeeInternalSkillName(item.name);
}

export function capabilityInScope(item: MarketplaceItem, scope: MarketplaceCatalogScope, workspaceId: string): boolean {
  if (scope === "public") return item.scope === "public";
  if (scope === "workspace") return item.scope === "workspace_private" && item.workspaceId === workspaceId;
  return item.scope === "public" || (item.scope === "workspace_private" && item.workspaceId === workspaceId);
}

export function capabilityMatchesFilter(item: MarketplaceItem, filter: MarketplaceFilter, currentName?: string): boolean {
  if (filter === "featured") return item.tags.featured === "true" || item.tags.featured === "1";
  if (filter === "mine") return Boolean(item.skillDraft || (currentName && item.owner === currentName));
  return true;
}

export function assetMatchesFilter(asset: MarketplaceAsset, filter: MarketplaceFilter, userId: string | undefined, workspaceId: string): boolean {
  if (filter === "mine") return asset.authorUserId === userId || asset.maintenanceWorkspaceId === workspaceId;
  if (filter === "featured") return false;
  return true;
}

export function capabilityUpdatedAt(item: MarketplaceItem): number {
  const timestamp = item.draft?.updatedAt ?? item.releases[0]?.publishedAt;
  return timestamp ? Date.parse(timestamp) || 0 : 0;
}

export function capabilityCardDescription(t: Translator, item: MarketplaceItem): string {
  const rawDescription = item.tags.description?.trim() || item.tags.summary?.trim();
  const description = item.kind === "mcp"
    ? officialMCPDescription(t, item.name, rawDescription, { builtin: !item.owner || item.owner === "system" })
    : rawDescription;
  if (description) return description;
  return t("marketplace.capabilityNoDescription");
}

export function capabilityCardTags(tags: Record<string, string>): string[] {
  const values = tags.categories || tags.category || tags.labels || "";
  return [...new Set(values.split(/[,|]/).map((item) => item.trim()).filter(Boolean))].slice(0, 3);
}

export function marketplaceAssetCardContent(t: Translator, asset: MarketplaceAsset) {
  const source = asset.draft?.content ?? asset.releases[0]?.content;
  const record = source && typeof source === "object" && !Array.isArray(source) ? (source as Record<string, unknown>) : {};
  const rawDescription =
    [record.description, record.summary].find((value): value is string => typeof value === "string" && value.trim().length > 0)?.trim() ?? "";
  const description =
    (asset.kind === "mcp" ? officialMCPDescription(t, asset.name, rawDescription, { builtin: asset.builtin }) : rawDescription) ||
    t(asset.scope === "public" ? "catalogLifecycle.publicDescription" : "catalogLifecycle.workspaceDescription");
  const rawTags = Array.isArray(record.tags) ? record.tags : [];
  const tags = [...new Set(rawTags.filter((value): value is string => typeof value === "string" && value.trim().length > 0).map((value) => value.trim()))].slice(0, 3);
  return { description, tags };
}

export function createScopeForMarket(scope: MarketplaceCatalogScope, canCreate: boolean): CapabilityScope | null {
  if (!canCreate) return null;
  return scope === "public" ? "public" : "workspace_private";
}

export function capabilityOwnerLabel(
  item: Pick<MarketplaceItem, "owner" | "ownerUserId" | "ownerDisplayName" | "skillDraft">,
  resolveActor?: (actor?: string) => string | undefined,
  t: Translator = currentTranslator(),
): string {
  const unknown = t("catalog.marketplacePublisher.unknownUser");
  const displayName = item.ownerDisplayName?.trim() || item.skillDraft?.ownerDisplayName?.trim();
  if (displayName) return displayName;
  const byUserId = resolveActor?.(item.ownerUserId)?.trim();
  if (byUserId && byUserId !== unknown && !UUID_RE.test(byUserId)) return byUserId;
  const rawOwner = item.owner?.trim();
  if (rawOwner && !UUID_RE.test(rawOwner)) {
    const resolvedOwner = resolveActor?.(rawOwner)?.trim();
    return resolvedOwner && !UUID_RE.test(resolvedOwner) ? resolvedOwner : rawOwner;
  }
  const byOwner = resolveActor?.(rawOwner)?.trim();
  if (byOwner && byOwner !== unknown && !UUID_RE.test(byOwner)) return byOwner;
  return unknown;
}

export function entryPublisherInfo(
  entry: MarketplaceEntry,
  t: Translator,
  identity?: AuthIdentity,
  resolveActor?: (actor?: string) => string | undefined,
) {
  if (entry.source === "asset") return marketplacePublisher(t, entry.asset, identity);
  const label = capabilityOwnerLabel(entry.item, resolveActor, t);
  const key = entry.item.ownerUserId?.trim() ? `user:${entry.item.ownerUserId.trim()}` : `owner:${label}`;
  return { key, label };
}

export function entryTagsList(entry: MarketplaceEntry, t: Translator): string[] {
  return entry.source === "asset" ? marketplaceAssetCardContent(t, entry.asset).tags : capabilityCardTags(entry.item.tags);
}

export function safeWorkspaceReturnTo(workspaceId: string, rawReturnTo: string | null): string | null {
  const raw = rawReturnTo?.trim();
  if (!raw || !workspaceId) return null;
  const prefix = `/w/${encodeURIComponent(workspaceId)}/`;
  if (!raw.startsWith(prefix) || raw.includes("\\") || /[\r\n]/.test(raw)) return null;
  try {
    const url = new URL(raw, "https://fusion.invalid");
    if (url.origin !== "https://fusion.invalid" || !url.pathname.startsWith(prefix)) return null;
    return url.pathname + url.search;
  } catch {
    return null;
  }
}
