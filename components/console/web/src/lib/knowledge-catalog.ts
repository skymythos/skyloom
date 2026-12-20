import type { ManagedKnowledgeBase, WorkspaceResourceState } from "./types";

export type KnowledgeCatalogLocation = {
  view: "all" | "workspace" | "public";
  group: "owned" | "shared";
  category: "all" | "personal" | "team";
  activity: "all" | "recent" | "favorites";
  query: string;
};

const LEGACY_VIEWS: Record<string, Partial<KnowledgeCatalogLocation>> = {
  mine: { category: "personal" }, shared: { view: "workspace", group: "shared" },
  fav: { activity: "favorites" }, favorites: { activity: "favorites" }, recent: { activity: "recent" },
};

export function readKnowledgeCatalog(params: URLSearchParams): KnowledgeCatalogLocation {
  const legacy = params.get("view") ?? "all";
  const location: KnowledgeCatalogLocation = {
    view: catalogValue(legacy, ["all", "workspace", "public"]),
    group: catalogValue(params.get("group"), ["owned", "shared"]),
    category: catalogValue(params.get("category"), ["all", "personal", "team"]),
    activity: catalogValue(params.get("activity"), ["all", "recent", "favorites"]),
    query: params.get("q") ?? "",
    ...LEGACY_VIEWS[legacy],
  };
  if (location.view !== "workspace") location.group = "owned";
  if (location.view !== "all") location.category = "all";
  return location;
}

function catalogValue<T extends string>(value: string | null, options: T[]): T {
  return options.find((option) => option === value) ?? options[0];
}

export function knowledgeCatalogParams(params: URLSearchParams, location: KnowledgeCatalogLocation) {
  const next = new URLSearchParams(params);
  const values = { view: location.view === "all" ? "" : location.view, group: location.view === "workspace" && location.group === "shared" ? "shared" : "", category: location.category === "all" ? "" : location.category, activity: location.activity === "all" ? "" : location.activity, q: location.query };
  for (const [key, value] of Object.entries(values)) {
    if (value) next.set(key, value);
    else next.delete(key);
  }
  return next;
}

export function selectKnowledgeCatalog(
  location: KnowledgeCatalogLocation,
  owned: ManagedKnowledgeBase[],
  accessible: ManagedKnowledgeBase[],
  workspaceId: string,
  userId: string | undefined,
  states: Map<string, WorkspaceResourceState>,
) {
  const local = owned.filter((base) => base.ownerWorkspaceId === workspaceId);
  const all = [...new Map([...accessible, ...local].map((base) => [base.id, base])).values()];
  const needle = location.query.trim().toLocaleLowerCase();
  const selected = all.filter((base) => matchesKnowledgeIdentity(base, workspaceId, userId)
    && matchesKnowledgeRange(base, location, workspaceId) && matchesKnowledgeCategory(base, location.category)
    && matchesKnowledgeActivity(states.get(base.id), location.activity) && matchesKnowledgeQuery(base, needle));
  return location.activity === "recent" ? selected.sort((a, b) => Date.parse(states.get(b.id)!.lastOpenedAt!) - Date.parse(states.get(a.id)!.lastOpenedAt!)) : selected;
}

function matchesKnowledgeIdentity(base: ManagedKnowledgeBase, workspaceId: string, userId: string | undefined) {
  return base.scope !== "self" || Boolean(userId && base.ownerSubjectId === userId && base.ownerWorkspaceId === workspaceId);
}

function matchesKnowledgeQuery(base: ManagedKnowledgeBase, needle: string) {
  return !needle || `${base.name} ${base.description ?? ""} ${base.ownerWorkspaceId}`.toLocaleLowerCase().includes(needle);
}

function matchesKnowledgeRange(base: ManagedKnowledgeBase, location: KnowledgeCatalogLocation, workspaceId: string) {
  if (location.view === "public") return base.scope === "public";
  if (location.view === "all") return true;
  return base.scope === "workspace" && (location.group === "owned" ? base.ownerWorkspaceId === workspaceId : base.ownerWorkspaceId !== workspaceId);
}

function matchesKnowledgeCategory(base: ManagedKnowledgeBase, category: KnowledgeCatalogLocation["category"]) {
  return category === "all" || (category === "personal" ? base.scope === "self" : base.scope !== "self");
}

function matchesKnowledgeActivity(state: WorkspaceResourceState | undefined, activity: KnowledgeCatalogLocation["activity"]) {
  return activity === "all" || Boolean(activity === "favorites" ? state?.favorite : state?.lastOpenedAt);
}
